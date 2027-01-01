package store

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"
)

func open(t *testing.T, path string, schema Schema) *Store {
	t.Helper()
	db, err := Open(context.Background(), path, time.Second, schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func count(t *testing.T, db *Store, query string) int {
	t.Helper()
	var value int
	if err := db.Q().Conn().QueryRowContext(context.Background(), query).Scan(&value); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return value
}

func TestProductMigrationsFollowTheCore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	first := fstest.MapFS{"0001_things.sql": {Data: []byte("CREATE TABLE things (id INTEGER PRIMARY KEY, client_id INTEGER REFERENCES clients(id)); INSERT INTO things (id) VALUES (1);")}}
	db := open(t, path, Schema{Migrations: first})
	if count(t, db, "SELECT count(*) FROM things") != 1 || count(t, db, "PRAGMA user_version") != 1 {
		t.Error("first migration not applied")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	second := fstest.MapFS{"0001_things.sql": first["0001_things.sql"], "0002_more.sql": {Data: []byte("INSERT INTO things (id) VALUES (2);")}}
	db = open(t, path, Schema{Migrations: second})
	if count(t, db, "SELECT count(*) FROM things") != 2 || count(t, db, "PRAGMA user_version") != 2 {
		t.Error("upgrade ran migrations twice or not at all")
	}
}

func TestCommittedChangesAreWrittenToDisk(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "test.db"), Schema{})
	if got := count(t, db, "PRAGMA synchronous"); got != 2 {
		t.Errorf("synchronous is %d, want 2 (FULL)", got)
	}
}

func TestFailedMigrationLeavesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	broken := fstest.MapFS{"0001_things.sql": {Data: []byte("CREATE TABLE things (id INTEGER); BROKEN;")}}
	if _, err := Open(context.Background(), path, time.Second, Schema{Migrations: broken}); err == nil {
		t.Fatal("broken migration accepted")
	}
	db := open(t, path, Schema{Migrations: fstest.MapFS{}})
	if count(t, db, "SELECT count(*) FROM sqlite_master WHERE name = 'things'") != 0 {
		t.Error("table of the failed migration exists")
	}
}

func TestTransactionRollsBack(t *testing.T) {
	ctx := context.Background()
	var none fs.FS = fstest.MapFS{}
	db := open(t, filepath.Join(t.TempDir(), "test.db"), Schema{Migrations: none})
	failure := errors.New("stop")
	err := db.InTx(ctx, func(q Queries) error { return errors.Join(q.SetMeta(ctx, "key", "value"), failure) })
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if _, err := db.Q().GetMeta(ctx, "key"); !errors.Is(err, ErrNotFound) {
		t.Errorf("value after rollback: %v", err)
	}
}

// TestNewerDatabaseIsRefused: a program must not work on tables it does not
// know.
func TestNewerDatabaseIsRefused(t *testing.T) {
	for name, statement := range map[string]string{
		"core":    "UPDATE meta SET value = '99' WHERE key = '" + metaCoreSchema + "'",
		"product": "PRAGMA user_version = 99",
	} {
		path := filepath.Join(t.TempDir(), "test.db")
		db := open(t, path, Schema{Migrations: fstest.MapFS{}})
		if _, err := db.db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if db, err := Open(t.Context(), path, time.Second, Schema{Migrations: fstest.MapFS{}}); err == nil {
			db.Close()
			t.Errorf("newer %s schema accepted", name)
		}
	}
}
