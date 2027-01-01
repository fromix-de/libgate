package cli

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/store"
)

func TestCheckHash(t *testing.T) {
	// Only the OpenBSD bcrypt prefix and cost are parsed. Use a dummy payload.
	cost9 := "$2b$09$" + strings.Repeat(".", 53)
	cost12 := "$2b$12$" + strings.Repeat(".", 53)
	if err := checkHash(cost12, 12); err != nil {
		t.Errorf("cost 12: %v", err)
	}
	if err := checkHash(cost9, 12); err == nil {
		t.Error("cost 9 accepted with minimum 12")
	}
	for _, hash := range []string{"", "secret", "$2b$12$short", "$1$abc$def"} {
		if err := checkHash(hash, 10); err == nil {
			t.Errorf("%q accepted", hash)
		}
	}
}

func TestCreateUser(t *testing.T) {
	file := filepath.Join(t.TempDir(), "test.db")
	open := func(ctx context.Context) (*store.Store, error) {
		return store.Open(ctx, file, time.Second, store.Schema{})
	}
	if err := createUser("alice", store.RolesOf(store.RoleAdmin), "hash", open); err != nil {
		t.Fatal(err)
	}
	if err := createUser("alice", store.RolesOf(store.RoleAdmin), "hash", open); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("same name again: %v", err)
	}
	db, err := open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	entries, err := db.Q().ListAudit(t.Context(), store.AuditFilter{}, 0, 10)
	if err != nil || len(entries) != 1 || entries[0].Username != "console" || entries[0].Action != "user.create" || entries[0].Details != "alice role=admin" {
		t.Errorf("audit: %+v, %v", entries, err)
	}
}

func TestResetSecondFactor(t *testing.T) {
	ctx, file := t.Context(), filepath.Join(t.TempDir(), "test.db")
	open := func(ctx context.Context) (*store.Store, error) {
		return store.Open(ctx, file, time.Second, store.Schema{})
	}
	db, err := open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id, err := db.Q().CreateUser(ctx, "alice", "hash", store.RolesOf(store.RoleAdmin), time.Now())
	if err == nil {
		err = db.Q().SetSecondFactor(ctx, id, store.SecondFactor{Secret: "SECRET", Created: time.Now()})
	}
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = resetSecondFactor("nobody", open); err == nil {
		t.Error("unknown user accepted")
	}
	if err = resetSecondFactor("alice", open); err != nil {
		t.Fatal(err)
	}
	if err = resetSecondFactor("alice", open); err == nil {
		t.Error("user without a second factor accepted")
	}
	if db, err = open(ctx); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	user, err := db.Q().UserByName(ctx, "alice")
	if err != nil || user.SecondFactor() {
		t.Fatalf("second factor left: %v", err)
	}
	entries, err := db.Q().ListAudit(ctx, store.AuditFilter{}, 0, 10)
	if err != nil || len(entries) != 1 || entries[0].Username != "console" || entries[0].Action != "user.second_factor.reset" {
		t.Fatalf("audit: %v %v", entries, err)
	}
}
