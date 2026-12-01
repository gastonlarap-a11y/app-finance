package users_test

import (
	"testing"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
	"github.com/gastonlarap-a11y/app-finance/backend/users"
)

func TestRenameUser(t *testing.T) {
	ctx := t.Context()
	bdb := openMigrated(t)
	usr := users.NewService(bdb, users.NewSession(), "test-app-finance-rename")

	camila := usr.CreateUser(ctx, "Camila")
	if camila.Error != nil {
		t.Fatalf("CreateUser: %v", camila.Error)
	}
	trashed := usr.CreateUser(ctx, "Borrado")
	if trashed.Error != nil {
		t.Fatalf("CreateUser: %v", trashed.Error)
	}
	if res := usr.DeleteUser(ctx, trashed.Data.ID); res.Error != nil {
		t.Fatalf("DeleteUser: %v", res.Error)
	}

	tests := []struct {
		name     string
		id       int64
		newName  string
		wantCode string // "" = success
		wantName string
	}{
		{name: "trims and saves", id: camila.Data.ID, newName: "  Cami  ", wantName: "Cami"},
		{name: "empty name is a validation error", id: camila.Data.ID, newName: "   ", wantCode: shared.ErrValidation},
		{name: "unknown profile", id: 9999, newName: "X", wantCode: shared.ErrNotFound},
		{name: "a profile in the trash cannot be renamed", id: trashed.Data.ID, newName: "X", wantCode: shared.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := usr.RenameUser(ctx, tt.id, tt.newName)
			if tt.wantCode != "" {
				if res.Error == nil || res.Error.Code != tt.wantCode {
					t.Fatalf("error = %+v, want code %s", res.Error, tt.wantCode)
				}
				return
			}
			if res.Error != nil {
				t.Fatalf("RenameUser: %v", res.Error)
			}
			// The whole row comes back (parity with the web engine), not just id+name.
			if res.Data.Name != tt.wantName || res.Data.ID != tt.id || res.Data.CreatedAt.IsZero() {
				t.Fatalf("data = %+v, want the saved profile with its createdAt", res.Data)
			}
			list, err := usr.ListUsers(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, u := range list {
				if u.ID == tt.id && (u.Name != tt.wantName || !u.CreatedAt.Equal(res.Data.CreatedAt)) {
					t.Fatalf("listed %+v, renamed %+v", u, res.Data)
				}
			}
		})
	}
}
