package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// SetupConfirmation records who confirmed a step of the commissioning.
type SetupConfirmation struct {
	By string
	At time.Time
}

// ConfirmSetupStep records that createdBy confirmed step.
func (q Queries) ConfirmSetupStep(ctx context.Context, step, createdBy string, now time.Time) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO setup_confirmations (step, confirmed_by, confirmed_at) VALUES (?, ?, ?)
		ON CONFLICT (step) DO UPDATE SET confirmed_by = excluded.confirmed_by, confirmed_at = excluded.confirmed_at`,
		step, createdBy, UnixTime(now))
	return Wrap("confirm setup step", err)
}

// RevokeSetupStep removes the confirmation of step.
func (q Queries) RevokeSetupStep(ctx context.Context, step string) error {
	_, err := q.q.ExecContext(ctx, "DELETE FROM setup_confirmations WHERE step = ?", step)
	return Wrap("revoke setup step", err)
}

// SetupStepConfirmation returns the confirmation of step; ok is false when
// the step is not confirmed.
func (q Queries) SetupStepConfirmation(ctx context.Context, step string) (SetupConfirmation, bool, error) {
	var c SetupConfirmation
	var at int64
	err := q.q.QueryRowContext(ctx, "SELECT confirmed_by, confirmed_at FROM setup_confirmations WHERE step = ?", step).Scan(&c.By, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return c, false, nil
	}
	if err != nil {
		return c, false, Wrap("read setup step", err)
	}
	c.At = FromUnix(at)
	return c, true, nil
}
