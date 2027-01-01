package store

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// SystemUser is the user name of audit entries written by the service itself.
const SystemUser = "system"

// AuditEntry records a change made through the web interface.
type AuditEntry struct {
	ID         int64
	Time       time.Time
	Username   string
	RemoteAddr string
	Action     string
	Details    string
}

// AddAudit appends an audit entry. It reports what has happened already, so
// the end of ctx, such as a closed browser, does not suppress it.
func (q Queries) AddAudit(ctx context.Context, entry AuditEntry) error {
	_, err := q.q.ExecContext(context.WithoutCancel(ctx),
		"INSERT INTO audit_log (ts, username, remote_addr, action, details) VALUES (?, ?, ?, ?, ?)",
		UnixTime(entry.Time), entry.Username, entry.RemoteAddr, entry.Action, entry.Details)
	if err == nil && q.audit != nil {
		q.audit(entry)
	}
	return Wrap("add audit entry", err)
}

// LogAudit also writes every stored audit entry to logger. The service log
// goes through syslogd, so a configured log host receives a copy that cannot
// be changed on this system. It must be called before the store is used.
func (s *Store) LogAudit(logger *slog.Logger) {
	s.audit = func(e AuditEntry) {
		logger.Info("audit", "action", e.Action, "user", e.Username, "remote", e.RemoteAddr, "details", e.Details)
	}
}

// LastAuditOf returns the time of the newest audit entry whose action starts
// with one of prefixes, or the zero time if there is none.
func (q Queries) LastAuditOf(ctx context.Context, prefixes []string) (time.Time, error) {
	var newest int64
	for _, prefix := range prefixes {
		var timestamp sql.NullInt64
		err := q.q.QueryRowContext(ctx,
			"SELECT MAX(ts) FROM audit_log WHERE substr(action, 1, ?) = ?", len(prefix), prefix).Scan(&timestamp)
		if err != nil {
			return time.Time{}, fmt.Errorf("last audit entry: %w", err)
		}
		if timestamp.Valid && timestamp.Int64 > newest {
			newest = timestamp.Int64
		}
	}
	if newest == 0 {
		return time.Time{}, nil
	}
	return FromUnix(newest), nil
}

// DeleteAuditBefore removes the entries older than before whose action starts
// with prefix and returns their number. The newest entry whose action starts
// with one of keep stays.
func (q Queries) DeleteAuditBefore(ctx context.Context, before time.Time, prefix string, keep []string) (int64, error) {
	statement := "DELETE FROM audit_log WHERE ts < ? AND substr(action, 1, ?) = ?"
	args := []any{UnixTime(before), len(prefix), prefix}
	if len(keep) > 0 {
		conditions := make([]string, len(keep))
		for i, action := range keep {
			conditions[i] = "substr(action, 1, ?) = ?"
			args = append(args, len(action), action)
		}
		statement += " AND id NOT IN (SELECT id FROM audit_log WHERE " + strings.Join(conditions, " OR ") + " ORDER BY ts DESC, id DESC LIMIT 1)"
	}
	result, err := q.q.ExecContext(ctx, statement, args...)
	return Affected("delete old audit entries", result, err)
}

// AuditFilter selects audit entries. Zero values select all.
type AuditFilter struct {
	From     time.Time
	To       time.Time // exclusive
	Username string
	Action   string
	Actions  []string // one of these
}

func (f AuditFilter) where() (string, []any) {
	condition, args := " WHERE (? = '' OR username = ?)", []any{f.Username, f.Username}
	if f.Action != "" {
		condition, args = condition+" AND action = ?", append(args, f.Action)
	}
	if len(f.Actions) > 0 {
		condition += " AND action IN (?" + strings.Repeat(", ?", len(f.Actions)-1) + ")"
		for _, action := range f.Actions {
			args = append(args, action)
		}
	}
	if !f.From.IsZero() {
		condition, args = condition+" AND ts >= ?", append(args, UnixTime(f.From))
	}
	if !f.To.IsZero() {
		condition, args = condition+" AND ts < ?", append(args, UnixTime(f.To))
	}
	return condition, args
}

// AuditSummary describes the entries a filter selects.
type AuditSummary struct {
	Count  int
	Oldest time.Time
}

// SummarizeAudit returns the number and the oldest time of the entries.
func (q Queries) SummarizeAudit(ctx context.Context, filter AuditFilter) (AuditSummary, error) {
	where, args := filter.where()
	var summary AuditSummary
	var oldest sql.NullInt64
	if err := q.q.QueryRowContext(ctx, "SELECT COUNT(*), MIN(ts) FROM audit_log"+where, args...).Scan(&summary.Count, &oldest); err != nil {
		return summary, fmt.Errorf("summarize audit: %w", err)
	}
	if oldest.Valid {
		summary.Oldest = FromUnix(oldest.Int64)
	}
	return summary, nil
}

// ListAuditUsers returns the user names in the audit log, also those of
// deleted users.
func (q Queries) ListAuditUsers(ctx context.Context) ([]string, error) {
	rows, err := q.q.QueryContext(ctx, "SELECT DISTINCT username FROM audit_log ORDER BY username")
	return List("audit users", Column[string], rows, err)
}

// ListAudit returns limit entries, newest first, after skipping offset.
func (q Queries) ListAudit(ctx context.Context, filter AuditFilter, offset, limit int) ([]AuditEntry, error) {
	where, args := filter.where()
	rows, err := q.q.QueryContext(ctx,
		"SELECT id, ts, username, remote_addr, action, details FROM audit_log"+where+" ORDER BY id DESC LIMIT ? OFFSET ?",
		append(args, limit, offset)...)
	return List("audit", func(r Row) (AuditEntry, error) {
		var entry AuditEntry
		var timestamp int64
		err := r.Scan(&entry.ID, &timestamp, &entry.Username, &entry.RemoteAddr, &entry.Action, &entry.Details)
		entry.Time = FromUnix(timestamp)
		return entry, err
	}, rows, err)
}
