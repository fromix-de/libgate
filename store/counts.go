package store

import (
	"database/sql"
	"time"
)

// HourOf returns the Unix time of the start of the hour containing t. The
// statistics are kept by it.
func HourOf(t time.Time) int64 {
	seconds := t.Unix()
	return seconds - seconds%3600
}

// HourCeil returns the Unix time of the first hour start at or after t.
func HourCeil(t time.Time) int64 { return HourOf(t.Add(time.Hour - 1)) }

// HourCount is the number of allowed and denied events of one hour. The
// statistics page draws it as the timeline.
type HourCount struct {
	Hour    time.Time
	Allowed int64
	Denied  int64
}

// StatsCount is one row of a top list.
type StatsCount struct {
	Key      string
	Requests int64
	Denied   int64
}

// HourCounts reads the rows hour, allowed and denied, see List.
func HourCounts(what string, rows *sql.Rows, err error) ([]HourCount, error) {
	return List(what, func(row Row) (HourCount, error) {
		var count HourCount
		var hour int64
		err := row.Scan(&hour, &count.Allowed, &count.Denied)
		count.Hour = time.Unix(hour, 0)
		return count, err
	}, rows, err)
}

// StatsCounts reads the rows key, requests and denied, see List.
func StatsCounts(what string, rows *sql.Rows, err error) ([]StatsCount, error) {
	return List(what, func(row Row) (StatsCount, error) {
		var count StatsCount
		err := row.Scan(&count.Key, &count.Requests, &count.Denied)
		return count, err
	}, rows, err)
}
