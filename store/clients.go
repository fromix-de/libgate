package store

import (
	"cmp"
	"context"
	"errors"
	"time"
)

// Client is a host known to the product, identified by its address.
type Client struct {
	ID           int64
	Address      string
	Alias        string
	PTR          string
	PTRExpiresAt time.Time
	CreatedAt    time.Time
	LastSeenAt   time.Time
}

// DisplayName returns the alias, the PTR name or the address, whichever is
// available first.
func (c Client) DisplayName() string { return cmp.Or(c.Alias, c.PTR, c.Address) }

// ClientSeen is returned by TouchClient for log ingestion.
type ClientSeen struct {
	ID           int64
	Alias        string
	PTR          string
	PTRExpiresAt time.Time
}

// DisplayName is Client.DisplayName for the host with this address.
func (c ClientSeen) DisplayName(address string) string { return cmp.Or(c.Alias, c.PTR, address) }

const clientColumns = "id, address, alias, ptr, ptr_expires_at, created_at, last_seen_at"

func scanClient(row Row) (Client, error) {
	var client Client
	var ptrExpires, created, lastSeen int64
	if err := row.Scan(&client.ID, &client.Address, &client.Alias, &client.PTR, &ptrExpires, &created, &lastSeen); err != nil {
		return Client{}, err
	}
	client.PTRExpiresAt = FromUnix(ptrExpires)
	client.CreatedAt = FromUnix(created)
	client.LastSeenAt = FromUnix(lastSeen)
	return client, nil
}

// ListClients returns all clients ordered by address.
func (q Queries) ListClients(ctx context.Context) ([]Client, error) {
	rows, err := q.q.QueryContext(ctx, "SELECT "+clientColumns+" FROM clients ORDER BY address")
	return List("clients", scanClient, rows, err)
}

// ClientByID returns one client.
func (q Queries) ClientByID(ctx context.Context, id int64) (Client, error) {
	return Get("client", scanClient, q.q.QueryRowContext(ctx, "SELECT "+clientColumns+" FROM clients WHERE id = ?", id))
}

// ClientByAddress returns the client with the given canonical address.
func (q Queries) ClientByAddress(ctx context.Context, address string) (Client, error) {
	return Get("client", scanClient, q.q.QueryRowContext(ctx, "SELECT "+clientColumns+" FROM clients WHERE address = ?", address))
}

// CreateClient inserts a client with a canonical address.
func (q Queries) CreateClient(ctx context.Context, address, alias string, now time.Time) (int64, error) {
	id, err := InsertID(q.q.ExecContext(ctx,
		"INSERT INTO clients (address, alias, created_at) VALUES (?, ?, ?)", address, alias, UnixTime(now)))
	return id, Wrap("create client", err)
}

// maxSeenClients limits the hosts that are created because they were seen:
// with IPv6 one device can use any number of addresses.
const maxSeenClients = 50_000

// TouchClient records that address was seen. When create is true an unknown
// address is inserted. ErrNotFound means that it is unknown and was not
// inserted, also because there are too many.
func (q Queries) TouchClient(ctx context.Context, address string, seen time.Time, create bool) (ClientSeen, error) {
	return q.touchClient(ctx, address, seen, create, maxSeenClients)
}

func (q Queries) touchClient(ctx context.Context, address string, seen time.Time, create bool, limit int) (ClientSeen, error) {
	const returning = " RETURNING id, alias, ptr, ptr_expires_at"
	client, err := Get("client", scanClientSeen, q.q.QueryRowContext(ctx,
		"UPDATE clients SET last_seen_at = MAX(last_seen_at, ?) WHERE address = ?"+returning, UnixTime(seen), address))
	if !create || !errors.Is(err, ErrNotFound) {
		return client, err
	}
	return Get("client", scanClientSeen, q.q.QueryRowContext(ctx,
		"INSERT INTO clients (address, created_at, last_seen_at) SELECT ?, ?, ? WHERE (SELECT COUNT(*) FROM clients) < ?"+returning,
		address, UnixTime(seen), UnixTime(seen), limit))
}

func scanClientSeen(row Row) (ClientSeen, error) {
	var seen ClientSeen
	var expires int64
	err := row.Scan(&seen.ID, &seen.Alias, &seen.PTR, &expires)
	seen.PTRExpiresAt = FromUnix(expires)
	return seen, err
}

// SetClientAlias changes the alias of a client.
func (q Queries) SetClientAlias(ctx context.Context, id int64, alias string) error {
	return Wrap("set alias", AffectedOne(q.q.ExecContext(ctx, "UPDATE clients SET alias = ? WHERE id = ?", alias, id)))
}

// SetClientPTR stores the result of a reverse lookup.
func (q Queries) SetClientPTR(ctx context.Context, id int64, ptr string, expires time.Time) error {
	return Wrap("set ptr", AffectedOne(q.q.ExecContext(ctx,
		"UPDATE clients SET ptr = ?, ptr_expires_at = ? WHERE id = ?", ptr, UnixTime(expires), id)))
}

// DeferClientPTR postpones the next reverse lookup without changing the
// stored name (used after resolver errors).
func (q Queries) DeferClientPTR(ctx context.Context, id int64, next time.Time) error {
	return Wrap("defer ptr", AffectedOne(q.q.ExecContext(ctx,
		"UPDATE clients SET ptr_expires_at = ? WHERE id = ?", UnixTime(next), id)))
}

// DeleteClient removes a client together with its rules and assignments.
func (q Queries) DeleteClient(ctx context.Context, id int64) error {
	return Wrap("delete client", AffectedOne(q.q.ExecContext(ctx, "DELETE FROM clients WHERE id = ?", id)))
}
