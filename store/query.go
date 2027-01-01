package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// Row is a result row, *sql.Row or *sql.Rows.
type Row interface{ Scan(...any) error }

// List reads all rows of a query with scan and closes them; rows and err are
// the result of QueryContext, what names the values in errors.
func List[T any](what string, scan func(Row) (T, error), rows *sql.Rows, err error) ([]T, error) {
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", what, err)
	}
	defer rows.Close()
	var values []T
	for rows.Next() {
		value, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", what, err)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list %s: %w", what, err)
	}
	return values, nil
}

// Get reads a single row with scan; without a row it returns ErrNotFound.
func Get[T any](what string, scan func(Row) (T, error), row *sql.Row) (T, error) {
	value, err := scan(row)
	if err == nil {
		return value, nil
	}
	var none T
	if errors.Is(err, sql.ErrNoRows) {
		return none, ErrNotFound
	}
	return none, fmt.Errorf("get %s: %w", what, err)
}

// Column scans a row of one column.
func Column[T any](row Row) (T, error) {
	var value T
	err := row.Scan(&value)
	return value, err
}
