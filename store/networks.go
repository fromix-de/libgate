package store

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fromix-de/libgate/netset"
)

// Network is an approved network: its hosts belong to its groups without
// being listed one by one.
type Network struct {
	ID     int64
	Prefix netip.Prefix
	Name   string
	Active bool // false after a temporary approval ended
	// ExpiresAt is the end of a temporary approval, zero for a permanent one.
	ExpiresAt time.Time
	CreatedBy string
	CreatedAt time.Time
	GroupIDs  []int64
	// Excluded are addresses of the network the approval does not cover.
	Excluded []netip.Addr
}

// DisplayName returns the name or, without one, the network.
func (n Network) DisplayName() string {
	if n.Name != "" {
		return n.Name
	}
	return n.Prefix.String()
}

// Permanent reports whether the approval has no end.
func (n Network) Permanent() bool { return n.ExpiresAt.IsZero() }

// ActiveAt reports whether the approval is in force at now.
func (n Network) ActiveAt(now time.Time) bool {
	return n.Active && (n.Permanent() || n.ExpiresAt.After(now))
}

// Covers reports whether address is in the network and not excluded.
func (n Network) Covers(address netip.Addr) bool {
	return n.Prefix.Contains(address) && !slices.Contains(n.Excluded, address)
}

// Covered returns the addresses the approval covers.
func (n Network) Covered() []netip.Prefix {
	excluded := make([]netip.Prefix, len(n.Excluded))
	for i, address := range n.Excluded {
		excluded[i] = netset.Host(address)
	}
	return netset.Subtract([]netip.Prefix{n.Prefix}, excluded)
}

func scanNetwork(row Row) (Network, error) {
	var network Network
	var prefix, groups, excluded string
	var expires, created int64
	err := row.Scan(&network.ID, &prefix, &network.Name, &network.Active, &expires, &network.CreatedBy, &created, &groups, &excluded)
	if err != nil {
		return network, err
	}
	network.ExpiresAt, network.CreatedAt = FromUnix(expires), FromUnix(created)
	if network.Prefix, err = netip.ParsePrefix(prefix); err != nil {
		return network, err
	}
	for text := range strings.FieldsSeq(groups) {
		group, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return network, err
		}
		network.GroupIDs = append(network.GroupIDs, group)
	}
	for text := range strings.FieldsSeq(excluded) {
		address, err := netip.ParseAddr(text)
		if err != nil {
			return network, err
		}
		network.Excluded = append(network.Excluded, address)
	}
	slices.Sort(network.GroupIDs)
	slices.SortFunc(network.Excluded, netip.Addr.Compare)
	return network, nil
}

// ListNetworks returns all networks ordered by address, a covering network
// before those inside it. A single statement reads them with their groups and
// exclusions, so that they fit together outside a transaction as well.
func (q Queries) ListNetworks(ctx context.Context) ([]Network, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT id, prefix, name, active, expires_at, created_by, created_at,
		COALESCE((SELECT group_concat(group_id, ' ') FROM network_groups WHERE network_id = n.id), ''),
		COALESCE((SELECT group_concat(address, ' ') FROM network_excluded WHERE network_id = n.id), '')
		FROM networks n`)
	networks, err := List("networks", scanNetwork, rows, err)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(networks, func(a, b Network) int {
		if c := a.Prefix.Addr().Compare(b.Prefix.Addr()); c != 0 {
			return c
		}
		return a.Prefix.Bits() - b.Prefix.Bits()
	})
	return networks, nil
}

// ActiveNetworks returns the networks whose approval is in force at now.
func (q Queries) ActiveNetworks(ctx context.Context, now time.Time) ([]Network, error) {
	networks, err := q.ListNetworks(ctx)
	return slices.DeleteFunc(networks, func(n Network) bool { return !n.ActiveAt(now) }), err
}

// NetworkByID returns one network.
func (q Queries) NetworkByID(ctx context.Context, id int64) (Network, error) {
	networks, err := q.ListNetworks(ctx)
	if err != nil {
		return Network{}, err
	}
	for _, network := range networks {
		if network.ID == id {
			return network, nil
		}
	}
	return Network{}, ErrNotFound
}

// NarrowestNetwork returns the smallest network that covers address.
func NarrowestNetwork(networks []Network, address netip.Addr) (Network, bool) {
	var found Network
	for _, network := range networks {
		if network.Covers(address) && (found.ID == 0 || network.Prefix.Bits() > found.Prefix.Bits()) {
			found = network
		}
	}
	return found, found.ID != 0
}

// CreateNetwork stores a network with its groups and excluded addresses and
// returns its id.
func (q Queries) CreateNetwork(ctx context.Context, network Network) (int64, error) {
	result, err := q.q.ExecContext(ctx,
		"INSERT INTO networks (prefix, name, active, expires_at, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING",
		network.Prefix.String(), network.Name, network.Active, UnixTime(network.ExpiresAt), network.CreatedBy, UnixTime(network.CreatedAt))
	if err != nil {
		return 0, fmt.Errorf("create network: %w", err)
	}
	if count, err := result.RowsAffected(); err != nil || count == 0 {
		if err == nil {
			err = ErrConflict
		}
		return 0, Wrap("create network", err)
	}
	if network.ID, err = result.LastInsertId(); err != nil {
		return 0, fmt.Errorf("create network: %w", err)
	}
	return network.ID, q.setNetworkMembers(ctx, network)
}

// UpdateNetwork replaces the name, the groups and the excluded addresses.
func (q Queries) UpdateNetwork(ctx context.Context, network Network) error {
	if err := AffectedOne(q.q.ExecContext(ctx, "UPDATE networks SET name = ? WHERE id = ?", network.Name, network.ID)); err != nil {
		return Wrap("update network", err)
	}
	return q.setNetworkMembers(ctx, network)
}

func (q Queries) setNetworkMembers(ctx context.Context, network Network) error {
	for _, statement := range []string{"DELETE FROM network_groups WHERE network_id = ?", "DELETE FROM network_excluded WHERE network_id = ?"} {
		if _, err := q.q.ExecContext(ctx, statement, network.ID); err != nil {
			return fmt.Errorf("clear network: %w", err)
		}
	}
	for _, group := range network.GroupIDs {
		if _, err := q.q.ExecContext(ctx, "INSERT INTO network_groups (network_id, group_id) VALUES (?, ?)", network.ID, group); err != nil {
			return fmt.Errorf("add network to group: %w", err)
		}
	}
	for _, address := range network.Excluded {
		if _, err := q.q.ExecContext(ctx, "INSERT INTO network_excluded (network_id, address) VALUES (?, ?)", network.ID, address.String()); err != nil {
			return fmt.Errorf("exclude address: %w", err)
		}
	}
	return nil
}

// SetNetworkExpiry gives a network a new lifetime, also after its approval
// ended; the zero time is permanent.
func (q Queries) SetNetworkExpiry(ctx context.Context, id int64, expires time.Time) error {
	return Wrap("set network expiry", AffectedOne(q.q.ExecContext(ctx,
		"UPDATE networks SET expires_at = ?, active = 1 WHERE id = ?", UnixTime(expires), id)))
}

// DeleteNetwork withdraws the approval of a network.
func (q Queries) DeleteNetwork(ctx context.Context, id int64) error {
	return Wrap("delete network", AffectedOne(q.q.ExecContext(ctx, "DELETE FROM networks WHERE id = ?", id)))
}

const expiredNetworks = " WHERE active = 1 AND expires_at > 0 AND expires_at <= ?"

// CountExpiredNetworks returns the number of active approvals that ended.
func (q Queries) CountExpiredNetworks(ctx context.Context, now time.Time) (int64, error) {
	return Get("expired networks", Column[int64], q.q.QueryRowContext(ctx, "SELECT COUNT(*) FROM networks"+expiredNetworks, UnixTime(now)))
}

// EndExpiredNetworks ends the approvals whose time is over.
func (q Queries) EndExpiredNetworks(ctx context.Context, now time.Time) (int64, error) {
	result, err := q.q.ExecContext(ctx, "UPDATE networks SET active = 0"+expiredNetworks, UnixTime(now))
	return Affected("end expired networks", result, err)
}
