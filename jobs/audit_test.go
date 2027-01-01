package jobs

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fromix-de/libgate/store"
)

func TestPruneAudit(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"), time.Second, store.Schema{Migrations: fstest.MapFS{}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	add := func(age int, action string) {
		t.Helper()
		if err := db.Q().AddAudit(ctx, store.AuditEntry{Time: time.Now().AddDate(0, 0, -age), Username: "admin", Action: action}); err != nil {
			t.Fatal(err)
		}
	}
	add(400, "rule.create")
	add(300, "rule.delete")
	add(250, "settings.save")
	add(10, "user.create")
	days := 0
	run := func(want ...string) {
		t.Helper()
		if err := PruneAudit(db, func() int { return days }, []string{"rule.", "group."}, slog.New(slog.NewTextHandler(io.Discard, nil)))(ctx); err != nil {
			t.Fatal(err)
		}
		entries, err := db.Q().ListAudit(ctx, store.AuditFilter{}, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		var actions []string
		for _, entry := range entries {
			actions = append(actions, entry.Action)
		}
		if !slices.Equal(actions, want) {
			t.Errorf("%d days: %v, want %v", days, actions, want)
		}
	}
	run("user.create", "settings.save", "rule.delete", "rule.create")
	days = 100
	run("audit.prune", "user.create", "rule.delete")
	run("audit.prune", "user.create", "rule.delete")
	// The removal of an old record does not create a new one.
	add(200, "audit.prune")
	run("audit.prune", "user.create", "rule.delete")
}
