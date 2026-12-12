package mailsync

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestStoreKeepsEachProfileApartInPrivateFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mail")
	s := NewStore(dir)
	if acc, err := s.Load(1); acc != nil || err != nil {
		t.Fatalf("Load before any save = %v, %v", acc, err)
	}
	if list, err := s.List(); len(list) != 0 || err != nil {
		t.Fatalf("List before any save = %v, %v", list, err)
	}
	for uid, user := range map[int64]string{1: "a@x.test", 2: "b@x.test"} {
		if _, err := s.Update(uid, func(*Account) *Account { return &Account{UserID: 99, Username: user} }); err != nil {
			t.Fatal(err)
		}
		if err := s.SetPassword(uid, "pw-"+user); err != nil {
			t.Fatal(err)
		}
	}
	if acc, _ := s.Load(1); acc.Username != "a@x.test" || acc.UserID != 1 {
		t.Fatalf("Load(1) = %+v, want its own account (the file name decides the user)", acc)
	}
	if pw, _ := s.Password(2); pw != "pw-b@x.test" {
		t.Fatalf("Password(2) = %q", pw)
	}
	if list, _ := s.List(); len(list) != 2 {
		t.Fatalf("List = %d accounts, want 2", len(list))
	}
	if runtime.GOOS != "windows" {
		for _, name := range []string{"account-1.json", "account-1.secret"} {
			fi, err := os.Stat(filepath.Join(dir, name))
			if err != nil || fi.Mode().Perm() != 0o600 {
				t.Fatalf("%s: %v, %v; want 0600", name, fi.Mode(), err)
			}
		}
		if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
			t.Fatalf("folder mode = %v, want 0700", fi.Mode())
		}
	}
	// nil from fn changes nothing.
	if _, err := s.Update(1, func(*Account) *Account { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(1); err != nil {
		t.Fatal(err)
	}
	if acc, _ := s.Load(1); acc != nil {
		t.Fatal("account still there after Delete")
	}
	if _, err := s.Password(1); !errors.Is(err, ErrNoPassword) {
		t.Fatalf("password after Delete = %v", err)
	}
	if err := s.Delete(1); err != nil {
		t.Fatalf("second Delete = %v, want nil", err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == "" {
			t.Errorf("leftover temp file %s", e.Name())
		}
	}
}
