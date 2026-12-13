package mailsync

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/gastonlarap-a11y/app-finance/backend/finance"
	"github.com/gastonlarap-a11y/app-finance/backend/shared"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/ai"
)

const (
	dialTimeout = 30 * time.Second
	// syncTimeout bounds one read of a mailbox: IMAP plus one AI call per readBatch emails.
	syncTimeout = 30 * time.Minute
	dateLayout  = "2006-01-02"
)

// Dialer opens a (not yet authenticated) IMAP connection to host:port.
type Dialer func(ctx context.Context, address string) (*imapclient.Client, error)

// dialTLS connects with implicit TLS (port 993), honoring ctx while dialing and during the
// handshake.
func dialTLS(ctx context.Context, address string) (*imapclient.Client, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("invalid address %q: %w", address, err)
	}
	conn, err := (&net.Dialer{Timeout: dialTimeout}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("connecting to %s: %w", address, err)
	}
	tlsConn := tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = conn.Close() // the handshake error is the one worth reporting
		return nil, fmt.Errorf("TLS handshake with %s: %w", address, err)
	}
	return imapclient.New(tlsConn, nil), nil
}

// bodySection fetches the whole message without setting \Seen: reading must never change what
// the person sees as read in their mail client.
var bodySection = &imap.FetchItemBodySection{Peek: true}

// session is an authenticated connection with the account's folder open read-only.
type session struct {
	client *imapclient.Client
	folder *imap.SelectData
	stop   func() bool // detaches the close-on-cancel hook
}

// close releases the connection; the Close error is irrelevant once done.
func (s *session) close() {
	s.stop()
	_ = s.client.Close()
}

// errServerTimeout reports a server that accepted the connection but did not answer LOGIN or
// SELECT before the deadline.
var errServerTimeout = shared.NewError(shared.ErrValidation, "el servidor de correo no respondió a tiempo")

func (s *Service) open(ctx context.Context, acc *Account) (*session, error) {
	password, err := s.store.Password(acc.UserID)
	if errors.Is(err, ErrNoPassword) {
		return nil, shared.NewError(shared.ErrValidation, "falta la contraseña del correo: vuelve a guardarla en Configuración")
	}
	if err != nil {
		return nil, err
	}
	c, err := s.dial(ctx, net.JoinHostPort(acc.Host, strconv.Itoa(acc.Port)))
	if err != nil {
		return nil, err
	}
	// imapclient commands take no context: closing the connection is what unblocks them. Tie it
	// to ctx from the very first command, so a server that stalls after the TLS handshake cannot
	// hang LOGIN or SELECT (and with them the test button, the worker and the app's shutdown).
	stop := context.AfterFunc(ctx, func() { _ = c.Close() }) // Close error is irrelevant once cancelled
	fail := func(appErr *shared.AppError) (*session, error) {
		stop()
		_ = c.Close() // the command's error is the one worth reporting
		if ctx.Err() != nil {
			return nil, errServerTimeout
		}
		return nil, appErr
	}
	if err := c.Login(acc.Username, password).Wait(); err != nil {
		if ctx.Err() == nil {
			s.noteAuthFailure(acc.UserID)
		}
		return fail(loginError(err))
	}
	s.authFailures.Delete(acc.UserID)
	folder, err := c.Select(acc.Folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return fail(shared.NewError(shared.ErrValidation, fmt.Sprintf("no se pudo abrir la carpeta %q: %v", acc.Folder, err)))
	}
	return &session{client: c, folder: folder, stop: stop}, nil
}

// gmailAppPasswordAlert is how Gmail rejects an account's regular password over IMAP: it only
// accepts app passwords there.
const gmailAppPasswordAlert = "Application-specific password required"

// loginError turns a rejected LOGIN into a message the person can act on.
func loginError(err error) *shared.AppError {
	if strings.Contains(err.Error(), gmailAppPasswordAlert) {
		return shared.NewError(shared.ErrValidation,
			"Gmail exige una contraseña de aplicación, no la clave de tu cuenta. Créala en "+
				"https://myaccount.google.com/apppasswords (requiere la verificación en 2 pasos) y "+
				"pégala en Configuración › Correo e IA.")
	}
	return shared.NewError(shared.ErrValidation, "el servidor rechazó el usuario o la contraseña: "+err.Error())
}

// errorText is what the person sees for a failed read: an AI failure explained, the message of
// a business error (without its code), or the system error as is.
func errorText(err error) string {
	if _, ok := errors.AsType[*ai.Error](err); ok {
		return aiErrorText(err)
	}
	if ae, ok := errors.AsType[*shared.AppError](err); ok {
		return ae.Message
	}
	return err.Error()
}

// searchCriteria asks the server only for new emails: by UID above the watermark when it is
// still valid, otherwise by date (the first read, or after the server reset its UIDs).
func searchCriteria(acc *Account, resumable bool) *imap.SearchCriteria {
	c := &imap.SearchCriteria{}
	if resumable {
		var uids imap.UIDSet
		uids.AddRange(imap.UID(acc.LastUID+1), 0) // 0 = "*"
		c.UID = []imap.UIDSet{uids}
	} else {
		c.Since = searchSince(acc)
	}
	return c
}

// searchSince is the start date, or a day before the last read when there was one (the emails
// already staged are skipped by reference, so the overlap costs nothing).
func searchSince(acc *Account) time.Time {
	start, err := time.Parse(dateLayout, acc.StartDate)
	if err != nil {
		start = time.Now().AddDate(0, 0, -1)
	}
	if acc.LastSyncedAt != nil {
		if d := acc.LastSyncedAt.AddDate(0, 0, -1); d.After(start) {
			return d
		}
	}
	return start
}

// syncAccount reads the folder's new emails chunk by chunk: parse, prefilter, skip the ones
// already staged, read the rest with the AI, stage what it found, then move the watermark past
// the chunk. When the AI cannot run (usage limit, signed out, timeout…) the read stops before
// that chunk, so those emails are read on the next try; an answer that does not hold up only
// marks its emails unreadable.
func (s *Service) syncAccount(ctx context.Context, acc *Account) (SyncSummary, ai.EngineID, error) {
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	sess, err := s.open(ctx, acc)
	if err != nil {
		return SyncSummary{}, "", err
	}
	defer sess.close()

	uidValidity := sess.folder.UIDValidity
	resumable := acc.UIDValidity == uidValidity && acc.LastUID > 0
	found, err := sess.client.UIDSearch(searchCriteria(acc, resumable), nil).Wait()
	if err != nil {
		return SyncSummary{}, "", fmt.Errorf("searching the mailbox: %w", err)
	}
	after := imap.UID(0)
	if resumable {
		after = imap.UID(acc.LastUID)
	}
	uids := newUIDs(found.AllUIDs(), after)

	var sum SyncSummary
	var engine ai.EngineID
	for chunk := range slices.Chunk(uids, readBatch) {
		msgs, err := sess.client.Fetch(imap.UIDSetNum(chunk...), &imap.FetchOptions{
			UID:         true,
			BodySection: []*imap.FetchItemBodySection{bodySection},
		}).Collect()
		if err != nil {
			return sum, engine, fmt.Errorf("fetching messages: %w", err)
		}
		used, err := s.readChunk(ctx, acc, uidValidity, msgs, &sum)
		if used != "" {
			engine = used
		}
		if err != nil {
			return sum, engine, err
		}
		if err := s.advanceWatermark(acc.UserID, uidValidity, uint32(chunk[len(chunk)-1])); err != nil {
			return sum, engine, err
		}
	}
	// Everything below UIDNext was covered by the search: the next read can start there even
	// when no email arrived.
	if next := sess.folder.UIDNext; next > 1 {
		if err := s.advanceWatermark(acc.UserID, uidValidity, uint32(next-1)); err != nil {
			return sum, engine, err
		}
	}
	return sum, engine, nil
}

// newUIDs keeps the UIDs above `after`, ascending. "UID n:*" always returns the last message
// even when its UID is below n, so the filter is required.
func newUIDs(all []imap.UID, after imap.UID) []imap.UID {
	out := make([]imap.UID, 0, len(all))
	for _, uid := range all {
		if uid > after {
			out = append(out, uid)
		}
	}
	slices.Sort(out)
	return out
}

// readChunk handles one fetched chunk and answers the engine that read it ("" when none ran).
// Its error is an AI that could not run, or a database failure: the chunk is not done.
func (s *Service) readChunk(ctx context.Context, acc *Account, uidValidity uint32, fetched []*imapclient.FetchMessageBuffer, sum *SyncSummary) (ai.EngineID, error) {
	var msgs []Message
	var refs []string
	for _, m := range fetched {
		sum.Messages++
		msg, err := parseMessage(m.FindBodySection(bodySection))
		if err != nil {
			sum.Unreadable++
			continue
		}
		if !wanted(acc, msg) {
			sum.Skipped++
			continue
		}
		msgs = append(msgs, msg)
		refs = append(refs, messageRef(msg.MessageID, uidValidity, m.UID))
	}
	seen, err := finance.StagedEmailRefs(ctx, s.db, acc.UserID, refs)
	if err != nil {
		return "", err
	}
	var fresh []Message
	var freshRefs []string
	for i, ref := range refs {
		if seen[ref] {
			sum.Duplicates++
			continue
		}
		fresh, freshRefs = append(fresh, msgs[i]), append(freshRefs, ref)
	}
	if len(fresh) == 0 {
		return "", nil
	}

	sum.Read += len(fresh)
	model := ""
	if acc.Engine != ai.Auto {
		model = acc.Model
	}
	categories, err := finance.CategoryNames(ctx, s.db, acc.UserID)
	if err != nil {
		return "", err
	}
	results, engine, err := readWithAI(ctx, s.ai, acc.choice(), model, fresh, freshRefs, categories, acc.Notes)
	if err != nil {
		if ai.Transient(err) {
			sum.Read -= len(fresh)
			return engine, err
		}
		sum.Unreadable += len(fresh) // the AI ran but its answer was unusable: move on
		return engine, nil
	}
	for i, r := range results {
		switch {
		case r.err != nil:
			sum.Unreadable++
			// The reason, never the email's text: the log is for telling why, not what was bought.
			slog.Warn("mailsync: unreadable email", "user", acc.UserID, "from", senderDomain(fresh[i].From), "reason", r.err)
		case r.noAmount:
			sum.NoAmount++
		case !r.purchase:
		default:
			st, err := finance.StageEmail(ctx, s.db, acc.UserID, r.batch,
				finance.EmailOptions{Categories: r.categories, ReviewAll: acc.ReviewAll})
			if appErr, invalid := errors.AsType[*shared.AppError](err); invalid {
				sum.Unreadable++ // the inbox rejected what the AI read: not guessed
				slog.Warn("mailsync: unreadable email", "user", acc.UserID, "from", senderDomain(fresh[i].From), "reason", appErr.Message)
				continue
			}
			if err != nil {
				return engine, fmt.Errorf("staging email movements: %w", err)
			}
			sum.Purchases++
			sum.Confirmed += st.Confirmed
			sum.Merged += st.Merged
			for _, n := range st.Held {
				sum.Pending += n
			}
			sum.Duplicates += st.Duplicates
			sum.Reconciled += st.Reconciled
		}
	}
	return engine, nil
}

// choice is the account's AI setup as the registry takes it.
func (a *Account) choice() ai.Choice {
	return ai.Choice{Engine: a.Engine, LocalOnly: a.LocalOnly, Fallback: a.Fallback}
}

// advanceWatermark records that every UID up to lastUID was handled; it never moves backwards
// within the same UIDVALIDITY.
func (s *Service) advanceWatermark(uid int64, uidValidity, lastUID uint32) error {
	_, err := s.store.Update(uid, func(acc *Account) *Account {
		if acc == nil {
			return nil // disconnected meanwhile
		}
		if acc.UIDValidity == uidValidity && acc.LastUID >= lastUID {
			return nil
		}
		acc.UIDValidity, acc.LastUID = uidValidity, lastUID
		return acc
	})
	if err != nil {
		return fmt.Errorf("saving the read watermark: %w", err)
	}
	return nil
}

// messageRef identifies an email: its Message-ID, or, when the sender omits that optional
// header, its IMAP UID within the mailbox's UIDVALIDITY (RFC 9051 §2.3.1.1: unique and never
// reused while it holds).
func messageRef(messageID string, uidValidity uint32, uid imap.UID) string {
	if messageID != "" {
		return messageID
	}
	return fmt.Sprintf("imap:%d:%d", uidValidity, uid)
}

// senderDomain is the part of a From address after the @, for logs: which sender, not who.
func senderDomain(from string) string {
	_, domain, ok := strings.Cut(from, "@")
	if !ok {
		return ""
	}
	return strings.TrimRight(domain, "> ")
}
