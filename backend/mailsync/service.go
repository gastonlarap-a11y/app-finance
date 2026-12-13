// Package mailsync reads the profile's mailbox over IMAP (desktop only: a browser cannot open
// IMAP connections), has the AI installed on this computer (backend/shared/ai) find the purchase
// emails among the new ones, and stages the movements it reads in the finance import inbox.
//
// Reads are incremental: the server is asked only for the emails above the stored UID
// watermark, which moves past each chunk once its movements are staged; an email already staged
// is never sent to the AI again. Reads run on a single background worker — on demand (SyncNow),
// shortly after startup and every autoSyncEvery while the app is open — and report through
// EventSyncDone. Settings, watermark and password live in this computer's app-support folder
// (Store), not in the database.
package mailsync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/uptrace/bun"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/ai"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/background"
	"github.com/gastonlarap-a11y/app-finance/backend/users"
)

// EventSyncDone is emitted to the frontend after every read (SyncEvent payload).
const EventSyncDone = "mailsync:done"

// Registered so the binding generator emits its name and payload type for the frontend.
func init() { application.RegisterEvent[SyncEvent](EventSyncDone) }

const (
	// maxNotes caps the person's hints for the AI: they ride along with every read.
	maxNotes      = 1000
	autoSyncEvery = 30 * time.Minute
	// firstAutoSync lets the window open before the first network round-trip.
	firstAutoSync  = 20 * time.Second
	connectTimeout = 30 * time.Second
	engineTestTime = 90 * time.Second
	gmailHost      = "imap.gmail.com"
	defaultPort    = 993
	defaultFolder  = "INBOX"
	// maxAuthFailures pauses auto-sync for a mailbox whose password keeps being rejected:
	// retrying every half hour can lock the mailbox or trip the provider's security alerts. A
	// manual read, a new password or a restart tries again.
	maxAuthFailures = 3
)

type Service struct {
	db      *bun.DB
	session *users.Session
	store   *Store
	ai      extractor
	dial    Dialer
	emit    func(name string, data any)
	now     func() time.Time

	worker   *background.Worker
	stopLoop context.CancelFunc
	loopDone chan struct{}
	inFlight sync.Map // user id → struct{}: a read is queued or running
	// authFailures counts consecutive rejected logins per user id (int).
	authFailures sync.Map
}

// NewService wires the mail reader. engines is the AI layer (*ai.Registry); emit forwards
// events to the frontend (main.go passes the Wails event manager; tests pass a recorder).
func NewService(db *bun.DB, session *users.Session, store *Store, engines extractor, emit func(name string, data any)) *Service {
	return &Service{db: db, session: session, store: store, ai: engines, dial: dialTLS, emit: emit, now: time.Now}
}

func (s *Service) ServiceName() string { return "MailSyncService" }

// ServiceStartup starts the worker and the auto-sync loop; both stop in ServiceShutdown.
func (s *Service) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.worker = background.New(16)
	s.worker.Start(ctx, 1) // one at a time: reads never overlap, nor their AI calls
	loopCtx, cancel := context.WithCancel(ctx)
	s.stopLoop = cancel
	s.loopDone = make(chan struct{})
	go func() {
		defer close(s.loopDone)
		s.autoSyncLoop(loopCtx)
	}()
	return nil
}

func (s *Service) ServiceShutdown() error {
	if s.stopLoop != nil {
		s.stopLoop()
		<-s.loopDone
	}
	if s.worker != nil {
		s.worker.Stop()
	}
	return nil
}

func (s *Service) noteAuthFailure(uid int64) {
	n := 1
	if v, ok := s.authFailures.Load(uid); ok {
		n = v.(int) + 1 // only ints are stored here
	}
	s.authFailures.Store(uid, n)
}

// authPaused reports whether auto-sync should skip uid's mailbox for now.
func (s *Service) authPaused(uid int64) bool {
	v, ok := s.authFailures.Load(uid)
	return ok && v.(int) >= maxAuthFailures // only ints are stored here
}

func (s *Service) autoSyncLoop(ctx context.Context) {
	timer := time.NewTimer(firstAutoSync)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			s.enqueueAutoSyncs(ctx)
			timer.Reset(autoSyncEvery)
		}
	}
}

// enqueueAutoSyncs queues every live profile's mailbox with auto-sync on; each read runs with
// its own account's user id, whatever profile is active.
func (s *Service) enqueueAutoSyncs(ctx context.Context) {
	uids, err := s.autoSyncAccounts(ctx)
	if err != nil {
		slog.Error("mailsync: listing accounts", "err", err)
		return
	}
	for _, uid := range uids {
		if err := s.enqueue(uid); err != nil && !errors.Is(err, errBusy) {
			slog.Error("mailsync: queueing auto-sync", "user", uid, "err", err)
		}
	}
}

// autoSyncAccounts lists the profiles whose mailbox auto-sync should read now. A profile in the
// trash is not read; a purged one's settings and password are deleted (purging a profile goes
// through the database only, which does not hold them).
func (s *Service) autoSyncAccounts(ctx context.Context) ([]int64, error) {
	accounts, err := s.store.List()
	if err != nil {
		return nil, err
	}
	var live, all []int64
	if err := s.db.NewSelect().Model((*users.User)(nil)).Column("id").Scan(ctx, &live); err != nil {
		return nil, fmt.Errorf("listing profiles: %w", err)
	}
	if err := s.db.NewSelect().Model((*users.User)(nil)).Column("id").WhereAllWithDeleted().Scan(ctx, &all); err != nil {
		return nil, fmt.Errorf("listing profiles: %w", err)
	}
	var out []int64
	for _, acc := range accounts {
		switch {
		case !slices.Contains(all, acc.UserID):
			if err := s.store.Delete(acc.UserID); err != nil {
				slog.Error("mailsync: forgetting a purged profile's mailbox", "user", acc.UserID, "err", err)
			}
		case !acc.AutoSync || !slices.Contains(live, acc.UserID):
		case s.authPaused(acc.UserID):
			slog.Warn("mailsync: auto-sync en pausa por contraseña rechazada", "user", acc.UserID)
		default:
			out = append(out, acc.UserID)
		}
	}
	return out, nil
}

var errBusy = errors.New("read already queued or running")

func (s *Service) enqueue(uid int64) error {
	if s.worker == nil {
		return errors.New("mail worker not started")
	}
	if _, busy := s.inFlight.LoadOrStore(uid, struct{}{}); busy {
		return errBusy
	}
	err := s.worker.Enqueue(func(ctx context.Context) error {
		defer s.inFlight.Delete(uid)
		return s.runSync(ctx, uid)
	})
	if err != nil {
		s.inFlight.Delete(uid)
		return fmt.Errorf("queueing mail read: %w", err)
	}
	return nil
}

// runSync reads uid's mailbox (re-loaded, so the watermark is fresh), records the outcome and
// tells the frontend.
func (s *Service) runSync(ctx context.Context, uid int64) error {
	acc, err := s.store.Load(uid)
	if err != nil {
		return err
	}
	if acc == nil {
		return nil // disconnected while queued
	}
	sum, engine, syncErr := s.syncAccount(ctx, acc)
	now := s.now()
	if _, err := s.store.Update(uid, func(a *Account) *Account {
		if a == nil {
			return nil
		}
		if syncErr != nil {
			a.LastError = errorText(syncErr)
		} else {
			a.LastError, a.LastSyncedAt = "", &now
		}
		if sum != (SyncSummary{}) || syncErr == nil {
			a.Last = sum
		}
		if engine != "" {
			a.LastEngine = engine
		}
		return a
	}); err != nil {
		return fmt.Errorf("recording the read: %w", err)
	}
	ev := SyncEvent{UserID: uid, Engine: engine, Summary: &sum}
	if syncErr != nil {
		ev.Error = errorText(syncErr)
	}
	if s.emit != nil {
		s.emit(EventSyncDone, ev)
	}
	return syncErr
}

// ---------- bound methods (all scoped to the active profile) ----------

func notConfigured() *shared.AppError {
	return shared.NewError(shared.ErrNotFound, "no hay un correo configurado para este perfil")
}

func internal(err error) *shared.AppError { return shared.NewError(shared.ErrInternal, err.Error()) }

func (s *Service) GetMailState(_ context.Context) MailStateResult {
	uid := s.session.Active()
	acc, err := s.store.Load(uid)
	if err != nil {
		return MailStateResult{Error: internal(err)}
	}
	if acc == nil {
		return MailStateResult{Data: &MailState{Engine: ai.Auto, Fallback: true}}
	}
	_, syncing := s.inFlight.Load(uid)
	_, pwErr := s.store.Password(uid)
	return MailStateResult{Data: &MailState{
		Configured: true, HasPassword: pwErr == nil,
		Host: acc.Host, Port: acc.Port, Username: acc.Username, Folder: acc.Folder,
		StartDate: acc.StartDate, AutoSync: acc.AutoSync, ReadAll: acc.ReadAll, ReviewAll: acc.ReviewAll, Extra: acc.Extra,
		Engine: acc.Engine, Model: acc.Model, Notes: acc.Notes, LocalOnly: acc.LocalOnly, Fallback: acc.Fallback,
		Syncing: syncing, LastSyncedAt: acc.LastSyncedAt, LastError: acc.LastError,
		LastEngine: acc.LastEngine, Last: acc.Last,
	}}
}

func validateInput(in AccountInput, today time.Time) (AccountInput, *shared.AppError) {
	in.Host = strings.ToLower(strings.TrimSpace(in.Host))
	in.Username = strings.TrimSpace(in.Username)
	in.Folder = strings.TrimSpace(in.Folder)
	in.StartDate = strings.TrimSpace(in.StartDate)
	in.Extra = strings.TrimSpace(in.Extra)
	in.Model = strings.TrimSpace(in.Model)
	in.Notes = strings.TrimSpace(in.Notes)
	if in.Host == "" {
		in.Host = gmailHost
	}
	if _, err := mail.ParseAddress(in.Username); err != nil {
		return in, shared.NewError(shared.ErrValidation, "el usuario debe ser tu dirección de correo")
	}
	if in.Port == 0 {
		in.Port = defaultPort
	}
	if in.Port < 1 || in.Port > 65535 {
		return in, shared.NewError(shared.ErrValidation, "puerto inválido: "+strconv.Itoa(in.Port))
	}
	if in.Folder == "" {
		in.Folder = defaultFolder
	}
	// Google shows app passwords as four groups ("abcd efgh ijkl mnop"); they never contain
	// spaces, so a pasted one is accepted either way.
	if strings.Contains(in.Host, "gmail") {
		in.Password = strings.Join(strings.Fields(in.Password), "")
	}
	if in.StartDate == "" {
		in.StartDate = today.Format(dateLayout)
	}
	if _, err := time.Parse(dateLayout, in.StartDate); err != nil {
		return in, shared.NewError(shared.ErrValidation, "fecha de inicio inválida (use YYYY-MM-DD)")
	}
	switch {
	case in.Engine == "":
		in.Engine = ai.Auto
	case in.Engine != ai.Auto && !ai.Valid(in.Engine):
		return in, shared.NewError(shared.ErrValidation, "motor de IA desconocido: "+string(in.Engine))
	}
	if in.Model != "" && !ai.ValidModel(in.Model) {
		return in, shared.NewError(shared.ErrValidation, "nombre de modelo inválido: "+in.Model)
	}
	if utf8.RuneCountInString(in.Notes) > maxNotes {
		return in, shared.NewError(shared.ErrValidation, "las indicaciones para la IA admiten hasta "+strconv.Itoa(maxNotes)+" caracteres")
	}
	if in.LocalOnly && in.Engine != ai.Auto && in.Engine != ai.Local {
		return in, shared.NewError(shared.ErrValidation, "con «solo IA local» el motor debe ser Automático u Ollama")
	}
	return in, nil
}

// SaveMailAccount creates or updates the active profile's mailbox and AI setup. Changing where
// mail is read from (server, user, folder, start date) restarts the incremental read.
func (s *Service) SaveMailAccount(_ context.Context, in AccountInput) OpResult {
	in, aerr := validateInput(in, s.now())
	if aerr != nil {
		return OpResult{Error: aerr}
	}
	uid := s.session.Active()
	current, err := s.store.Load(uid)
	if err != nil {
		return OpResult{Error: internal(err)}
	}
	if in.Password == "" {
		if _, err := s.store.Password(uid); current == nil || err != nil {
			return OpResult{Error: shared.NewError(shared.ErrValidation, "la contraseña de aplicación es obligatoria")}
		}
	} else if err := s.store.SetPassword(uid, in.Password); err != nil {
		return OpResult{Error: internal(err)}
	}
	_, err = s.store.Update(uid, func(acc *Account) *Account {
		if acc == nil {
			acc = &Account{}
		}
		moved := acc.Host != in.Host || acc.Username != in.Username || acc.Folder != in.Folder || acc.StartDate != in.StartDate
		acc.Host, acc.Port, acc.Username, acc.Folder, acc.StartDate = in.Host, in.Port, in.Username, in.Folder, in.StartDate
		acc.AutoSync, acc.ReadAll, acc.ReviewAll, acc.Extra = in.AutoSync, in.ReadAll, in.ReviewAll, in.Extra
		acc.Engine, acc.Model, acc.Notes, acc.LocalOnly, acc.Fallback = in.Engine, in.Model, in.Notes, in.LocalOnly, in.Fallback
		// The last error belongs to the settings that produced it (typically a rejected
		// password): new settings start clean until they are tried.
		acc.LastError = ""
		if moved {
			acc.UIDValidity, acc.LastUID, acc.LastSyncedAt = 0, 0, nil
		}
		return acc
	})
	if err != nil {
		return OpResult{Error: internal(err)}
	}
	s.authFailures.Delete(uid) // new settings or password: give auto-sync another chance
	return OpResult{}
}

// TestMailConnection logs in and opens the folder, without fetching mail. Its outcome replaces
// the mailbox's last error, so the status shown next to the settings reflects the latest try.
func (s *Service) TestMailConnection(ctx context.Context) OpResult {
	uid := s.session.Active()
	acc, err := s.store.Load(uid)
	if err != nil {
		return OpResult{Error: internal(err)}
	}
	if acc == nil {
		return OpResult{Error: notConfigured()}
	}
	aerr := s.tryConnect(ctx, acc)
	if _, err := s.store.Update(uid, func(a *Account) *Account {
		if a == nil {
			return nil
		}
		a.LastError = ""
		if aerr != nil {
			a.LastError = aerr.Message
		}
		return a
	}); err != nil {
		return OpResult{Error: internal(fmt.Errorf("recording connection test: %w", err))}
	}
	return OpResult{Error: aerr}
}

// tryConnect logs in to acc's server and opens its folder within connectTimeout.
func (s *Service) tryConnect(ctx context.Context, acc *Account) *shared.AppError {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	sess, err := s.open(ctx, acc)
	if err != nil {
		if ae, ok := errors.AsType[*shared.AppError](err); ok {
			return ae
		}
		return shared.NewError(shared.ErrValidation, "no se pudo conectar: "+err.Error())
	}
	_ = sess.client.Logout().Wait() // best-effort: the connection test already succeeded
	sess.close()
	return nil
}

// SyncNow queues a read of the active profile's mailbox and returns at once; the outcome
// arrives as EventSyncDone.
func (s *Service) SyncNow(_ context.Context) OpResult {
	uid := s.session.Active()
	acc, err := s.store.Load(uid)
	if err != nil {
		return OpResult{Error: internal(err)}
	}
	if acc == nil {
		return OpResult{Error: notConfigured()}
	}
	if err := s.enqueue(uid); errors.Is(err, errBusy) {
		return OpResult{Error: shared.NewError(shared.ErrConflict, "ya hay una revisión del correo en curso")}
	} else if err != nil {
		return OpResult{Error: internal(err)}
	}
	return OpResult{}
}

// ResyncMailFrom forgets the watermark so the next read starts again at `since`. Emails whose
// movements are already in the inbox are skipped, not read again.
func (s *Service) ResyncMailFrom(_ context.Context, since string) OpResult {
	if _, err := time.Parse(dateLayout, since); err != nil {
		return OpResult{Error: shared.NewError(shared.ErrValidation, "fecha inválida (use YYYY-MM-DD)")}
	}
	found := false
	_, err := s.store.Update(s.session.Active(), func(acc *Account) *Account {
		if acc == nil {
			return nil
		}
		found = true
		acc.StartDate, acc.UIDValidity, acc.LastUID, acc.LastSyncedAt = since, 0, 0, nil
		return acc
	})
	if err != nil {
		return OpResult{Error: internal(err)}
	}
	if !found {
		return OpResult{Error: notConfigured()}
	}
	return OpResult{}
}

// DisconnectMail forgets the active profile's mailbox and password. Movements already imported
// stay in the inbox.
func (s *Service) DisconnectMail(_ context.Context) OpResult {
	uid := s.session.Active()
	acc, err := s.store.Load(uid)
	if err != nil {
		return OpResult{Error: internal(err)}
	}
	if acc == nil {
		return OpResult{Error: notConfigured()}
	}
	if err := s.store.Delete(uid); err != nil {
		return OpResult{Error: internal(err)}
	}
	s.authFailures.Delete(uid)
	return OpResult{}
}

// ListAIEngines reports every AI engine's state on this computer (installed, signed in, ready).
func (s *Service) ListAIEngines(ctx context.Context) EnginesResult {
	return EnginesResult{Data: s.ai.Catalog(ctx)}
}

// sampleEmail is an invented purchase alert with a known answer, for «Probar».
var sampleEmail = Message{
	MessageID: "<prueba@app-finance>",
	From:      "alertas@banco.example",
	Subject:   "Compra con tarjeta de crédito",
	Date:      time.Date(2026, 12, 10, 13, 5, 0, 0, time.UTC),
	Text: "Estimado cliente:\nLe informamos que se realizó una compra por $23.990 con su tarjeta de " +
		"crédito terminada en 4321 en FARMACIA DEL BARRIO el 10/12/2026 a las 13:05.\n" +
		"Si no reconoce esta compra, llame al 600 000 0000.",
}

// sampleCategories are what «Probar» offers the AI for the sample email (the right one is Salud).
var sampleCategories = []string{"Supermercado", "Salud", "Transporte", "Restaurantes"}

// TestAIEngine reads the sample email with one engine (no fallback) and reports what it found
// and how long it took. An engine that cannot run answers its failure kind in Data, not an
// error: the settings screen shows it next to that engine.
func (s *Service) TestAIEngine(ctx context.Context, engine ai.EngineID, model string) EngineTestResult {
	if !ai.Valid(engine) {
		return EngineTestResult{Error: shared.NewError(shared.ErrValidation, "motor de IA desconocido: "+string(engine))}
	}
	ctx, cancel := context.WithTimeout(ctx, engineTestTime)
	defer cancel()
	start := time.Now()
	res, _, err := readWithAI(ctx, s.ai, ai.Choice{Engine: engine}, strings.TrimSpace(model),
		[]Message{sampleEmail}, []string{sampleEmail.MessageID}, sampleCategories, "")
	out := &EngineTest{Engine: engine, Millis: time.Since(start).Milliseconds()}
	if err != nil {
		out.ErrorKind = ai.KindOf(err)
		return EngineTestResult{Data: out}
	}
	r := res[0]
	out.Purchase = r.purchase && r.err == nil
	if out.Purchase {
		c := r.batch.Items[0]
		out.Amount, out.Merchant, out.Date, out.Category = c.Amount, c.Description, c.Date, r.categories[0]
		out.Correct = len(r.batch.Items) == 1 && c.Amount == "23990" && c.Date == "2026-12-10" &&
			c.CardLastDigits == "4321" && strings.Contains(strings.ToUpper(c.Description), "FARMACIA") && out.Category == "Salud"
	}
	return EngineTestResult{Data: out}
}
