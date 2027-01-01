package store

import (
	"context"
	"fmt"
	"time"

	"github.com/fromix-de/libgate/validate"
)

// MaxPasswordBytes is the length of the longest password; bcrypt ignores
// everything beyond 72 bytes.
const MaxPasswordBytes = validate.MaxPasswordBytes

// User is a web interface account.
type User struct {
	ID           int64
	Username     string
	PasswordHash string
	Roles        Roles
	Language     string
	CreatedAt    time.Time
	// Directory marks a user whose password a directory service checks.
	Directory bool
	// SecondFactorSince is when the second factor was switched on, the zero
	// time without one.
	SecondFactorSince time.Time
}

// MayHaveSystemAccount: only administrators with a password of their own can
// have an account of the operating system.
func (u User) MayHaveSystemAccount() bool { return u.IsAdmin() && !u.Directory }

// SecondFactor reports whether the user needs a one-time code.
func (u User) SecondFactor() bool { return !u.SecondFactorSince.IsZero() }

const userColumns = "id, username, password_hash, roles, language, created_at, directory, " +
	"COALESCE((SELECT f.created_at FROM second_factors f WHERE f.user_id = users.id), 0)"

func scanUser(row Row) (User, error) {
	var user User
	var created, factor int64
	if err := row.Scan(&user.ID, &user.Username, &user.PasswordHash, &user.Roles, &user.Language, &created, &user.Directory, &factor); err != nil {
		return User{}, err
	}
	user.CreatedAt, user.SecondFactorSince = FromUnix(created), FromUnix(factor)
	return user, nil
}

// UserByName returns the user with the given login name.
func (q Queries) UserByName(ctx context.Context, username string) (User, error) {
	return Get("user", scanUser, q.q.QueryRowContext(ctx, "SELECT "+userColumns+" FROM users WHERE username = ?", username))
}

// UserByID returns the user with the given id.
func (q Queries) UserByID(ctx context.Context, id int64) (User, error) {
	return Get("user", scanUser, q.q.QueryRowContext(ctx, "SELECT "+userColumns+" FROM users WHERE id = ?", id))
}

// ListUsers returns all users ordered by name.
func (q Queries) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := q.q.QueryContext(ctx, "SELECT "+userColumns+" FROM users ORDER BY username")
	return List("users", scanUser, rows, err)
}

// CountAdmins returns the number of administrators with a password of their
// own: those of a directory service cannot sign in while it is unavailable.
func (q Queries) CountAdmins(ctx context.Context) (int, error) {
	var count int
	if err := q.q.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE roles = ? AND directory = 0", RoleAdmin).Scan(&count); err != nil {
		return 0, fmt.Errorf("count admins: %w", err)
	}
	return count, nil
}

// CreateUser inserts a new user and returns its id.
func (q Queries) CreateUser(ctx context.Context, username, passwordHash string, roles Roles, now time.Time) (int64, error) {
	id, err := InsertID(q.q.ExecContext(ctx,
		"INSERT INTO users (username, password_hash, roles, created_at) VALUES (?, ?, ?, ?)",
		username, passwordHash, roles, UnixTime(now)))
	if err != nil {
		return 0, fmt.Errorf("create user: %w", err)
	}
	return id, nil
}

// CreateDirectoryUser inserts a user of the directory service.
func (q Queries) CreateDirectoryUser(ctx context.Context, username string, roles Roles, now time.Time) (int64, error) {
	id, err := q.CreateUser(ctx, username, "", roles, now)
	if err != nil {
		return 0, err
	}
	return id, Wrap("create user", AffectedOne(q.q.ExecContext(ctx, "UPDATE users SET directory = 1 WHERE id = ?", id)))
}

// SetUserPassword replaces the password hash of a user.
func (q Queries) SetUserPassword(ctx context.Context, id int64, passwordHash string) error {
	return Wrap("set password", AffectedOne(q.q.ExecContext(ctx,
		"UPDATE users SET password_hash = ? WHERE id = ?", passwordHash, id)))
}

// SetUserRoles changes the roles of a user.
func (q Queries) SetUserRoles(ctx context.Context, id int64, roles Roles) error {
	return Wrap("set roles", AffectedOne(q.q.ExecContext(ctx,
		"UPDATE users SET roles = ? WHERE id = ?", roles, id)))
}

// SetUserLanguage changes the preferred language of a user.
func (q Queries) SetUserLanguage(ctx context.Context, id int64, language string) error {
	return Wrap("set language", AffectedOne(q.q.ExecContext(ctx,
		"UPDATE users SET language = ? WHERE id = ?", language, id)))
}

// DeleteUser removes a user.
func (q Queries) DeleteUser(ctx context.Context, id int64) error {
	return Wrap("delete user", AffectedOne(q.q.ExecContext(ctx, "DELETE FROM users WHERE id = ?", id)))
}
