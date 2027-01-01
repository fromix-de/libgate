package store

import (
	"context"
	"fmt"
	"time"
)

// SSHKey is a public key of a user for the system account.
type SSHKey struct {
	ID        int64
	UserID    int64
	PublicKey string
	CreatedAt time.Time
}

// SystemAccess reports whether the user has a personal system account.
func (q Queries) SystemAccess(ctx context.Context, userID int64) (bool, error) {
	var n int
	if err := q.q.QueryRowContext(ctx, "SELECT COUNT(*) FROM system_access WHERE user_id = ?", userID).Scan(&n); err != nil {
		return false, fmt.Errorf("system access: %w", err)
	}
	return n == 1, nil
}

// CountSystemAccess counts the users with a system account.
func (q Queries) CountSystemAccess(ctx context.Context) (int, error) {
	var n int
	if err := q.q.QueryRowContext(ctx, "SELECT COUNT(*) FROM system_access").Scan(&n); err != nil {
		return 0, fmt.Errorf("count system access: %w", err)
	}
	return n, nil
}

// SetSystemAccess grants or withdraws the system account of a user.
func (q Queries) SetSystemAccess(ctx context.Context, userID int64, granted bool, now time.Time) error {
	if granted {
		_, err := q.q.ExecContext(ctx, "INSERT OR IGNORE INTO system_access (user_id, granted_at) VALUES (?, ?)", userID, UnixTime(now))
		return Wrap("grant system access", err)
	}
	_, err := q.q.ExecContext(ctx, "DELETE FROM system_access WHERE user_id = ?", userID)
	return Wrap("withdraw system access", err)
}

// SSHKeys lists the public keys of a user in the order they were added.
func (q Queries) SSHKeys(ctx context.Context, userID int64) ([]SSHKey, error) {
	rows, err := q.q.QueryContext(ctx, "SELECT id, user_id, public_key, created_at FROM ssh_keys WHERE user_id = ? ORDER BY id", userID)
	return List("ssh keys", func(r Row) (SSHKey, error) {
		var k SSHKey
		var created int64
		err := r.Scan(&k.ID, &k.UserID, &k.PublicKey, &created)
		k.CreatedAt = FromUnix(created)
		return k, err
	}, rows, err)
}

// AddSSHKey stores a public key; the same key twice is ErrConflict.
func (q Queries) AddSSHKey(ctx context.Context, userID int64, publicKey string, now time.Time) error {
	_, err := InsertID(q.q.ExecContext(ctx, "INSERT INTO ssh_keys (user_id, public_key, created_at) VALUES (?, ?, ?)",
		userID, publicKey, UnixTime(now)))
	return Wrap("add ssh key", err)
}

// DeleteSSHKey removes a public key of a user.
func (q Queries) DeleteSSHKey(ctx context.Context, userID, keyID int64) error {
	return Wrap("delete ssh key", AffectedOne(q.q.ExecContext(ctx, "DELETE FROM ssh_keys WHERE id = ? AND user_id = ?", keyID, userID)))
}
