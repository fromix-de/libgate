// Package store persists all state in SQLite. Every statement uses bound
// parameters; no SQL text is ever assembled from input values.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"time"

	_ "modernc.org/sqlite" // registers the pure Go "sqlite" driver
)

// coreMigrations create the tables every product needs. They have their own
// version in the meta table; user_version counts the product's migrations.
//
//go:embed migrations/*.sql
var coreMigrations embed.FS

// metaCoreSchema is the version of the applied core migrations.
const metaCoreSchema = "core.schema"

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

// ErrConflict is returned when a unique constraint would be violated.
var ErrConflict = errors.New("already exists")

// Querier is implemented by *sql.DB and *sql.Tx.
type Querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Store owns the database handle.
type Store struct {
	db    *sql.DB
	path  string
	audit func(AuditEntry) // see LogAudit
}

// Queries runs statements either directly on the database or inside a
// transaction, depending on how it was obtained.
type Queries struct {
	q     Querier
	audit func(AuditEntry) // called with every audit entry, or nil
}

// Schema describes the tables of a product.
type Schema struct {
	// Migrations holds the numbered *.sql files of the product. They run
	// after those of the core.
	Migrations fs.FS
}

// Open opens (and if necessary creates and migrates) the database at path.
func Open(ctx context.Context, path string, busyTimeout time.Duration, schema Schema) (*Store, error) {
	params := url.Values{}
	params.Add("_pragma", "journal_mode(WAL)")
	params.Add("_pragma", "foreign_keys(1)")
	params.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busyTimeout.Milliseconds()))
	params.Add("_pragma", "temp_store(MEMORY)")
	// A committed change and its audit entry survive a power failure. NORMAL
	// would leave the last transactions in the cache of the system.
	params.Add("_pragma", "synchronous(FULL)")
	params.Set("_txlock", "immediate")
	db, err := sql.Open("sqlite", path+"?"+params.Encode())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	store := &Store{db: db, path: path}
	if err := store.migrate(ctx, schema); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return store, nil
}

// Path returns the database file.
func (s *Store) Path() string { return s.path }

// Close closes the database.
func (s *Store) Close() error {
	return s.db.Close()
}

// Q returns Queries that run outside a transaction.
func (s *Store) Q() Queries {
	return Queries{q: s.db, audit: s.audit}
}

// Conn returns the connection or transaction, for the product's own
// statements.
func (q Queries) Conn() Querier { return q.q }

// Core returns q itself: it reaches the core queries behind those of a
// product, which embed them.
func (q Queries) Core() Queries { return q }

// Snapshot writes a consistent copy of the database to path, which must not
// exist.
func (s *Store) Snapshot(ctx context.Context, path string) error {
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return fmt.Errorf("snapshot database: %w", err)
	}
	return nil
}

// InTx runs fn inside a transaction. The transaction is committed when fn
// returns nil and rolled back otherwise.
func (s *Store) InTx(ctx context.Context, fn func(Queries) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	// Audit entries are reported once they are stored for good.
	var entries []AuditEntry
	if err := fn(Queries{q: tx, audit: func(e AuditEntry) { entries = append(entries, e) }}); err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return errors.Join(err, fmt.Errorf("rollback: %w", rollbackErr))
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	if s.audit != nil {
		for _, entry := range entries {
			s.audit(entry)
		}
	}
	return nil
}

// GetMeta returns the value stored under key.
func (q Queries) GetMeta(ctx context.Context, key string) (string, error) {
	var value string
	err := q.q.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = ?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("get meta %s: %w", key, err)
	}
	return value, nil
}

// SetMeta stores value under key.
func (q Queries) SetMeta(ctx context.Context, key, value string) error {
	_, err := q.q.ExecContext(ctx,
		"INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value",
		key, value)
	if err != nil {
		return fmt.Errorf("set meta %s: %w", key, err)
	}
	return nil
}

// DeleteMeta removes key; a missing key is not an error.
func (q Queries) DeleteMeta(ctx context.Context, key string) error {
	_, err := q.q.ExecContext(ctx, "DELETE FROM meta WHERE key = ?", key)
	return Wrap("delete meta "+key, err)
}

// UnixTime converts t for storage; the zero time is 0.
func UnixTime(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// FromUnix converts a stored time; 0 is the zero time.
func FromUnix(seconds int64) time.Time {
	if seconds == 0 {
		return time.Time{}
	}
	return time.Unix(seconds, 0)
}

// Affected returns how many rows a statement changed; action names it in
// errors.
func Affected(action string, result sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, fmt.Errorf("%s: %w", action, err)
	}
	return result.RowsAffected()
}

// AffectedOne converts a result into ErrNotFound when no row was changed.
func AffectedOne(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return ErrNotFound
	}
	return err
}

// InsertID returns the id of an inserted row and maps unique violations to
// ErrConflict.
func InsertID(result sql.Result, err error) (int64, error) {
	if err != nil {
		if IsUniqueViolation(err) {
			return 0, ErrConflict
		}
		return 0, err
	}
	return result.LastInsertId()
}

// Wrap adds action to err; ErrNotFound and ErrConflict stay as they are.
func Wrap(action string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict) {
		return err
	}
	return fmt.Errorf("%s: %w", action, err)
}
