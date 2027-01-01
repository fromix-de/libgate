package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Group is a named set of clients.
type Group struct {
	ID          int64
	Name        string
	Description string
	MemberCount int
	CreatedAt   time.Time
}

const groupSelect = `SELECT g.id, g.name, g.description, g.created_at,
	(SELECT COUNT(*) FROM client_groups cg WHERE cg.group_id = g.id)
	FROM groups g`

func scanGroup(row Row) (Group, error) {
	var group Group
	var created int64
	if err := row.Scan(&group.ID, &group.Name, &group.Description, &created, &group.MemberCount); err != nil {
		return Group{}, err
	}
	group.CreatedAt = FromUnix(created)
	return group, nil
}

func collectGroups(rows *sql.Rows, err error) ([]Group, error) {
	return List("groups", scanGroup, rows, err)
}

// ListGroups returns all groups ordered by name.
func (q Queries) ListGroups(ctx context.Context) ([]Group, error) {
	return collectGroups(q.q.QueryContext(ctx, groupSelect+" ORDER BY g.name"))
}

// GroupByID returns one group.
func (q Queries) GroupByID(ctx context.Context, id int64) (Group, error) {
	return Get("group", scanGroup, q.q.QueryRowContext(ctx, groupSelect+" WHERE g.id = ?", id))
}

// CreateGroup inserts a group.
func (q Queries) CreateGroup(ctx context.Context, name, description string, now time.Time) (int64, error) {
	id, err := InsertID(q.q.ExecContext(ctx,
		"INSERT INTO groups (name, description, created_at) VALUES (?, ?, ?)", name, description, UnixTime(now)))
	return id, Wrap("create group", err)
}

// UpdateGroup changes name and description of a group.
func (q Queries) UpdateGroup(ctx context.Context, id int64, name, description string) error {
	result, err := q.q.ExecContext(ctx, "UPDATE groups SET name = ?, description = ? WHERE id = ?", name, description, id)
	if err != nil && IsUniqueViolation(err) {
		return ErrConflict
	}
	return Wrap("update group", AffectedOne(result, err))
}

// DeleteGroup removes a group, its memberships, rules and assignments.
func (q Queries) DeleteGroup(ctx context.Context, id int64) error {
	return Wrap("delete group", AffectedOne(q.q.ExecContext(ctx, "DELETE FROM groups WHERE id = ?", id)))
}

// AddMember adds a client to a group. Adding an existing member is a no-op.
func (q Queries) AddMember(ctx context.Context, groupID, clientID int64) error {
	_, err := q.q.ExecContext(ctx,
		"INSERT INTO client_groups (client_id, group_id) VALUES (?, ?) ON CONFLICT DO NOTHING", clientID, groupID)
	return Wrap("add member", err)
}

// RemoveMember removes a client from a group.
func (q Queries) RemoveMember(ctx context.Context, groupID, clientID int64) error {
	return Wrap("remove member", AffectedOne(q.q.ExecContext(ctx,
		"DELETE FROM client_groups WHERE client_id = ? AND group_id = ?", clientID, groupID)))
}

// SetClientGroups replaces the group memberships of a client.
func (q Queries) SetClientGroups(ctx context.Context, clientID int64, groupIDs []int64) error {
	if _, err := q.q.ExecContext(ctx, "DELETE FROM client_groups WHERE client_id = ?", clientID); err != nil {
		return fmt.Errorf("clear memberships: %w", err)
	}
	for _, groupID := range groupIDs {
		if err := q.AddMember(ctx, groupID, clientID); err != nil {
			return err
		}
	}
	return nil
}

// Memberships returns the group ids of every client that is in a group.
func (q Queries) Memberships(ctx context.Context) (map[int64][]int64, error) {
	rows, err := q.q.QueryContext(ctx, "SELECT client_id, group_id FROM client_groups ORDER BY client_id, group_id")
	if err != nil {
		return nil, fmt.Errorf("list memberships: %w", err)
	}
	defer rows.Close()
	members := map[int64][]int64{}
	for rows.Next() {
		var clientID, groupID int64
		if err := rows.Scan(&clientID, &groupID); err != nil {
			return nil, fmt.Errorf("scan membership: %w", err)
		}
		members[clientID] = append(members[clientID], groupID)
	}
	return members, rows.Err()
}
