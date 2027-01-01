package sharedstate

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/validate"
)

// Network is an approved network. An approval that ended stays with Active
// false.
type Network struct {
	Network   string   `json:"network"`
	Name      string   `json:"name,omitempty"`
	Groups    []string `json:"groups,omitempty"`
	Excluded  []string `json:"excluded,omitempty"`
	Active    bool     `json:"active"`
	ExpiresAt int64    `json:"expires_at,omitempty"`
	Origin
}

// ReadNetworks returns the networks with their groups by name.
func ReadNetworks(ctx context.Context, q store.Queries) ([]Network, error) {
	groups, err := q.ListGroups(ctx)
	if err != nil {
		return nil, err
	}
	names := make(map[int64]string, len(groups))
	for _, g := range groups {
		names[g.ID] = g.Name
	}
	networks, err := q.ListNetworks(ctx)
	var out []Network
	for _, n := range networks {
		entry := Network{Network: n.Prefix.String(), Name: n.Name, Active: n.Active, ExpiresAt: store.UnixTime(n.ExpiresAt),
			Origin: NewOrigin(n.CreatedBy, n.CreatedAt)}
		for _, id := range n.GroupIDs {
			entry.Groups = append(entry.Groups, names[id])
		}
		slices.Sort(entry.Groups)
		for _, address := range n.Excluded {
			entry.Excluded = append(entry.Excluded, address.String())
		}
		out = append(out, entry)
	}
	return out, err
}

// ClearNetworks is the SQL statement that removes the networks of the pair.
const ClearNetworks = "DELETE FROM networks"

// WriteNetworks stores the networks after ClearNetworks; groups are the ids
// of the groups by name.
func WriteNetworks(ctx context.Context, q store.Queries, networks []Network, groups map[string]int64) error {
	for _, n := range networks {
		prefix, err := netip.ParsePrefix(n.Network)
		if err != nil {
			return fmt.Errorf("shared state: network: %w", err)
		}
		entry := store.Network{Prefix: prefix, Name: n.Name, Active: n.Active, ExpiresAt: store.FromUnix(n.ExpiresAt),
			CreatedBy: n.CreatedBy, CreatedAt: n.Time()}
		for _, name := range n.Groups {
			if groups[name] == 0 {
				return fmt.Errorf("shared state: unknown group %q", name)
			}
			entry.GroupIDs = append(entry.GroupIDs, groups[name])
		}
		for _, text := range n.Excluded {
			address, err := netip.ParseAddr(text)
			if err != nil {
				return fmt.Errorf("shared state: excluded address: %w", err)
			}
			entry.Excluded = append(entry.Excluded, address)
		}
		if _, err := q.CreateNetwork(ctx, entry); err != nil {
			return err
		}
	}
	return nil
}

// SettleNetworks ends the approvals whose time is over.
func SettleNetworks(networks []Network, now time.Time) {
	for i := range networks {
		networks[i].Active = networks[i].Active && !Expired(networks[i].ExpiresAt, now)
	}
}

// Networks checks the networks; with oneGroup each belongs to exactly one
// group.
func (c *Checker) Networks(networks []Network, oneGroup bool) {
	for _, n := range networks {
		what := fmt.Sprintf("network %q", n.Network)
		prefix, err := validate.HostNetwork(n.Network)
		c.Report(what, Canonical(prefix.String(), n.Network, err))
		name, err := validate.OptionalName(n.Name)
		c.Report(what, Canonical(name, n.Name, err))
		c.Text(what, n.CreatedBy)
		if oneGroup && len(n.Groups) != 1 {
			c.Report(what, errors.New("needs exactly one group"))
		}
		for _, text := range n.Excluded {
			c.Address(what, text)
			if address, err := netip.ParseAddr(text); err != nil || !prefix.Contains(address) {
				c.Report(what, fmt.Errorf("excluded address %q is not part of it", text))
			}
		}
	}
}
