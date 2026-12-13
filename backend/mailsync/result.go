package mailsync

import (
	"time"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/ai"
)

// Concrete Result types (no generics — safest for the Wails binding generator).

type OpResult struct {
	Error *shared.AppError `json:"error,omitempty"`
}

// AccountInput is what the settings form saves. An empty Password keeps the stored one.
type AccountInput struct {
	Host      string      `json:"host"` // "" = Gmail
	Port      int         `json:"port"` // 0 = 993
	Username  string      `json:"username"`
	Password  string      `json:"password"`
	Folder    string      `json:"folder"`    // "" = INBOX
	StartDate string      `json:"startDate"` // YYYY-MM-DD
	AutoSync  bool        `json:"autoSync"`
	ReadAll   bool        `json:"readAll"`
	ReviewAll bool        `json:"reviewAll"` // leave every purchase in the inbox
	Extra     string      `json:"extra"`
	Engine    ai.EngineID `json:"engine"` // "" = automatic
	Model     string      `json:"model"`
	Notes     string      `json:"notes"` // the person's hints for the AI, ≤ maxNotes characters
	LocalOnly bool        `json:"localOnly"`
	Fallback  bool        `json:"fallback"`
}

// SyncSummary reports one read of one mailbox and what became of its emails.
type SyncSummary struct {
	Messages   int `json:"messages"`   // new emails in the folder
	Skipped    int `json:"skipped"`    // left out by the prefilter
	Read       int `json:"read"`       // sent to the AI
	Purchases  int `json:"purchases"`  // the AI found a purchase in them
	Unreadable int `json:"unreadable"` // the AI's answer for them did not hold up
	NoAmount   int `json:"noAmount"`   // purchases whose email shows no amount (order confirmations)
	Confirmed  int `json:"confirmed"`  // movements that became expenses on their own
	Merged     int `json:"merged"`     // movements that completed an expense entered by hand
	Pending    int `json:"pending"`    // movements left in the inbox for the user
	Duplicates int `json:"duplicates"` // already in the inbox
	Reconciled int `json:"reconciled"` // a statement already had them
}

// MailState is the active profile's mailbox settings plus the outcome of its last read.
type MailState struct {
	Configured   bool        `json:"configured"`
	HasPassword  bool        `json:"hasPassword"`
	Host         string      `json:"host"`
	Port         int         `json:"port"`
	Username     string      `json:"username"`
	Folder       string      `json:"folder"`
	StartDate    string      `json:"startDate"`
	AutoSync     bool        `json:"autoSync"`
	ReadAll      bool        `json:"readAll"`
	ReviewAll    bool        `json:"reviewAll"`
	Extra        string      `json:"extra"`
	Engine       ai.EngineID `json:"engine"`
	Model        string      `json:"model"`
	Notes        string      `json:"notes"`
	LocalOnly    bool        `json:"localOnly"`
	Fallback     bool        `json:"fallback"`
	Syncing      bool        `json:"syncing"`
	LastSyncedAt *time.Time  `json:"lastSyncedAt"`
	LastError    string      `json:"lastError"`
	LastEngine   ai.EngineID `json:"lastEngine"`
	Last         SyncSummary `json:"last"`
}

type MailStateResult struct {
	Data  *MailState       `json:"data,omitempty"`
	Error *shared.AppError `json:"error,omitempty"`
}

// EnginesResult lists every AI engine with its state on this computer.
type EnginesResult struct {
	Data  []ai.Status      `json:"data"`
	Error *shared.AppError `json:"error,omitempty"`
}

// EngineTest is the outcome of reading the built-in sample email with one engine.
type EngineTest struct {
	Engine    ai.EngineID `json:"engine"`
	Millis    int64       `json:"millis"`
	Purchase  bool        `json:"purchase"`
	Amount    string      `json:"amount"`
	Merchant  string      `json:"merchant"`
	Date      string      `json:"date"`
	Category  string      `json:"category"`
	Correct   bool        `json:"correct"` // the sample's known answer came back
	ErrorKind ai.Kind     `json:"errorKind,omitempty"`
}

type EngineTestResult struct {
	Data  *EngineTest      `json:"data,omitempty"`
	Error *shared.AppError `json:"error,omitempty"`
}

// SyncEvent is the payload of EventSyncDone, emitted after every read.
type SyncEvent struct {
	UserID  int64        `json:"userId"`
	Engine  ai.EngineID  `json:"engine,omitempty"`
	Summary *SyncSummary `json:"summary,omitempty"`
	Error   string       `json:"error,omitempty"`
}
