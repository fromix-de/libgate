package store

import (
	"context"
	"time"
)

// SecondFactor are the one-time codes of a user.
type SecondFactor struct {
	Secret  string // base32
	Created time.Time
	// Recovery are the hashes of the recovery codes that are left, sorted.
	Recovery []string
}

// SecondFactor returns the second factor of a user, ErrNotFound without one.
func (q Queries) SecondFactor(ctx context.Context, userID int64) (SecondFactor, error) {
	factor, err := Get("second factor", func(row Row) (SecondFactor, error) {
		var f SecondFactor
		var created int64
		err := row.Scan(&f.Secret, &created)
		f.Created = FromUnix(created)
		return f, err
	}, q.q.QueryRowContext(ctx, "SELECT secret, created_at FROM second_factors WHERE user_id = ?", userID))
	if err != nil {
		return SecondFactor{}, err
	}
	rows, err := q.q.QueryContext(ctx, "SELECT hash FROM recovery_codes WHERE user_id = ? ORDER BY hash", userID)
	factor.Recovery, err = List("recovery codes", func(row Row) (string, error) {
		var hash string
		err := row.Scan(&hash)
		return hash, err
	}, rows, err)
	return factor, err
}

// SetSecondFactor replaces the second factor of a user. For an unchanged
// secret the last accepted code stays used.
func (q Queries) SetSecondFactor(ctx context.Context, userID int64, factor SecondFactor) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO second_factors (user_id, secret, created_at) VALUES (?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET created_at = excluded.created_at,
			last_step = CASE WHEN secret = excluded.secret THEN last_step ELSE 0 END, secret = excluded.secret`,
		userID, factor.Secret, UnixTime(factor.Created))
	if err != nil {
		return Wrap("set second factor", err)
	}
	if _, err := q.q.ExecContext(ctx, "DELETE FROM recovery_codes WHERE user_id = ?", userID); err != nil {
		return Wrap("set second factor", err)
	}
	for _, hash := range factor.Recovery {
		if _, err := q.q.ExecContext(ctx, "INSERT INTO recovery_codes (user_id, hash) VALUES (?, ?)", userID, hash); err != nil {
			return Wrap("set second factor", err)
		}
	}
	return nil
}

// DeleteSecondFactor switches the second factor of a user off.
func (q Queries) DeleteSecondFactor(ctx context.Context, userID int64) error {
	return Wrap("delete second factor", AffectedOne(q.q.ExecContext(ctx, "DELETE FROM second_factors WHERE user_id = ?", userID)))
}

// UseCodeStep marks the code of a time step as used. It returns ErrNotFound
// for a code that was used before or is older than the last one.
func (q Queries) UseCodeStep(ctx context.Context, userID, step int64) error {
	return Wrap("use code", AffectedOne(q.q.ExecContext(ctx,
		"UPDATE second_factors SET last_step = ? WHERE user_id = ? AND last_step < ?", step, userID, step)))
}

// UseRecoveryCode removes a recovery code, ErrNotFound for an unknown one.
func (q Queries) UseRecoveryCode(ctx context.Context, userID int64, hash string) error {
	return Wrap("use recovery code", AffectedOne(q.q.ExecContext(ctx,
		"DELETE FROM recovery_codes WHERE user_id = ? AND hash = ?", userID, hash)))
}
