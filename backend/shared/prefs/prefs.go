// Package prefs persists user preferences to a JSON file in a fixed OS location
// (app-support dir), independent of the SQLite database location — because the DB
// folder is itself one of the preferences (chicken-and-egg).
package prefs

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

const DefaultDriveFolder = "App Finance Backups"

// Prefs are user-configurable settings edited from the Settings view.
type Prefs struct {
	DBFolder          string `json:"dbFolder"`          // explicit folder for the live DB (empty = use config)
	DriveFolderName   string `json:"driveFolderName"`   // backup folder name in Google Drive
	DriveFolderID     string `json:"driveFolderId"`     // cached Drive folder id
	DriveFileID       string `json:"driveFileId"`       // cached Drive backup file id
	DriveEmail        string `json:"driveEmail"`        // connected account email (for display)
	BackupOnClose     bool   `json:"backupOnClose"`     // run backup when the app closes
	OAuthClientID     string `json:"oauthClientId"`     // optional override of the baked-in client
	OAuthClientSecret string `json:"oauthClientSecret"` // optional override of the baked-in client
	ActiveUserID      int64  `json:"activeUserId"`      // selected finance profile (0 = default to first user)
	// DeviceID names this computer in the database's sync vector
	// (db.MarkShared). It lives here, not in the database: the database file
	// travels between devices.
	DeviceID string `json:"deviceId"`
	// LastDueReminder is the day (YYYY-MM-DD) the due-date notification last
	// went out: at most one a day, however often the app opens.
	LastDueReminder string `json:"lastDueReminder"`
}

// mu serializes every read-modify-write of the prefs file: bound calls
// (SwitchUser, the Settings view) and background work (the backup runner, the
// due-date reminder) update different fields concurrently, and without it the
// last save would drop the others' changes. Plain reads need no lock: save
// replaces the file with an atomic rename, so Load never sees a torn write.
var mu sync.Mutex

// DeviceID returns this computer's sync id, creating it on first use. The
// check and the creation happen under one lock, so two callers racing on a
// fresh install cannot mint different ids.
func DeviceID(appName string) string {
	if id := Load(appName).DeviceID; id != "" {
		return id
	}
	var id string
	if err := UpdateErr(appName, func(p *Prefs) {
		if p.DeviceID == "" {
			p.DeviceID = newDeviceID()
		}
		id = p.DeviceID
	}); err != nil {
		// The id still names this run; the next start mints another, which the
		// sync vector treats as a new device.
		slog.Warn("prefs: no se pudo guardar el id de dispositivo", "err", err)
	}
	return id
}

func newDeviceID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand does not fail on supported platforms; a fixed id would
		// only merge this computer with another that also failed.
		slog.Warn("prefs: id de dispositivo sin aleatoriedad", "err", err)
	}
	return "escritorio-" + hex.EncodeToString(b)
}

func defaults() Prefs {
	return Prefs{
		DriveFolderName: DefaultDriveFolder,
		BackupOnClose:   true,
	}
}

// Dir is the fixed app-support directory where prefs and the Google token live.
func Dir(appName string) string {
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(os.Getenv("APPDATA"), appName)
	case "darwin":
		home, _ := os.UserHomeDir()
		return filepath.Join(home, "Library", "Application Support", appName)
	default:
		home, _ := os.UserHomeDir()
		return filepath.Join(home, ".local", "share", appName)
	}
}

func filePath(appName string) string { return filepath.Join(Dir(appName), "prefs.json") }

// TokenPath is where the Google OAuth token is stored (per machine, never shared).
func TokenPath(appName string) string { return filepath.Join(Dir(appName), "google-token.json") }

// Load returns the saved prefs, or sensible defaults when the file is absent.
// An unreadable or corrupt file is logged and falls back to defaults.
func Load(appName string) Prefs {
	p := defaults()
	b, err := os.ReadFile(filePath(appName))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("prefs: no se pudo leer, usando valores por defecto", "err", err)
		}
		return p
	}
	if err := json.Unmarshal(b, &p); err != nil {
		slog.Warn("prefs: archivo corrupto, usando valores por defecto", "err", err)
		return defaults()
	}
	if p.DriveFolderName == "" {
		p.DriveFolderName = DefaultDriveFolder
	}
	return p
}

// save writes prefs (0600) to the app-support dir. It writes a temp file and
// renames it over the old one, so a crash mid-write never leaves a torn file.
// Unexported: every write goes through UpdateErr, which holds mu.
func save(appName string, p Prefs) error {
	if err := os.MkdirAll(Dir(appName), 0o755); err != nil {
		return fmt.Errorf("prefs: crear carpeta: %w", err)
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("prefs: serializar: %w", err)
	}
	tmp, err := os.CreateTemp(Dir(appName), "prefs-*.json")
	if err != nil {
		return fmt.Errorf("prefs: archivo temporal: %w", err)
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return fmt.Errorf("prefs: escribir: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("prefs: cerrar: %w", err)
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return fmt.Errorf("prefs: permisos: %w", err)
	}
	if err := os.Rename(tmp.Name(), filePath(appName)); err != nil {
		return fmt.Errorf("prefs: reemplazar: %w", err)
	}
	return nil
}

// UpdateErr loads the prefs, applies fn and saves them, all under mu, and
// returns the save error — for callers whose operation IS the preference.
func UpdateErr(appName string, fn func(*Prefs)) error {
	mu.Lock()
	defer mu.Unlock()
	p := Load(appName)
	fn(&p)
	return save(appName, p)
}

// Update is UpdateErr with failures logged rather than returned: callers use it
// after the real operation already succeeded, where losing a remembered
// preference must not turn success into an error.
func Update(appName string, fn func(*Prefs)) {
	if err := UpdateErr(appName, fn); err != nil {
		slog.Warn("prefs: no se pudo guardar", "err", err)
	}
}
