package store

import (
	"context"
	"fmt"
	"time"
)

// EventBackup is the system event of a failed nightly backup. Products add
// their own kinds; they are also the keys of the notification events
// (notify.event.<kind>).
const EventBackup = "backup"

// EventUpdate is the system event of available updates, recorded by the
// regular search of gateOS.
const EventUpdate = "update"

// EventLogHost is the system event of a log host that the system logs of
// gateOS do not reach.
const EventLogHost = "log_host"

// EventSystem is the system event of a state gateOS found, for example a full
// file system or a stopped service. Its detail is a gatectl.Text in JSON, as
// is that of EventLogHost.
const EventSystem = "system"

// EventPair is the system event of a problem of the pair or of a changed
// role; the detail is a code of package pairstate, "active" or "passive".
const EventPair = "pair"

// SystemEvent is a system event summed up over a period.
type SystemEvent struct {
	Kind    string
	Detail  string
	FirstAt time.Time
	LastAt  time.Time
	Count   int
}

// RecordSystemEvent stores an occurrence of an event. Occurrences with the
// same kind and detail within one hour share a row.
func (q Queries) RecordSystemEvent(ctx context.Context, kind, detail string, at time.Time) error {
	hour := at.Truncate(time.Hour)
	_, err := q.q.ExecContext(ctx, `INSERT INTO system_events (kind, detail, hour, first_at, last_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (kind, detail, hour) DO UPDATE SET last_at = excluded.last_at, count = count + 1`,
		kind, detail, UnixTime(hour), UnixTime(at), UnixTime(at))
	if err != nil {
		return fmt.Errorf("record system event %s: %w", kind, err)
	}
	return nil
}

// SystemEvents returns the events that occurred in [since, until), summed
// up per kind and detail and ordered by their first occurrence.
func (q Queries) SystemEvents(ctx context.Context, since, until time.Time) ([]SystemEvent, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT kind, detail, MIN(first_at), MAX(last_at), SUM(count)
		FROM system_events WHERE last_at >= ? AND first_at < ?
		GROUP BY kind, detail ORDER BY MIN(first_at), kind, detail`, UnixTime(since), UnixTime(until))
	return List("system events", func(r Row) (SystemEvent, error) {
		var event SystemEvent
		var first, last int64
		err := r.Scan(&event.Kind, &event.Detail, &first, &last, &event.Count)
		event.FirstAt, event.LastAt = FromUnix(first), FromUnix(last)
		return event, err
	}, rows, err)
}

// DeleteSystemEventsBefore removes events whose last occurrence is older
// than before.
func (q Queries) DeleteSystemEventsBefore(ctx context.Context, before time.Time) (int64, error) {
	result, err := q.q.ExecContext(ctx, "DELETE FROM system_events WHERE last_at < ?", UnixTime(before))
	return Affected("delete system events", result, err)
}
