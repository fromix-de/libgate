package system

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/webui"
)

const (
	// base is the path of the pages of the module.
	base = "/modules/system/"
	// AccessPath is the page of the access lists, AccessTitleKey the
	// title of its tile.
	AccessPath     = base + "access"
	AccessTitleKey = "system.access"
	// ClientsTextKey marks the line of the access tile that names the service
	// address of the proxy and the clients allowed to use it.
	ClientsTextKey = "system.tile_clients"
)

// ProxyAccess reads the service address of the proxy and the allowed
// clients from tiles as SettingsTiles returned them; ok is false when the
// tiles do not name them, for example because gatectl was not reachable.
func ProxyAccess(tiles []module.Tile) (address string, clients []string, ok bool) {
	for _, tile := range tiles {
		for _, text := range tile.Texts {
			if text.Key != ClientsTextKey || len(text.Args) != 2 {
				continue
			}
			address, _ = text.Args[0].(string)
			list, _ := text.Args[1].(string)
			return address, strings.Split(list, ", "), list != ""
		}
	}
	return "", nil, false
}

// AllowedClients returns the clients the packet filter allows and the page to
// change them, for webui.Networks.
func AllowedClients(s *webui.Server) func(r *http.Request) (clients []string, page string, ok bool) {
	return func(r *http.Request) ([]string, string, bool) {
		_, clients, ok := ProxyAccess(s.SettingsStatus(r).Tiles)
		return clients, AccessPath, ok
	}
}

// SettingsTiles summarises network, names, time and access for the
// overview of the settings. It reads the fast parts of the system state;
// a failed read shows the tiles with the mark "unavailable".
func (p *page) SettingsTiles(r *http.Request) []module.Tile {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	actor := webui.CurrentUser(r).Username
	network := module.Tile{Path: base, TitleKey: "system.network"}
	routing := module.Tile{Path: base + routingPage, TitleKey: "system.routing"}
	names := module.Tile{Path: base + "#names", TitleKey: "system.identity"}
	clock := module.Tile{Path: base + timePage, TitleKey: "system.time"}
	access := module.Tile{Path: AccessPath, TitleKey: AccessTitleKey}
	accounts := module.Tile{Path: base + "accounts", TitleKey: "system.accounts"}
	var monitoring, offsite *module.Tile // the tile of the clock reports that gatectl does not answer
	unavailable := func(tiles ...*module.Tile) {
		for _, t := range tiles {
			t.Status, t.StatusKey = "warn", "system.unavailable_short"
		}
	}

	if response, err := p.client.Call(ctx, gatectl.Request{Op: gatectl.OpState, Actor: actor}); err != nil || response.State == nil {
		unavailable(&network, &routing, &access, &accounts)
	} else {
		s := response.State
		for _, i := range s.Interfaces {
			if len(i.Roles) == 0 && i.Address == "" && len(i.Live) == 0 {
				continue
			}
			address := i.Address
			if address == "" && len(i.Live) > 0 {
				address = i.Live[0]
			}
			if i.Mode == "dhcp" && address == "" {
				address = "DHCP"
			}
			network.Lines = append(network.Lines, strings.Join(strings.Fields(i.Name+" "+address+" "+i.Address6), " "))
		}
		for _, g := range s.Gateways {
			if g.Address == "" && g.IPv6 {
				continue
			}
			if g.Address == "" {
				g.Address = "DHCP"
			}
			routing.Texts = append(routing.Texts, module.Text{Key: "system.tile_gateway", Args: []any{g.Address, g.Rdomain}})
		}
		if s.Pending != nil {
			network.Status, network.StatusKey = "warn", "system.tile_pending"
		}
		access.Lines = append(access.Lines, s.Access.Interface)
		access.Lines = append(access.Lines, strings.Join(s.Access.Sources, ", "))
		if len(s.Access.Clients) > 0 {
			access.Texts = append(access.Texts, module.Text{Key: ClientsTextKey, Args: []any{s.Access.ClientsAddress, strings.Join(s.Access.Clients, ", ")}})
		}
		if s.Access.Pending != nil {
			access.Status, access.StatusKey = "warn", "system.tile_pending"
		}
		present := 0
		for _, a := range s.Accounts {
			if a.Present {
				present++
			}
		}
		accounts.Texts = append(accounts.Texts, module.Text{Key: "system.tile_accounts", Args: []any{present}})
	}

	if response, err := p.client.Call(ctx, gatectl.Request{Op: gatectl.OpSystem, Actor: actor}); err != nil || response.System == nil {
		unavailable(&names, &clock)
	} else {
		info := response.System
		names.Lines = append(names.Lines, strings.Trim(info.Hostname+"."+info.Domain, "."))
		clock.Lines = append(clock.Lines, info.Zone)
		if len(info.NTPServers) > 0 {
			clock.Texts = append(clock.Texts, module.Text{Key: "system.tile_ntp", Args: []any{strings.Join(info.NTPServers, ", ")}})
		}
		clock.Status, clock.StatusKey = clockState(info)
		monitoring, offsite = snmpTile(info.SNMP), offsiteTile(info.Offsite)
	}
	tiles := []module.Tile{access, accounts, network, routing, names, clock}
	for _, tile := range []*module.Tile{monitoring, offsite} {
		if tile != nil {
			tiles = append(tiles, *tile)
		}
	}
	if tile := p.logTile(ctx, actor); tile != nil {
		tiles = append(tiles, *tile)
	}
	if tile := p.pairTile(time.Now()); tile != nil {
		tiles = append(tiles, *tile)
	}
	return append(tiles, p.updatesTile(ctx))
}
