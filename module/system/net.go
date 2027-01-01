package system

import (
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/validate"
	"github.com/fromix-de/libgate/webui"
)

// The network page has the tables of the network cards and of the roles, the
// routing page that of the routes. All their forms go to one path and are activated together, in one
// request to gatectl. A form carries the values it was made from in fields
// "old…", so that netChanges sends only what changes and netCurrent
// recognises a system that changed meanwhile.

const (
	netAction = "net"
	netPath   = base + netAction

	// Kinds of the forms beside those of gatectl.
	formCard  = "card"  // address and routing domain of a card
	formRoles = "roles" // cards of the roles and DNS servers
	formLink  = "link"  // a new link aggregation or VLAN

	// withPrefix has the browser ask for the prefix length; netCheck
	// checks the values.
	withPrefix  = `\s*[0-9.]+/[0-9]{1,2}\s*`
	withPrefix6 = `\s*[0-9A-Fa-f:]+/[0-9]{1,3}\s*`
	anyPrefix   = `\s*[0-9A-Fa-f:.]+/[0-9]{1,3}\s*`
)

// modeNone is the mode of a link aggregation or VLAN without an address.
const modeNone = "none"

var cardName = regexp.MustCompile(`^[a-z]+[0-9]+$`)

const (
	domainManagement = 0
	domainServices   = 1
)

// netRequest turns the forms of the network page into one request.
func netRequest(r *http.Request) (gatectl.Request, string, error) {
	request := gatectl.Request{Op: gatectl.OpNet, Revision: r.PostFormValue("revision")}
	for _, form := range webui.ReplayForms(r) {
		changes, err := netChanges(form)
		if err != nil {
			return request, "", err
		}
		request.Net = append(request.Net, changes...)
	}
	if len(request.Net) == 0 {
		return request, "", errors.New("no change")
	}
	return request, "system.net", nil
}

// netChanges reads the changes of one form.
func netChanges(v url.Values) ([]gatectl.NetChange, error) {
	get := func(name string) string { return strings.TrimSpace(v.Get(name)) }
	rdomain := 0
	if text := get("rdomain"); text != "" {
		n, err := strconv.Atoi(text)
		if err != nil || n < 0 || n > 255 {
			return nil, errors.New("invalid routing domain")
		}
		rdomain = n
	}
	ch := gatectl.NetChange{Kind: get("kind"), Interface: get("interface"), Rdomain: rdomain}
	switch ch.Kind {
	case formCard, gatectl.KindAdd:
		ch.Mode = get("mode")
		if ch.Mode != "dhcp" && ch.Mode != modeNone {
			ch.Address = get("address")
		}
		six := gatectl.NetChange{Kind: gatectl.KindAddress6, Interface: ch.Interface}
		if ch.Mode != modeNone {
			six.Address = get("address6")
		}
		if ch.Kind == gatectl.KindAdd {
			if six.Address != "" {
				return []gatectl.NetChange{ch, six}, nil
			}
			return []gatectl.NetChange{ch}, nil
		}
		var list []gatectl.NetChange
		if ch.Mode+" "+ch.Address != get("old_mode")+" "+get("old_address") {
			list = append(list, gatectl.NetChange{Kind: gatectl.KindAddress, Interface: ch.Interface, Mode: ch.Mode, Address: ch.Address})
		}
		// Without an address the card has none of either protocol.
		if six.Address != get("old_address6") && ch.Mode != modeNone {
			list = append(list, six)
		}
		if get("rdomain") != "" && get("rdomain") != get("old_rdomain") {
			list = append(list, gatectl.NetChange{Kind: gatectl.KindDomain, Interface: ch.Interface, Rdomain: rdomain})
		}
		return list, nil
	case gatectl.KindRemove:
		return []gatectl.NetChange{ch}, nil
	case formLink:
		if get("type") == gatectl.KindBundle {
			return []gatectl.NetChange{{Kind: gatectl.KindBundle, Interface: get("aggr"), Ports: addresses(get("ports"))}}, nil
		}
		return []gatectl.NetChange{{Kind: gatectl.KindVLAN, Interface: "vlan" + get("vnetid"), Parent: get("parent")}}, nil
	case gatectl.KindBundle:
		return []gatectl.NetChange{{Kind: ch.Kind, Interface: ch.Interface, Ports: addresses(get("ports"))}}, nil
	case gatectl.KindRouteAdd, gatectl.KindRouteSet, gatectl.KindRouteDelete:
		ch.Destination = get("destination")
		if ch.Kind != gatectl.KindRouteDelete {
			ch.Gateway = get("gateway")
		}
		return []gatectl.NetChange{ch}, nil
	case formRoles:
		return roleChanges(get), nil
	}
	return nil, errors.New("invalid change")
}

// netCheck refuses a form of the network page with a value that gatectl
// would not accept, before it gets into the draft.
func netCheck(v url.Values) error {
	switch v.Get("kind") {
	case formCard, gatectl.KindAdd:
		if v.Get("mode") != "dhcp" && v.Get("mode") != modeNone {
			if _, err := validate.HostAddress(v.Get("address")); err != nil {
				return err
			}
		}
		if text := strings.TrimSpace(v.Get("address6")); text != "" && v.Get("mode") != modeNone {
			_, err := validate.HostAddress6(text)
			return err
		}
	case gatectl.KindRouteAdd, gatectl.KindRouteSet:
		network, err := validate.Network(v.Get("destination"))
		if err != nil {
			return err
		}
		gateway, err := validate.Gateway(v.Get("gateway"))
		if err == nil && gateway.Is4() != network.Addr().Is4() {
			err = validate.ErrInvalidGateway
		}
		return err
	case formLink, gatectl.KindBundle:
		if v.Get("kind") == formLink && v.Get("type") != gatectl.KindBundle {
			if id, err := strconv.Atoi(v.Get("vnetid")); err != nil || id < 1 || id > 4094 || strconv.Itoa(id) != v.Get("vnetid") {
				return validate.ErrInvalidVLAN
			}
			return nil
		}
		ports := addresses(v.Get("ports"))
		if len(ports) == 0 || slices.ContainsFunc(ports, func(p string) bool { return !cardName.MatchString(p) }) {
			return validate.ErrInvalidPorts
		}
	case formRoles:
		for _, name := range []string{"dns_system", "dns_services"} {
			if v.Has(name) && v.Get(name) != v.Get("old_"+name) {
				if len(addresses(v.Get(name))) == 0 {
					return validate.ErrNoServer
				}
				for _, server := range addresses(v.Get(name)) {
					if _, err := validate.HostIP(server); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// roleChanges reads the form of the roles: only a role that moves and only
// DNS servers that change are sent.
func roleChanges(get func(string) string) []gatectl.NetChange {
	var list []gatectl.NetChange
	moves := map[string][]string{}
	for _, r := range []struct{ role, field string }{{"INT", "int"}, {"EXT", "ext"}} {
		if card := get(r.field); card != "" && card != get("old_"+r.field) {
			moves[card] = append(moves[card], r.role)
		}
	}
	for _, card := range []string{get("int"), get("ext")} {
		if roles := moves[card]; len(roles) > 0 {
			list = append(list, gatectl.NetChange{Kind: gatectl.KindRoles, Interface: card, Roles: roles})
			delete(moves, card)
		}
	}
	if servers := addresses(get("dns_system")); len(servers) > 0 && strings.Join(servers, " ") != get("old_dns_system") {
		list = append(list, gatectl.NetChange{Kind: gatectl.KindDNS, Rdomain: domainManagement, Servers: servers})
	}
	mgmt := get("mgmt")
	separate, separated := get("ext") != "" && get("ext") != mgmt, get("old_ext") != mgmt
	if servers := addresses(get("dns_services")); separate && len(servers) > 0 && (!separated || strings.Join(servers, " ") != get("old_dns_services")) {
		list = append(list, gatectl.NetChange{Kind: gatectl.KindDNS, Rdomain: domainServices, Servers: servers})
	}
	return list
}

func addresses(text string) []string { return strings.Fields(strings.ReplaceAll(text, ",", " ")) }

// netCurrent reports whether the system still has the values a form was
// made from. Routes and cards that are added replace nothing; gatectl refuses
// a route that exists already or is gone and a card that is in use.
func netCurrent(s *gatectl.State, v url.Values) bool {
	switch v.Get("kind") {
	case formCard, gatectl.KindRemove:
		return slices.ContainsFunc(s.Interfaces, func(i gatectl.Interface) bool {
			return i.Name == v.Get("interface") && i.Mode == v.Get("old_mode") && i.Address == v.Get("old_address") && i.Address6 == v.Get("old_address6") &&
				(v.Get("old_rdomain") == "" || strconv.Itoa(i.Rdomain) == v.Get("old_rdomain"))
		})
	case gatectl.KindBundle:
		return slices.ContainsFunc(s.Interfaces, func(i gatectl.Interface) bool {
			return i.Name == v.Get("interface") && strings.Join(i.Ports, " ") == v.Get("old_ports")
		})
	case gatectl.KindRouteSet:
		return gatewayOf(s, v.Get("rdomain"), v.Get("destination")) == v.Get("old_gateway")
	case formRoles:
		mgmt, internal, external := holder(s, "MGMT"), holder(s, "INT"), holder(s, "EXT")
		moved := v.Get("int") != v.Get("old_int") || v.Get("ext") != v.Get("old_ext")
		get := func(name string) string { return strings.Join(addresses(v.Get(name)), " ") }
		return (!moved || mgmt == v.Get("mgmt") && internal == v.Get("old_int") && external == v.Get("old_ext")) &&
			(get("dns_system") == get("old_dns_system") || strings.Join(s.SystemDNS.Servers, " ") == get("old_dns_system")) &&
			(get("dns_services") == get("old_dns_services") || strings.Join(s.DNS.Servers, " ") == get("old_dns_services"))
	}
	return true
}

// gatewayOf returns the gateway of a route, "" without one.
func gatewayOf(s *gatectl.State, rdomain, destination string) string {
	if isDefault(destination) {
		for _, g := range s.Gateways {
			if strconv.Itoa(g.Rdomain) == rdomain && g.IPv6 == (destination == gatectl.DefaultRoute6) {
				return g.Address
			}
		}
	}
	for _, r := range s.Routes {
		if strconv.Itoa(r.Rdomain) == rdomain && r.Destination == destination {
			return r.Gateway
		}
	}
	return ""
}

func isDefault(destination string) bool {
	return destination == gatectl.DefaultRoute || destination == gatectl.DefaultRoute6
}

// defaultOf returns the destination of a default gateway.
func defaultOf(g gatectl.Gateway) string {
	if g.IPv6 {
		return gatectl.DefaultRoute6
	}
	return gatectl.DefaultRoute
}

// holder returns the card of a role.
func holder(s *gatectl.State, role string) string {
	for _, i := range s.Interfaces {
		if slices.Contains(i.Roles, role) {
			return i.Name
		}
	}
	return ""
}

// tableSection is a table of a page with its heading. Badge sums up its
// content, State is "ok" or "warn".
type tableSection struct {
	Heading, Text string
	Table         webui.EditTable
	Badge, State  string
}

// networkTables describes the tables of the network page.
func networkTables(p webui.Page, s *gatectl.State) []tableSection {
	n := newNetwork(p, s)
	return []tableSection{
		{Heading: n.t("system.interfaces"), Text: n.t("system.interfaces_text"), Table: n.cards()},
		{Heading: n.t("system.links"), Text: n.t("system.links_text"), Table: n.links()},
		{Heading: n.t("system.roles"), Text: n.t("system.roles_text"), Table: n.roles()},
	}
}

func routingTables(p webui.Page, s *gatectl.State) []tableSection {
	n := newNetwork(p, s)
	return []tableSection{{Heading: n.t("system.routes"), Text: n.t("system.routing_text"), Table: n.routes()}}
}

func newNetwork(p webui.Page, s *gatectl.State) *network {
	n := &network{page: p, state: s, t: p.L.T}
	n.plan()
	return n
}

// network builds the tables from the state and the draft.
type network struct {
	page                     webui.Page
	state                    *gatectl.State
	t                        func(string, ...any) string
	mgmt, internal, external string              // cards of the roles after the draft
	planned                  []gatectl.Interface // cards after the draft
	placed                   []int               // their routing domains without the effect of the roles
}

// plan works the draft into the cards, for texts that follow from them.
func (n *network) plan() {
	s := n.state
	n.mgmt, n.internal, n.external = holder(s, "MGMT"), holder(s, "INT"), holder(s, "EXT")
	for _, d := range n.page.Settings.DraftOf(netPath, formRoles) {
		n.internal, n.external = d.Values.Get("int"), d.Values.Get("ext")
	}
	for _, i := range s.Interfaces {
		for _, d := range n.page.Settings.DraftOf(netPath, "card "+i.Name) {
			switch d.Values.Get("kind") {
			case gatectl.KindRemove:
				i.Mode, i.Address, i.Address6, i.Rdomain = gatectl.ModeUnused, "", "", 0
			case gatectl.KindAdd, formCard:
				i.Mode, i.Address = d.Values.Get("mode"), strings.TrimSpace(d.Values.Get("address"))
				i.Address6 = strings.TrimSpace(d.Values.Get("address6"))
				if i.Mode == "dhcp" || i.Mode == modeNone {
					i.Address = ""
				}
				if i.Mode == modeNone {
					i.Address6 = ""
				}
				if n, err := strconv.Atoi(d.Values.Get("rdomain")); err == nil {
					i.Rdomain = n
				}
			}
		}
		n.placed = append(n.placed, i.Rdomain)
		if n.serves(i.Name) {
			i.Rdomain = domainServices
		}
		n.planned = append(n.planned, i)
	}
}

// serves reports whether a card has INT or EXT apart from the management.
func (n *network) serves(card string) bool {
	return card != n.mgmt && (card == n.internal || card == n.external)
}

func (n *network) domain(rdomain int) string {
	text := strconv.Itoa(rdomain)
	switch rdomain {
	case domainManagement:
		text += " · " + n.t("system.rdomain_mgmt")
	case domainServices:
		text += " · " + n.t("system.rdomain_services")
	}
	return text
}

func (n *network) domainOptions(domains []int) []webui.EditOption {
	var options []webui.EditOption
	for _, d := range domains {
		options = append(options, webui.EditOption{Value: strconv.Itoa(d), Label: n.domain(d)})
	}
	return options
}

// domains lists the routing domains of the planned cards and all others given.
func (n *network) domains(more ...int) []int {
	for _, i := range n.planned {
		if i.Mode == "static" || i.Mode == "dhcp" {
			more = append(more, i.Rdomain)
		}
	}
	slices.Sort(more)
	return slices.Compact(more)
}

func (n *network) cards() webui.EditTable {
	table := webui.EditTable{ID: "interfaces", Action: netPath, Columns: []webui.EditColumn{
		{Label: n.t("system.interface"), Width: 20}, {Label: n.t("system.ip_address"), Width: 30}, {Label: n.t("system.rdomain"), Width: 20}}}
	for k, i := range n.state.Interfaces {
		unused := i.Mode == gatectl.ModeUnused
		name := webui.EditCell{Text: i.Name, Mono: true, Detail: i.MAC, Mark: "off", Title: n.t("system.link_none")}
		if i.Link == "active" {
			name.Mark, name.Title = "on", n.t("system.link_active")
		} else if i.MAC == "" && i.Parent == "" {
			name.Mark = "" // no network card
		}
		if i.Parent != "" {
			name.Detail = n.t("system.link_vlan_on", i.Parent)
		} else if len(i.Ports) > 0 {
			name.Detail = "LACP: " + strings.Join(i.Ports, " ")
		}
		row := webui.EditRow{Muted: unused && n.planned[k].Mode == gatectl.ModeUnused, Cells: []webui.EditCell{name, n.addressCell(i), {Text: n.domain(i.Rdomain)}}}
		if unused {
			row.Cells[2].Text = ""
		}
		if !i.Editable {
			row.Cells[1] = webui.EditCell{Text: strings.TrimSpace(i.Address + " " + i.Address6), Mono: true, Detail: i.Note.In(n.page.L.Language)}
			table.Rows = append(table.Rows, row)
			continue
		}
		identity := []webui.EditValue{{Name: "interface", Value: i.Name}}
		old := append(slices.Clone(identity), webui.EditValue{Name: "old_mode", Value: i.Mode}, webui.EditValue{Name: "old_address", Value: i.Address},
			webui.EditValue{Name: "old_address6", Value: i.Address6})
		key, title := "card "+i.Name, n.t("system.interface")+" "+i.Name
		if unused {
			row.Edit = &webui.EditForm{Key: key, Title: title + ": " + n.t("system.interface_add"), Hidden: append(identity, webui.EditValue{Name: "kind", Value: gatectl.KindAdd})}
			row.Verb, row.Fresh = n.t("system.interface_add"), true
			row.Notes = []string{n.t("system.interface_role_later")}
		} else {
			row.Edit = &webui.EditForm{Key: key, Title: title, Hidden: append(slices.Clone(old), webui.EditValue{Name: "kind", Value: formCard})}
			if i.Removable() && !n.serves(i.Name) && i.Parent == "" && len(i.Ports) == 0 {
				row.Remove = &webui.EditForm{Key: key, Title: title + ": " + n.t("table.remove"), Hidden: append(slices.Clone(old), webui.EditValue{Name: "kind", Value: gatectl.KindRemove})}
			}
		}
		if n.serves(i.Name) || len(i.Roles) > 0 {
			row.Cells[2] = webui.EditCell{Text: n.domain(n.planned[k].Rdomain)}
			row.Notes = []string{n.t("system.rdomain_of_role")}
			if unused {
				row.Edit.Hidden = append(row.Edit.Hidden, webui.EditValue{Name: "rdomain", Value: strconv.Itoa(n.planned[k].Rdomain)})
			}
		} else {
			field := webui.EditField{Name: "rdomain", Label: n.t("system.rdomain"), Value: strconv.Itoa(i.Rdomain),
				Options: n.domainOptions(n.domains(domainManagement, domainServices, i.Rdomain))}
			row.Cells[2] = webui.EditCell{Fields: []webui.EditField{field}}
			if unused {
				row.Cells[2].Fields[0].Value = strconv.Itoa(domainServices)
				row.Cells[2].Show = func(v url.Values) string {
					d, err := strconv.Atoi(v.Get("rdomain"))
					if err != nil || n.planned[k].Mode == gatectl.ModeUnused {
						return ""
					}
					return n.domain(d)
				}
			} else {
				row.Edit.Hidden = append(row.Edit.Hidden, webui.EditValue{Name: "old_rdomain", Value: strconv.Itoa(i.Rdomain)})
			}
		}
		table.Rows = append(table.Rows, row)
	}
	return table
}

// addressCell shows the address, or DHCP with the address it assigned.
func (n *network) addressCell(i gatectl.Interface) webui.EditCell {
	mode := i.Mode
	if mode != "dhcp" {
		mode = "static"
	}
	modes := []webui.EditOption{{Value: "static", Label: n.t("system.static"), Silent: true}, {Value: "dhcp", Label: "DHCP"}}
	if i.Parent != "" || len(i.Ports) > 0 {
		// It may carry only VLANs or not be in use yet.
		modes = append(modes, webui.EditOption{Value: modeNone, Label: n.t("system.no_address"), Disabled: len(i.Roles) > 0})
		mode = i.Mode
	}
	cell := webui.EditCell{Mono: true, Fields: []webui.EditField{
		{Name: "mode", Label: n.t("system.mode"), Value: mode, Options: modes},
		{Name: "address", Label: n.t("system.ip_address"), Value: i.Address, Placeholder: "a.b.c.d/24", MaxLength: 18, Required: true, Pattern: withPrefix, Hint: n.t("flash.invalid_host_address"), When: "mode=static"},
		{Name: "address6", Label: n.t("system.ip6_address"), Value: i.Address6, Placeholder: "IPv6/64", MaxLength: 43, Pattern: withPrefix6, Hint: n.t("flash.invalid_host_address6"), When: "mode!=none"}}}
	if i.Mode == "dhcp" {
		cell.Detail = strings.Join(i.Live, " ")
	}
	if shared := sharedAddresses(i); shared != "" {
		cell.Detail = strings.TrimSpace(cell.Detail + " " + n.t("pair.shared_address", shared))
	}
	if i.Mode == gatectl.ModeUnused {
		cell.None = n.t("system.interface_unused")
	}
	return cell
}

// sharedAddresses are those both nodes of a pair serve on a card.
func sharedAddresses(i gatectl.Interface) string {
	return strings.TrimSpace(i.Shared + " " + i.Shared6)
}

// links shows the link aggregations and VLANs and creates them. They get
// their address and role in the other tables once they exist.
func (n *network) links() webui.EditTable {
	table := webui.EditTable{ID: "links", Action: netPath, Columns: []webui.EditColumn{
		{Label: n.t("system.interface"), Width: 20}, {Label: n.t("system.link_type"), Width: 20}, {Label: n.t("system.link_on"), Width: 40}}}
	ports := func(value string) webui.EditField {
		return webui.EditField{Name: "ports", Label: n.t("system.link_ports"), Value: value, Placeholder: "em2 em3", MaxLength: 80, Required: true,
			Pattern: `\s*[a-z]+[0-9]+([\s,]+[a-z]+[0-9]+)*\s*`, Hint: n.t("flash.invalid_ports")}
	}
	var free []string
	var parents []webui.EditOption
	for _, i := range n.state.Interfaces {
		if len(i.Ports) == 0 && i.Parent == "" {
			if i.Mode == gatectl.ModeUnused {
				free = append(free, i.Name)
			}
			if i.Bundle == "" {
				parents = append(parents, webui.EditOption{Value: i.Name, Label: i.Name})
			}
			continue
		}
		key, title := "link "+i.Name, n.t("system.interface")+" "+i.Name
		row := webui.EditRow{Cells: []webui.EditCell{{Text: i.Name, Mono: true}, {Text: "VLAN"}, {Text: i.Parent, Mono: true}}}
		old := []webui.EditValue{{Name: "interface", Value: i.Name}, {Name: "old_mode", Value: i.Mode}, {Name: "old_address", Value: i.Address},
			{Name: "old_address6", Value: i.Address6}, {Name: "old_rdomain", Value: strconv.Itoa(i.Rdomain)}}
		if len(i.Ports) > 0 {
			parents = append(parents, webui.EditOption{Value: i.Name, Label: i.Name})
			list := strings.Join(i.Ports, " ")
			row.Cells[1].Text = n.t("system.link_aggr")
			row.Cells[2] = webui.EditCell{Mono: true, Fields: []webui.EditField{ports(list)}}
			if len(i.PortsDown) > 0 {
				row.Cells[0].Mark, row.Cells[0].Title = "bad", n.t("system.link_none")
				if i.Link == "active" {
					row.Cells[0].Title = n.t("system.link_reduced")
				}
				row.Cells[2].Detail = n.t("system.link_down", strings.Join(i.PortsDown, ", "))
			}
			if i.Editable {
				row.Edit = &webui.EditForm{Key: key, Title: title, Hidden: []webui.EditValue{{Name: "kind", Value: gatectl.KindBundle},
					{Name: "interface", Value: i.Name}, {Name: "old_ports", Value: list}}}
				row.Notes = []string{n.t("system.link_first")}
			}
		}
		carries := slices.ContainsFunc(n.state.Interfaces, func(o gatectl.Interface) bool { return o.Parent == i.Name })
		if i.Removable() && !n.serves(i.Name) && !carries {
			row.Remove = &webui.EditForm{Key: "card " + i.Name, Title: title + ": " + n.t("table.remove"), Hidden: append(old, webui.EditValue{Name: "kind", Value: gatectl.KindRemove})}
		}
		table.Rows = append(table.Rows, row)
	}
	var names []webui.EditOption
	for k := range 10 {
		name := "aggr" + strconv.Itoa(k)
		if !slices.ContainsFunc(n.state.Interfaces, func(i gatectl.Interface) bool { return i.Name == name }) {
			names = append(names, webui.EditOption{Value: name, Label: name})
		}
	}
	if len(parents) == 0 || len(names) == 0 {
		return table
	}
	types := []webui.EditOption{{Value: gatectl.KindBundle, Label: n.t("system.link_aggr")}, {Value: gatectl.KindVLAN, Label: "VLAN"}}
	first := types[0].Value
	if len(free) == 0 {
		types[0].Disabled, first = true, gatectl.KindVLAN
	}
	bundle, vlan := "type="+gatectl.KindBundle, "type="+gatectl.KindVLAN
	name := webui.EditField{Name: "aggr", Label: n.t("system.interface"), Value: names[0].Value, Options: names, When: bundle}
	id := webui.EditField{Name: "vnetid", Label: n.t("system.link_vlan_id"), Placeholder: "1–4094", MaxLength: 4, Required: true, Pattern: `[1-9][0-9]{0,3}`, Hint: n.t("flash.invalid_vlan"), When: vlan}
	members := ports(strings.Join(free[:min(len(free), 2)], " "))
	members.When = bundle
	parent := webui.EditField{Name: "parent", Label: n.t("system.link_on"), Value: parents[len(parents)-1].Value, Options: parents, When: vlan}
	table.New = &webui.EditRow{Verb: n.t("system.link_add"), Notes: []string{n.t("system.link_switch"), n.t("system.link_address_later")},
		Edit: &webui.EditForm{Title: n.t("system.link_add"), Hidden: []webui.EditValue{{Name: "kind", Value: formLink}}},
		Cells: []webui.EditCell{{Mono: true, Fields: []webui.EditField{name, id}},
			{Fields: []webui.EditField{{Name: "type", Label: n.t("system.link_type"), Value: first, Options: types}}},
			{Mono: true, Fields: []webui.EditField{members, parent}}}}
	return table
}

func (n *network) roles() webui.EditTable {
	s := n.state
	table := webui.EditTable{ID: "roles", Action: netPath, Columns: []webui.EditColumn{
		{Label: n.t("system.role"), Width: 40}, {Label: n.t("system.interface"), Width: 30}, {Label: n.t("system.dns_server"), Width: 30}}}
	mgmt, internal, external := holder(s, "MGMT"), holder(s, "INT"), holder(s, "EXT")
	system, services := strings.Join(s.SystemDNS.Servers, " "), strings.Join(s.DNS.Servers, " ")
	servers := func(name, label, value string) webui.EditField {
		return webui.EditField{Name: name, Label: label, Value: value, Placeholder: "192.0.2.53", MaxLength: 400, Required: true}
	}
	ofSystem := webui.EditCell{Text: n.t("system.dns_external"), Detail: s.SystemDNS.Error.In(n.page.L.Language)}
	if system != "" {
		ofSystem = webui.EditCell{Mono: true, Fields: []webui.EditField{servers("dns_system", n.t("system.dns_of_mgmt"), system)}}
	}
	role := func(name string) webui.EditCell {
		return webui.EditCell{Badge: name, Text: n.t("system.role_" + strings.ToLower(name)), Detail: n.t("system.role_" + strings.ToLower(name) + "_text")}
	}
	cardOf := func(name string) webui.EditCell { return webui.EditCell{Text: name, Mono: true} }
	rows := []webui.EditRow{
		{Cells: []webui.EditCell{role("MGMT"), cardOf(mgmt), ofSystem}},
		{Cells: []webui.EditCell{role("INT"), cardOf(internal), {}}},
		{Cells: []webui.EditCell{role("EXT"), cardOf(external), {}}},
	}
	form := &webui.EditForm{Key: formRoles, Title: n.t("system.roles"), Hidden: []webui.EditValue{{Name: "kind", Value: formRoles}, {Name: "mgmt", Value: mgmt},
		{Name: "old_int", Value: internal}, {Name: "old_ext", Value: external}, {Name: "old_dns_system", Value: system}, {Name: "old_dns_services", Value: services}}}
	movable := mgmt != "" && internal != "" && external != "" &&
		!slices.ContainsFunc(s.Interfaces, func(i gatectl.Interface) bool { return len(i.Roles) > 0 && !i.Editable })
	if movable {
		together := webui.EditTogether{Value: mgmt, Enter: n.t("system.roles_enter", mgmt), Leave: n.t("system.roles_leave", mgmt)}
		choice := func(name, role, current, other string) webui.EditCell {
			pair := together
			pair.Field = other
			return webui.EditCell{Fields: []webui.EditField{{Name: name, Label: n.t("system.role_card", n.t("system.role_"+role)), Value: current, Options: n.cardOptions(name == "int"), Together: &pair}}}
		}
		rows[1].Cells[1], rows[2].Cells[1] = choice("int", "int", internal, "ext"), choice("ext", "ext", external, "int")
		proposal := services
		if proposal == "" {
			proposal = system
		}
		field := servers("dns_services", n.t("system.dns_of_services"), proposal)
		field.When, field.Else = "ext!="+mgmt, n.t("system.dns_as_mgmt")
		rows[2].Cells[2] = webui.EditCell{Mono: true, Fields: []webui.EditField{field}}
		if services == "" && external != mgmt {
			// The services have servers of their own that cannot be read: a
			// proposal would replace them unnoticed.
			rows[2].Cells[2] = webui.EditCell{Text: n.t("system.dns_external"), Detail: s.DNS.Error.In(n.page.L.Language)}
		}
		table.Effect = n.t("system.roles_confirm", int(gatectl.ConfirmWindow.Seconds()))
	}
	if movable || system != "" {
		table.Form = form
	}
	table.Rows = rows
	return table
}

// cardOptions lists the cards for INT or EXT with what follows from the
// choice: the address of the proxy and the change of the routing domain.
func (n *network) cardOptions(internal bool) []webui.EditOption {
	var options []webui.EditOption
	for k, i := range n.planned {
		o := webui.EditOption{Value: i.Name, Label: i.Name}
		if !i.Editable {
			continue
		}
		if i.Mode != "static" && i.Mode != "dhcp" {
			o.Label, o.Disabled = i.Name+" ("+n.t("system.interface_unused_short")+")", true
		}
		var effects []string
		if internal && i.Mode == "dhcp" {
			effects = append(effects, n.t("system.proxy_moves_dhcp"))
		} else if internal {
			address, _, _ := strings.Cut(i.Address, "/")
			if six, _, _ := strings.Cut(i.Address6, "/"); six != "" {
				address += ", " + six
			}
			effects = append(effects, n.t("system.proxy_moves", address))
		}
		if i.Name != n.mgmt && n.placed[k] != domainServices {
			effects = append(effects, n.t("system.rdomain_moves", i.Name))
		}
		o.Effect = strings.Join(effects, "\n")
		options = append(options, o)
	}
	return options
}

func (n *network) routes() webui.EditTable {
	table := webui.EditTable{ID: "routing", Action: netPath, Columns: []webui.EditColumn{
		{Label: n.t("system.destination"), Width: 20}, {Label: n.t("system.gateway"), Width: 20}, {Label: n.t("system.route_over"), Width: 15}, {Label: n.t("system.rdomain"), Width: 15}}}
	domains := n.domains()
	for _, d := range domains {
		table.Rows = append(table.Rows, n.routeRow(gatectl.Route{Rdomain: d, Destination: gatectl.DefaultRoute,
			Gateway: gatewayOf(n.state, strconv.Itoa(d), gatectl.DefaultRoute)}))
		six := gatewayOf(n.state, strconv.Itoa(d), gatectl.DefaultRoute6)
		if six != "" || slices.ContainsFunc(n.planned, func(i gatectl.Interface) bool { return i.Rdomain == d && i.Address6 != "" }) {
			table.Rows = append(table.Rows, n.routeRow(gatectl.Route{Rdomain: d, Destination: gatectl.DefaultRoute6, Gateway: six}))
		}
		for _, r := range n.state.Routes {
			if r.Rdomain == d {
				table.Rows = append(table.Rows, n.routeRow(r))
			}
		}
	}
	// Routes of a routing domain the draft empties must stay removable.
	for _, r := range n.state.Routes {
		if !slices.Contains(domains, r.Rdomain) {
			table.Rows = append(table.Rows, n.routeRow(r))
		}
	}
	for _, g := range n.state.Gateways {
		if g.Address != "" && !slices.Contains(domains, g.Rdomain) {
			table.Rows = append(table.Rows, n.routeRow(gatectl.Route{Rdomain: g.Rdomain, Destination: defaultOf(g), Gateway: g.Address}))
		}
	}
	if len(domains) == 0 {
		return table
	}
	add := n.routeRow(gatectl.Route{Rdomain: domains[len(domains)-1]})
	add.Verb, add.Remove = n.t("system.route_add"), nil
	add.Cells[0] = webui.EditCell{Mono: true, Fields: []webui.EditField{{Name: "destination", Label: n.t("system.destination"), Placeholder: "192.0.2.0/24", MaxLength: 43, Required: true, Pattern: anyPrefix, Hint: n.t("flash.invalid_network")}}}
	add.Cells[3] = webui.EditCell{Fields: []webui.EditField{{Name: "rdomain", Label: n.t("system.rdomain"), Value: strconv.Itoa(domains[len(domains)-1]), Options: n.domainOptions(domains)}}}
	add.Edit = &webui.EditForm{Title: n.t("system.route_add"), Hidden: []webui.EditValue{{Name: "kind", Value: gatectl.KindRouteAdd}}}
	table.New = &add
	return table
}

// routeRow is the row of a route. A routing domain without default route
// has a row for it, unless DHCP provides one.
func (n *network) routeRow(r gatectl.Route) webui.EditRow {
	rdomain := strconv.Itoa(r.Rdomain)
	key := "route " + rdomain + " " + r.Destination
	identity := []webui.EditValue{{Name: "rdomain", Value: rdomain}, {Name: "destination", Value: r.Destination}}
	with := func(kind string) []webui.EditValue {
		return append(slices.Clone(identity), webui.EditValue{Name: "kind", Value: kind})
	}
	destination, title := webui.EditCell{Text: r.Destination, Mono: true}, n.t("system.route")+" "+r.Destination
	if isDefault(r.Destination) {
		name := n.t("system.route_default")
		if r.Destination == gatectl.DefaultRoute6 {
			name += " IPv6"
		}
		destination = webui.EditCell{Text: name, Detail: r.Destination}
		title = name + " (" + n.domain(r.Rdomain) + ")"
	}
	row := webui.EditRow{Cells: []webui.EditCell{destination,
		{Mono: true, Empty: n.t("system.route_missing"), Fields: []webui.EditField{{Name: "gateway", Label: n.t("system.gateway"), Value: r.Gateway, Placeholder: gatewayExample(r.Destination), MaxLength: 60, Required: true}}},
		{Mono: true, Show: n.over}, {Text: n.domain(r.Rdomain)}}}
	if r.Gateway == "" {
		if r.Destination == gatectl.DefaultRoute && slices.ContainsFunc(n.planned, func(i gatectl.Interface) bool { return i.Rdomain == r.Rdomain && i.Mode == "dhcp" }) {
			row.Cells[1] = webui.EditCell{Text: n.t("system.route_dhcp")}
			return row
		}
		row.Edit, row.Verb, row.Fresh = &webui.EditForm{Key: key, Title: title, Hidden: with(gatectl.KindRouteAdd)}, n.t("system.route_enter"), true
		return row
	}
	row.Edit = &webui.EditForm{Key: key, Title: title, Hidden: append(with(gatectl.KindRouteSet), webui.EditValue{Name: "old_gateway", Value: r.Gateway})}
	row.Remove = &webui.EditForm{Key: key, Title: title + ": " + n.t("table.remove"), Hidden: with(gatectl.KindRouteDelete)}
	return row
}

func gatewayExample(destination string) string {
	if strings.Contains(destination, ":") {
		return "fe80::1%em1"
	}
	return "192.0.2.1"
}

// over names the card in whose network the gateway of a row lies.
func (n *network) over(v url.Values) string {
	gateway, err := netip.ParseAddr(strings.TrimSpace(v.Get("gateway")))
	if err != nil {
		return ""
	}
	for _, i := range n.planned {
		if strconv.Itoa(i.Rdomain) != v.Get("rdomain") {
			continue
		}
		for _, address := range []string{i.Address, i.Address6} {
			network, err := netip.ParsePrefix(address)
			if gateway.Zone() == i.Name || err == nil && network.Contains(gateway) {
				return i.Name
			}
		}
	}
	return ""
}
