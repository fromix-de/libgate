package store

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLogAudit checks that stored entries, and only these, are logged.
func TestLogAudit(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "test.db"), time.Second, Schema{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var out bytes.Buffer
	db.LogAudit(slog.New(slog.NewTextHandler(&out, nil)))
	entry := func(action string) AuditEntry {
		return AuditEntry{Time: time.Now(), Username: "admin", RemoteAddr: "192.0.2.1", Action: action, Details: "a\nmsg=forged"}
	}
	if err := db.Q().AddAudit(ctx, entry("direct")); err != nil {
		t.Fatal(err)
	}
	if err := db.InTx(ctx, func(q Queries) error {
		if err := q.AddAudit(ctx, entry("committed")); err != nil {
			return err
		}
		if strings.Contains(out.String(), "committed") {
			t.Error("entry logged before the commit")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("failed")
	if err := db.InTx(ctx, func(q Queries) error {
		return errors.Join(q.AddAudit(ctx, entry("undone")), failure)
	}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	log := out.String()
	if strings.Count(log, "\n") != 2 || strings.Contains(log, "undone") {
		t.Errorf("log = %q", log)
	}
	for _, want := range []string{"action=direct", "action=committed", "user=admin", "remote=192.0.2.1", `details="a\nmsg=forged"`} {
		if !strings.Contains(log, want) {
			t.Errorf("%s missing in %q", want, log)
		}
	}
}

// A browser that closes the connection in time must not leave its action out
// of the audit log.
func TestAuditOutlivesTheRequest(t *testing.T) {
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"), time.Second, Schema{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := db.Q().AddAudit(ctx, AuditEntry{Time: time.Now(), Username: "admin", Action: "backup.download"}); err != nil {
		t.Fatal(err)
	}
	if entries, err := db.Q().ListAudit(context.Background(), AuditFilter{}, 0, 10); err != nil || len(entries) != 1 {
		t.Errorf("entries = %v, %v", entries, err)
	}
}
