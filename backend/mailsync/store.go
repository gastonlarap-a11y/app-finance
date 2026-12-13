package mailsync

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gastonlarap-a11y/app-finance/backend/shared/ai"
)

// Account is one profile's mailbox and how its email is read. It is this computer's, not the
// profile's data: it lives in a JSON file beside prefs.json, never in the database, which travels
// to the iPad and to Drive (and whose sync_state a moving watermark would keep dirtying). The
// password is not here either: see Store.Password.
type Account struct {
	UserID    int64  `json:"userId"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Username  string `json:"username"`
	Folder    string `json:"folder"`
	StartDate string `json:"startDate"` // YYYY-MM-DD: nothing older is ever read
	AutoSync  bool   `json:"autoSync"`
	// ReadAll sends every new email to the AI; otherwise only those the prefilter
	// (purchase words, known senders, Extra) lets through.
	ReadAll bool `json:"readAll"`
	// ReviewAll leaves every purchase in the import inbox instead of confirming the plain ones
	// on their own (finance.StageEmail). Off by default: the person asked for automatic.
	ReviewAll bool `json:"reviewAll"`
	// Extra are more words or sender addresses/domains for the prefilter, comma-separated.
	Extra string `json:"extra"`

	Engine ai.EngineID `json:"engine"` // ai.Auto or one engine
	Model  string      `json:"model"`  // "" = the engine's default
	// Notes are the person's own hints for the AI ("las transferencias a personas no son
	// compras"), added to its instructions: they help it decide, never change the answer's form.
	Notes     string `json:"notes"`
	LocalOnly bool   `json:"localOnly"`
	Fallback  bool   `json:"fallback"`

	// Incremental-sync watermark: the next sync asks only for UIDs above LastUID, unless the
	// server reset its UIDs (UIDValidity changed).
	UIDValidity uint32 `json:"uidValidity"`
	LastUID     uint32 `json:"lastUid"`

	LastSyncedAt *time.Time  `json:"lastSyncedAt"`
	LastError    string      `json:"lastError"`
	LastEngine   ai.EngineID `json:"lastEngine"`
	Last         SyncSummary `json:"last"`
}

// Store keeps the accounts (one JSON file per profile) and their passwords (one 0600 file per
// profile) in a folder of the app-support directory. Writes are atomic (temp + rename) and
// serialized: the sync worker and the settings form both write.
type Store struct {
	dir string
	mu  sync.Mutex
}

// NewStore keeps its files in dir (created on first write).
func NewStore(dir string) *Store { return &Store{dir: dir} }

func (s *Store) accountPath(uid int64) string {
	return filepath.Join(s.dir, "account-"+strconv.FormatInt(uid, 10)+".json")
}

func (s *Store) secretPath(uid int64) string {
	return filepath.Join(s.dir, "account-"+strconv.FormatInt(uid, 10)+".secret")
}

// Load is uid's account, or nil when none is configured.
func (s *Store) Load(uid int64) (*Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load(uid)
}

func (s *Store) load(uid int64) (*Account, error) {
	raw, err := os.ReadFile(s.accountPath(uid))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the mail settings: %w", err)
	}
	acc := new(Account)
	if err := json.Unmarshal(raw, acc); err != nil {
		return nil, fmt.Errorf("reading the mail settings: %w", err)
	}
	acc.UserID = uid // the file name is the authority
	return acc, nil
}

// Update loads uid's account, applies fn and saves it, atomically with respect to other writers.
// fn receives nil when there is no account yet and returns the account to save (nil = no change).
func (s *Store) Update(uid int64, fn func(*Account) *Account) (*Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, err := s.load(uid)
	if err != nil {
		return nil, err
	}
	next := fn(acc)
	if next == nil {
		return acc, nil
	}
	next.UserID = uid
	raw, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encoding the mail settings: %w", err)
	}
	if err := s.writeFile(s.accountPath(uid), raw); err != nil {
		return nil, err
	}
	return next, nil
}

// List is every configured account.
func (s *Store) List() ([]*Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing the mail settings: %w", err)
	}
	var out []*Account
	for _, e := range entries {
		id, ok := strings.CutPrefix(e.Name(), "account-")
		if !ok {
			continue
		}
		id, ok = strings.CutSuffix(id, ".json")
		uid, err := strconv.ParseInt(id, 10, 64)
		if !ok || err != nil {
			continue
		}
		acc, err := s.load(uid)
		if err != nil {
			return nil, err
		}
		if acc != nil {
			out = append(out, acc)
		}
	}
	return out, nil
}

// Delete removes uid's account and password; a missing one is not an error.
func (s *Store) Delete(uid int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, path := range []string{s.secretPath(uid), s.accountPath(uid)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("removing the mail settings: %w", err)
		}
	}
	return nil
}

// ErrNoPassword means the profile's account has no stored password.
var ErrNoPassword = errors.New("no mail password stored")

// SetPassword stores uid's mailbox password in a 0600 file (like the Drive token: a keychain
// item is no safer on macOS, where go-keyring's items are readable by any process of the user).
func (s *Store) SetPassword(uid int64, password string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeFile(s.secretPath(uid), []byte(password))
}

// Password is uid's stored mailbox password, or ErrNoPassword.
func (s *Store) Password(uid int64) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(s.secretPath(uid))
	if errors.Is(err, fs.ErrNotExist) {
		return "", ErrNoPassword
	}
	if err != nil {
		return "", fmt.Errorf("reading the mail password: %w", err)
	}
	return string(raw), nil
}

// writeFile writes data to path through a 0600 temp file renamed over it, so a crash mid-write
// never leaves a torn file. Callers hold mu.
func (s *Store) writeFile(path string, data []byte) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("creating the mail folder: %w", err)
	}
	tmp, err := os.CreateTemp(s.dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("creating a temp file: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close() // the chmod error is the one worth reporting
		return fmt.Errorf("protecting the file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close() // the write error is the one worth reporting
		return fmt.Errorf("writing the file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing the file: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("saving the file: %w", err)
	}
	return nil
}
