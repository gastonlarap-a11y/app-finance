package prefs

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

const testApp = "test-app-finance-prefs"

// isolate points Dir at a temp folder (HOME on macOS/Linux, APPDATA on
// Windows), so the tests never touch the developer's real app-support folder.
func isolate(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", home)
}

func TestUpdateErrConcurrentWritersLoseNothing(t *testing.T) {
	isolate(t)
	const writers = 50
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			// A read-modify-write of a counter: any lost update shows in the total.
			if err := UpdateErr(testApp, func(p *Prefs) { p.ActiveUserID++ }); err != nil {
				t.Errorf("writer %d: %v", i, err)
			}
		})
		// Another field written at the same time must survive too.
		wg.Go(func() { Update(testApp, func(p *Prefs) { p.LastDueReminder = "2026-12-01" }) })
	}
	wg.Wait()

	got := Load(testApp)
	if got.ActiveUserID != writers {
		t.Fatalf("ActiveUserID = %d after %d increments: updates were lost", got.ActiveUserID, writers)
	}
	if got.LastDueReminder != "2026-12-01" {
		t.Fatalf("LastDueReminder = %q, want the concurrent write kept", got.LastDueReminder)
	}
}

func TestUpdateErrReportsASaveFailure(t *testing.T) {
	isolate(t)
	// A file where the prefs folder should be: the folder cannot be created.
	dir := Dir(testApp)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpdateErr(testApp, func(p *Prefs) { p.BackupOnClose = false }); err == nil {
		t.Fatal("UpdateErr returned nil although the prefs could not be saved")
	}
}

func TestDeviceIDIsCreatedOnceUnderConcurrency(t *testing.T) {
	isolate(t)
	const callers = 20
	ids := make([]string, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() { ids[i] = DeviceID(testApp) })
	}
	wg.Wait()

	saved := Load(testApp).DeviceID
	if saved == "" {
		t.Fatal("no device id was saved")
	}
	for i, id := range ids {
		if id != saved {
			t.Fatalf("caller %d got %q, saved id is %q: two ids were minted", i, id, saved)
		}
	}
}
