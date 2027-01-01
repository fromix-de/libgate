package webui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fromix-de/libgate/netset"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/validate"
)

// An approved network belongs to groups like a host does, but its hosts are
// not listed one by one. The core keeps the networks and their pages; the
// product turns them into its configuration.

const (
	networksPath = "/networks"
	// maxExcluded limits the excluded addresses of a network.
	maxExcluded = 256
	// seenAddresses is how many active addresses the page of a network lists.
	seenAddresses = 50
	seenWindow    = 24 * time.Hour
)

var (
	errExcluded = errors.New("invalid excluded address")
	errNoGroup  = errors.New("no group selected")
)

// Networks connects the pages of the approved networks with the product. The
// text networks.intro of the product explains what an approval means.
type Networks struct {
	// Change carries out a change of the approvals and activates it.
	Change func(ctx context.Context, change func(store.Queries) error) error
	// OneGroup is set when a network belongs to exactly one group.
	OneGroup bool
	// Seen counts the requests or messages of every address since a time.
	Seen func(ctx context.Context, since time.Time) (map[string]int64, error)
	// LogPath shows the log of the address appended to it.
	LogPath string
	// Allowed returns the clients the packet filter allows and the page to
	// change them; ok is false when this is not known.
	Allowed func(r *http.Request) (clients []string, page string, ok bool)
}

func (s *Server) networkRoutes(mux *http.ServeMux) {
	if s.extension.Networks == nil {
		return
	}
	mux.HandleFunc("GET "+networksPath, s.handleNetworks)
	mux.Handle("POST "+networksPath, Require(store.RightApprove, s.handleCreateNetwork))
	mux.HandleFunc("GET "+networksPath+"/{id}", WithID(s.handleNetwork))
	mux.Handle("POST "+networksPath+"/{id}", Require(store.RightApprove, WithID(s.handleUpdateNetwork)))
	mux.Handle("POST "+networksPath+"/{id}/expiry", Require(store.RightApprove, WithID(s.handleNetworkExpiry)))
	mux.Handle("POST "+networksPath+"/{id}/delete", Require(store.RightApprove, WithID(s.handleDeleteNetwork)))
}

// networkBadge counts the approvals of networks that end within a day.
func (s *Server) networkBadge(ctx context.Context) NavBadge {
	if s.extension.Networks == nil {
		return NavBadge{}
	}
	now := s.Now()
	networks, err := s.Store.Q().ActiveNetworks(ctx, now)
	if err != nil {
		s.Logger.Warn("reading the approved networks failed", "error", err)
	}
	badge := NavBadge{Level: "soon"}
	for _, network := range networks {
		if !network.Permanent() && network.ExpiresAt.Before(now.Add(seenWindow)) {
			badge.Count++
		}
	}
	return badge
}

// NetworkPath is the page of an approved network.
func NetworkPath(id int64) string { return fmt.Sprintf("%s/%d", networksPath, id) }

// networkView is a network with what the pages show about it.
type networkView struct {
	store.Network
	Groups   []store.Group
	Ended    bool
	Seen     int // active addresses it covers
	Overlaps string
	Blocked  bool // the packet filter does not allow all of it
}

// Size is the number of addresses of the network, a power of two for one too
// large to read.
func (v networkView) Size() string {
	bits := v.Prefix.Addr().BitLen() - v.Prefix.Bits()
	if bits > 16 {
		return fmt.Sprintf("2^%d", bits)
	}
	return strconv.Itoa(1 << bits)
}

type networksPage struct {
	Rows     []networkView
	Groups   []store.Group
	OneGroup bool
	// Preselected is the only group, if there is just one.
	Preselected []int64
	TTLs        []TTLChoice
}

// networkState is what is needed to describe the networks.
type networkState struct {
	networks []store.Network
	groups   []store.Group
	seen     map[netip.Addr]int64
	allowed  []netip.Prefix // nil: not known
	clients  []string
	access   string
}

func (s *Server) loadNetworks(r *http.Request) (networkState, error) {
	ctx, q := r.Context(), s.Store.Q()
	var state networkState
	var err error
	if state.networks, err = q.ListNetworks(ctx); err != nil {
		return state, err
	}
	if state.groups, err = q.ListGroups(ctx); err != nil {
		return state, err
	}
	seen, err := s.extension.Networks.Seen(ctx, s.Now().Add(-seenWindow))
	if err != nil {
		return state, err
	}
	state.seen = make(map[netip.Addr]int64, len(seen))
	for text, count := range seen {
		if address, err := netip.ParseAddr(text); err == nil {
			state.seen[address] = count
		}
	}
	if s.extension.Networks.Allowed != nil && len(state.networks) > 0 {
		if clients, page, ok := s.extension.Networks.Allowed(r); ok {
			state.clients, state.access, state.allowed = clients, page, parseClients(clients)
		}
	}
	return state, nil
}

// parseClients reads the access list of the packet filter; nil when an entry
// is not understood.
func parseClients(clients []string) []netip.Prefix {
	set := []netip.Prefix{}
	for _, client := range clients {
		if address, err := netip.ParseAddr(client); err == nil {
			set = append(set, netset.Host(address))
			continue
		}
		network, err := netip.ParsePrefix(client)
		if err != nil {
			return nil
		}
		set = append(set, network)
	}
	return set
}

func (state networkState) view(network store.Network, now time.Time) networkView {
	view := networkView{Network: network, Ended: !network.ActiveAt(now)}
	for _, group := range state.groups {
		if slices.Contains(network.GroupIDs, group.ID) {
			view.Groups = append(view.Groups, group)
		}
	}
	for address := range state.seen {
		if network.Covers(address) {
			view.Seen++
		}
	}
	var overlaps []string
	for _, other := range state.networks {
		if other.ID != network.ID && other.Prefix.Overlaps(network.Prefix) {
			overlaps = append(overlaps, other.Prefix.String())
		}
	}
	view.Overlaps = strings.Join(overlaps, ", ")
	view.Blocked = state.allowed != nil && len(netset.Subtract(network.Covered(), state.allowed)) > 0
	return view
}

func (s *Server) handleNetworks(w http.ResponseWriter, r *http.Request) {
	state, err := s.loadNetworks(r)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	data := networksPage{Groups: state.groups, OneGroup: s.extension.Networks.OneGroup, TTLs: s.TTLChoices()}
	if len(state.groups) == 1 {
		data.Preselected = []int64{state.groups[0].ID}
	}
	for _, network := range state.networks {
		data.Rows = append(data.Rows, state.view(network, s.Now()))
	}
	s.Renderer.Render(w, r, http.StatusOK, "networks", "networks.title", data)
}

// seenRow is an active address of a network.
type seenRow struct {
	Address  netip.Addr
	Count    int64
	Link     string
	Excluded bool
	// Narrower is a smaller approved network the address belongs to.
	Narrower store.Network
}

type networkPage struct {
	Network  networkView
	Groups   []store.Group
	OneGroup bool
	TTLs     []TTLChoice
	Rows     []seenRow
	More     int
	Allowed  string // clients the packet filter allows
	Access   string // page to change them
}

func (s *Server) handleNetwork(w http.ResponseWriter, r *http.Request, id int64) {
	state, err := s.loadNetworks(r)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	at := slices.IndexFunc(state.networks, func(n store.Network) bool { return n.ID == id })
	if at < 0 {
		s.ServerError(w, r, store.ErrNotFound)
		return
	}
	network := state.networks[at]
	now := s.Now()
	data := networkPage{Network: state.view(network, now), Groups: state.groups, OneGroup: s.extension.Networks.OneGroup,
		TTLs: s.TTLChoices(), Allowed: strings.Join(state.clients, ", "), Access: state.access}
	active := slices.DeleteFunc(slices.Clone(state.networks), func(n store.Network) bool { return !n.ActiveAt(now) })
	for address, count := range state.seen {
		if !network.Prefix.Contains(address) {
			continue
		}
		row := seenRow{Address: address, Count: count, Excluded: !network.Covers(address), Link: s.extension.Networks.LogPath + address.String()}
		if narrowest, found := store.NarrowestNetwork(active, address); found && narrowest.Prefix.Bits() > network.Prefix.Bits() {
			row.Narrower = narrowest
		}
		data.Rows = append(data.Rows, row)
	}
	slices.SortFunc(data.Rows, func(a, b seenRow) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), a.Address.Compare(b.Address))
	})
	if len(data.Rows) > seenAddresses {
		data.More, data.Rows = len(data.Rows)-seenAddresses, data.Rows[:seenAddresses]
	}
	s.Renderer.Render(w, r, http.StatusOK, "network", "networks.network", data)
}

// networkForm reads the name, the groups and the excluded addresses of a
// network.
func (s *Server) networkForm(r *http.Request, network *store.Network) error {
	var err error
	if network.Name, err = validate.OptionalName(r.PostFormValue("name")); err != nil {
		return err
	}
	if network.GroupIDs, err = FormIDs(r, "group"); err != nil {
		return err
	}
	slices.Sort(network.GroupIDs)
	network.GroupIDs = slices.Compact(network.GroupIDs)
	if len(network.GroupIDs) == 0 {
		return errNoGroup
	}
	if s.extension.Networks.OneGroup && len(network.GroupIDs) > 1 {
		return ErrInvalidInput
	}
	network.Excluded, err = parseExcluded(r.PostFormValue("excluded"), network.Prefix)
	return err
}

func parseExcluded(text string, network netip.Prefix) ([]netip.Addr, error) {
	fields := strings.FieldsFunc(text, func(c rune) bool { return strings.ContainsRune(" \t\r\n,;", c) })
	if len(fields) > maxExcluded {
		return nil, errExcluded
	}
	var excluded []netip.Addr
	for _, field := range fields {
		address, err := netip.ParseAddr(field)
		if err != nil || !network.Contains(address) {
			return nil, errExcluded
		}
		excluded = append(excluded, address)
	}
	slices.SortFunc(excluded, netip.Addr.Compare)
	return slices.Compact(excluded), nil
}

// describeNetwork writes a network for the audit log. A group that does not
// exist is an error.
func describeNetwork(ctx context.Context, q store.Queries, network store.Network) (string, error) {
	var groups []string
	for _, id := range network.GroupIDs {
		group, err := q.GroupByID(ctx, id)
		if err != nil {
			return "", err
		}
		groups = append(groups, group.Name)
	}
	text := fmt.Sprintf("%s name=%q groups=%q", network.Prefix, network.Name, groups)
	if len(network.Excluded) > 0 {
		text += fmt.Sprintf(" excluded=%v", network.Excluded)
	}
	return text, nil
}

func (s *Server) handleCreateNetwork(w http.ResponseWriter, r *http.Request) {
	network := store.Network{Active: true, CreatedBy: CurrentUser(r).Username, CreatedAt: s.Now()}
	var err error
	if network.Prefix, err = validate.HostNetwork(r.PostFormValue("network")); err == nil {
		err = s.networkForm(r, &network)
	}
	if err == nil {
		network.ExpiresAt, err = s.ParseExpiry(r, s.Now())
	}
	if err != nil {
		s.Fail(w, r, networksPath, err)
		return
	}
	err = Change(s, r, s.extension.Networks.Change, "network.approve", func(ctx context.Context, q store.Queries) (string, error) {
		details, err := describeNetwork(ctx, q, network)
		if err != nil {
			return "", err
		}
		network.ID, err = q.CreateNetwork(ctx, network)
		return details + " " + DescribeExpiry(network.ExpiresAt), err
	})
	if err != nil {
		s.Fail(w, r, networksPath, err)
		return
	}
	Redirect(w, r, NetworkPath(network.ID), "saved")
}

// changeNetwork carries out a change of a network and returns to back, or to
// its page.
func (s *Server) changeNetwork(w http.ResponseWriter, r *http.Request, id int64, action, back, done string,
	change func(ctx context.Context, q store.Queries, network store.Network) (string, error)) {
	err := Change(s, r, s.extension.Networks.Change, action, func(ctx context.Context, q store.Queries) (string, error) {
		network, err := q.NetworkByID(ctx, id)
		if err != nil {
			return "", err
		}
		return change(ctx, q, network)
	})
	if err != nil {
		s.Fail(w, r, NetworkPath(id), err)
		return
	}
	Redirect(w, r, cmp.Or(back, NetworkPath(id)), done)
}

func (s *Server) handleUpdateNetwork(w http.ResponseWriter, r *http.Request, id int64) {
	s.changeNetwork(w, r, id, "network.update", "", "saved", func(ctx context.Context, q store.Queries, network store.Network) (string, error) {
		if err := s.networkForm(r, &network); err != nil {
			return "", err
		}
		details, err := describeNetwork(ctx, q, network)
		if err != nil {
			return "", err
		}
		return details, q.UpdateNetwork(ctx, network)
	})
}

// handleNetworkExpiry gives a network a new lifetime, also after its approval
// ended.
func (s *Server) handleNetworkExpiry(w http.ResponseWriter, r *http.Request, id int64) {
	s.changeNetwork(w, r, id, "network.expiry", "", "saved", func(ctx context.Context, q store.Queries, network store.Network) (string, error) {
		expires, err := s.ParseExpiry(r, s.Now())
		if err != nil {
			return "", err
		}
		return network.Prefix.String() + " " + DescribeExpiry(expires), q.SetNetworkExpiry(ctx, network.ID, expires)
	})
}

func (s *Server) handleDeleteNetwork(w http.ResponseWriter, r *http.Request, id int64) {
	s.changeNetwork(w, r, id, "network.delete", networksPath, "deleted", func(ctx context.Context, q store.Queries, network store.Network) (string, error) {
		return network.Prefix.String(), q.DeleteNetwork(ctx, network.ID)
	})
}
