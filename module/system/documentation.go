package system

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fromix-de/libgate/cert"
	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/systemdoc"
	"github.com/fromix-de/libgate/webui"
)

// documentationTimeout limits all requests to gatectl for one document.
const documentationTimeout = 4 * time.Minute

// Documentation describes the operating system for the system documentation.
// Everything comes from requests to gatectl that change nothing; a part that
// fails is named as a gap.
func (p *page) Documentation(r *http.Request, t i18n.Translator) systemdoc.Contribution {
	ctx, cancel := context.WithTimeout(r.Context(), documentationTimeout)
	defer cancel()
	c := systemdoc.Contribution{Platform: true}
	gap := func(what, text string) { c.Gaps = append(c.Gaps, t.T(what)+": "+text) }
	call := func(what, op, detail string) gatectl.Response {
		response, err := p.client.Call(ctx, gatectl.Request{Op: op, Actor: webui.CurrentUser(r).Username, Detail: detail})
		if err != nil {
			gap(what, gatectl.Localize(err, t.Language))
			return gatectl.Response{}
		}
		return response
	}
	add := func(chapter string, write func(w *systemdoc.Writer)) {
		c.Parts = append(c.Parts, systemdoc.Part{Chapter: chapter, Write: write})
	}

	inventory := call("systemdoc.sys.inventory", gatectl.OpInventory, "").Inventory
	state := call("settings.group.network", gatectl.OpState, "").State
	status := call("systemdoc.sys.platform", gatectl.OpSystem, gatectl.DetailStatus).System
	services := call("systemdoc.chapter.services", gatectl.OpSystem, gatectl.DetailServices).System
	update := call("systemdoc.chapter.changes", gatectl.OpUpdateState, "").Update

	if status != nil {
		for _, text := range status.Errors {
			gap("systemdoc.sys.platform", text.In(t.Language))
		}
	}
	if services != nil {
		for _, text := range services.Errors {
			gap("systemdoc.chapter.services", text.In(t.Language))
		}
	}
	if inventory != nil {
		for _, text := range inventory.Errors {
			gap("systemdoc.sys.inventory", text.In(t.Language))
		}
		for _, file := range inventory.Files {
			if file.Error != "" {
				gap("systemdoc.chapter.files", file.Path+": "+file.Error)
			}
		}
		c.Files = inventory.Files
		documentInventory(inventory, t, add)
	}
	if state != nil {
		if state.ServiceRdomain() == 1 && !state.DNS.Error.IsZero() {
			gap("settings.group.network", state.DNS.Error.In(t.Language))
		}
		documentState(state, t, add)
	}
	if pair := p.pairStatus(); pair != nil {
		documentPair(pair, t, p.env.Pages.Location(), add)
	}
	if status != nil {
		if info, err := p.logInfo(ctx, webui.CurrentUser(r).Username, logAge); err != nil {
			gap("systemdoc.sys.remote_log", gatectl.Localize(err, t.Language))
		} else if info != nil {
			status.LogLink = info.LogLink
		}
		documentStatus(status, p.env.RequestLog, t, add)
	}
	if services != nil {
		add(systemdoc.Services, func(w *systemdoc.Writer) {
			w.Topic(t.T("systemdoc.sys.services"), "")
			var rows [][]string
			if f := services.Filter; f != nil {
				key, args := filterState(*f)
				rows = append(rows, []string{t.T("system.filter"), t.T(key, args...)})
			}
			for _, s := range services.Services {
				running := t.T("systemdoc.sys.stopped")
				if s.Running {
					running = t.T("systemdoc.sys.running")
				}
				rows = append(rows, []string{s.Name, running})
			}
			for _, name := range services.Switches {
				rows = append(rows, []string{name, t.T("system.switch_on")})
			}
			w.Grid([]systemdoc.Column{{Title: t.T("systemdoc.sys.service"), Width: 0.6, Mono: true}, {Title: t.T("systemdoc.sys.state"), Width: 0.4}}, rows)
		})
	}
	if update != nil {
		documentUpdates(update, p.source(ctx), t, add)
	}
	return c
}

type adder func(chapter string, write func(w *systemdoc.Writer))

func documentInventory(v *gatectl.Inventory, t i18n.Translator, add adder) {
	none := t.T("systemdoc.none")
	or := func(value string) string {
		if value == "" {
			return none
		}
		return value
	}
	add(systemdoc.Overview, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.sys.platform"), t.T("systemdoc.sys.platform_intro"))
		boot := none
		if !v.Boot.IsZero() {
			boot = w.DateTime(v.Boot)
		}
		w.Details([][2]string{
			{"gateOS", or(v.Platform)},
			{t.T("systemdoc.sys.kernel"), or(v.Kernel)},
			{t.T("systemdoc.sys.machine"), or(v.Machine)},
			{t.T("systemdoc.sys.processor"), strings.TrimSpace(v.Processor + " (" + v.Processors + ")")},
			{t.T("systemdoc.sys.memory"), or(v.Memory)},
			{t.T("systemdoc.sys.boot"), boot},
			{t.T("systemdoc.sys.patches"), or(strings.Join(v.Patches, ", "))},
			{t.T("systemdoc.sys.packages"), or(strings.Join(v.Packages, ", "))},
		})
	})
	add(systemdoc.Access, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.sys.rules"), t.T("systemdoc.sys.rules_intro"))
		if v.Rules == "" {
			w.Text(none)
			return
		}
		w.Preformatted(v.Rules, 7, w.Palette().Text)
		w.Topic(t.T("systemdoc.sys.outbound"), t.T("systemdoc.sys.outbound_intro"))
		var rows [][]string
		for _, o := range outbound(v.Rules) {
			user := t.T("systemdoc.sys.outbound_any")
			if len(o.users) > 0 {
				names := make([]string, 0, len(o.users))
				for _, id := range o.users {
					if name := v.RuleUsers[id]; name != "" {
						id = name
					}
					names = append(names, id)
				}
				user = strings.Join(names, ", ")
			}
			target := t.T("systemdoc.sys.outbound_all")
			if len(o.ports) > 0 {
				target = strings.Join(o.ports, ", ")
			}
			address := t.T("systemdoc.sys.outbound_all")
			if hosts, every := o.addresses(v.RuleTables); !every {
				if address = strings.Join(hosts, ", "); address == "" {
					address, target = none, none
				}
			}
			rows = append(rows, []string{o.label, user, strings.Join(o.protocols, ", "), address, target})
		}
		w.Grid([]systemdoc.Column{{Title: t.T("systemdoc.sys.outbound_rule"), Width: 0.2, Mono: true}, {Title: t.T("systemdoc.sys.outbound_user"), Width: 0.21},
			{Title: t.T("systemdoc.sys.outbound_protocol"), Width: 0.14}, {Title: t.T("systemdoc.sys.outbound_address"), Width: 0.23}, {Title: t.T("systemdoc.sys.outbound_ports"), Width: 0.22}}, rows)
	})
	add(systemdoc.Users, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.sys.users"), t.T("systemdoc.sys.users_intro", v.ServiceAccounts))
		var rows, keys [][]string
		for _, u := range v.Users {
			rows = append(rows, []string{u.Name, u.ID, strings.Join(u.Groups, ", "), w.YesNo(u.Password), strconv.Itoa(len(u.Keys)), u.Comment})
			for _, k := range u.Keys {
				keys = append(keys, []string{u.Name, k.Type, k.Fingerprint, k.Name})
			}
		}
		w.Grid([]systemdoc.Column{{Title: t.T("systemdoc.sys.account"), Width: 0.16}, {Title: "UID", Width: 0.09}, {Title: t.T("systemdoc.sys.groups"), Width: 0.24},
			{Title: t.T("systemdoc.sys.password"), Width: 0.13}, {Title: t.T("systemdoc.core.keys"), Width: 0.13}, {Title: t.T("systemdoc.sys.comment"), Width: 0.25}}, rows)
		w.Topic(t.T("systemdoc.sys.ssh_keys"), "")
		w.Grid(keyColumns(t, t.T("systemdoc.sys.account")), keys)
	})
	add(systemdoc.Users, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.sys.doas"), t.T("systemdoc.sys.doas_intro"))
		for _, f := range v.Files {
			if f.Path == "/etc/doas.conf" && f.Error == "" {
				w.Preformatted(f.Content, 7, w.Palette().Text)
				return
			}
		}
		w.Text(none)
	})
	add(systemdoc.Services, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.sys.ports"), t.T("systemdoc.sys.ports_intro"))
		var rows [][]string
		for _, s := range v.Listeners {
			rows = append(rows, []string{s.Protocol, s.Address, strconv.Itoa(s.Rdomain), s.Program, s.User})
		}
		w.Grid([]systemdoc.Column{{Title: t.T("systemdoc.sys.protocol"), Width: 0.12}, {Title: t.T("systemdoc.core.listen"), Width: 0.32, Mono: true},
			{Title: "rdomain", Width: 0.12}, {Title: t.T("systemdoc.sys.program"), Width: 0.22, Mono: true}, {Title: t.T("systemdoc.sys.account"), Width: 0.22, Mono: true}}, rows)
		w.Topic(t.T("systemdoc.sys.host_keys"), "")
		w.Grid(keyColumns(t, t.T("systemdoc.core.file")), keyRows(v.HostKeys))
		w.Topic(t.T("systemdoc.sys.anchors"), t.T("systemdoc.sys.anchors_intro"))
		w.Grid(keyColumns(t, t.T("systemdoc.core.file")), keyRows(v.TrustAnchors))
	})
	add(systemdoc.Hardening, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.sys.kernel_protection"), "")
		w.Details([][2]string{{t.T("systemdoc.sys.securelevel"), or(v.SecureLevel)}})
		w.Topic(t.T("systemdoc.sys.mounts"), t.T("systemdoc.sys.mounts_intro"))
		var rows [][]string
		for _, m := range v.Mounts {
			rows = append(rows, []string{m.Path, m.Device, m.Type, m.Options})
		}
		w.Grid([]systemdoc.Column{{Title: t.T("systemdoc.sys.mount"), Width: 0.2, Mono: true}, {Title: t.T("systemdoc.sys.device"), Width: 0.22, Mono: true},
			{Title: t.T("systemdoc.sys.filesystem"), Width: 0.13}, {Title: t.T("systemdoc.sys.options"), Width: 0.45}}, rows)
	})
}

func keyColumns(t i18n.Translator, first string) []systemdoc.Column {
	return []systemdoc.Column{{Title: first, Width: 0.24}, {Title: t.T("systemdoc.sys.key_type"), Width: 0.17},
		{Title: t.T("systemdoc.core.cert_fingerprint"), Width: 0.41, Mono: true}, {Title: t.T("systemdoc.sys.comment"), Width: 0.18}}
}

func keyRows(keys []gatectl.Key) [][]string {
	var rows [][]string
	for _, k := range keys {
		rows = append(rows, []string{k.Name, k.Type, k.Fingerprint, ""})
	}
	return rows
}

// interfaceMode names the state of a card without a configuration.
func interfaceMode(mode string, t i18n.Translator) string {
	if mode == gatectl.ModeUnused {
		return t.T("system.interface_unused")
	}
	return mode
}

func documentState(s *gatectl.State, t i18n.Translator, add adder) {
	list := func(values []string) string {
		if len(values) == 0 {
			return t.T("systemdoc.none")
		}
		return strings.Join(values, ", ")
	}
	add(systemdoc.Network, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.sys.interfaces"), t.T("systemdoc.sys.interfaces_intro"))
		var rows [][]string
		for _, i := range s.Interfaces {
			var roles []string
			for _, role := range i.Roles {
				switch role {
				case "MGMT", "INT", "EXT":
					role = t.T("system.role_"+strings.ToLower(role)) + " (" + role + ")"
				}
				roles = append(roles, role)
			}
			rows = append(rows, []string{interfaceName(i), list(roles), strconv.Itoa(i.Rdomain), interfaceMode(i.Mode, t), configured(i, t), strings.Join(i.Live, "\n")})
		}
		w.Grid([]systemdoc.Column{{Title: t.T("systemdoc.sys.interface"), Width: 0.2, Mono: true}, {Title: t.T("systemdoc.sys.roles"), Width: 0.2},
			{Title: "rdomain", Width: 0.1}, {Title: t.T("systemdoc.sys.mode"), Width: 0.14}, {Title: t.T("systemdoc.sys.configured"), Width: 0.18, Mono: true},
			{Title: t.T("systemdoc.sys.assigned"), Width: 0.18, Mono: true}}, rows)
		w.Topic(t.T("systemdoc.sys.gateways"), "")
		rows = nil
		for _, g := range s.Gateways {
			gateway := g.Address
			if gateway == "" && slices.ContainsFunc(s.Interfaces, func(i gatectl.Interface) bool { return !g.IPv6 && i.Rdomain == g.Rdomain && i.Mode == "dhcp" }) {
				gateway = t.T("system.route_dhcp")
			}
			rows = append(rows, []string{strconv.Itoa(g.Rdomain), defaultOf(g), gateway, g.File})
		}
		for _, r := range s.Routes {
			rows = append(rows, []string{strconv.Itoa(r.Rdomain), r.Destination, r.Gateway, r.Interface})
		}
		w.Grid([]systemdoc.Column{{Title: "rdomain", Width: 0.12}, {Title: t.T("systemdoc.sys.destination"), Width: 0.3, Mono: true},
			{Title: "Gateway", Width: 0.28, Mono: true}, {Title: t.T("systemdoc.sys.source"), Width: 0.3, Mono: true}}, rows)
		if len(s.SystemDNS.Servers) > 0 {
			w.Topic(t.T("systemdoc.sys.dns_system"), "")
			w.Details([][2]string{{t.T("systemdoc.sys.dns_servers"), list(s.SystemDNS.Servers)}})
		} else if !s.SystemDNS.Error.IsZero() {
			w.Topic(t.T("systemdoc.sys.dns_system"), s.SystemDNS.Error.In(t.Language))
		}
		if len(s.DNS.Servers) > 0 {
			w.Topic(t.T("systemdoc.sys.dns"), "")
			w.Details([][2]string{{t.T("systemdoc.sys.dns_servers"), list(s.DNS.Servers)}})
		}
	})
	add(systemdoc.Access, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.sys.sources"), t.T("systemdoc.sys.sources_intro"))
		if !s.Access.Error.IsZero() {
			w.Text(s.Access.Error.In(t.Language))
			return
		}
		pairs := [][2]string{
			{t.T("systemdoc.sys.interface"), s.Access.Interface},
			{t.T("systemdoc.sys.management"), list(s.Access.Sources)},
		}
		if len(s.Access.Clients) > 0 {
			pairs = append(pairs, [2]string{t.T("systemdoc.sys.clients"), list(s.Access.Clients)},
				[2]string{t.T("systemdoc.sys.clients_address"), s.Access.ClientsAddress})
		}
		w.Details(pairs)
	})
	add(systemdoc.Hardening, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.sys.template"), t.T("systemdoc.sys.template_intro"))
		result := t.T("systemdoc.sys.template_match")
		if !s.Access.Error.IsZero() {
			result = s.Access.Error.In(t.Language)
		}
		w.Details([][2]string{{"pf.conf", result}})
	})
}

// filterState describes the state of the packet filter in words. An
// inactive filter is named as such, whatever the reason.
func filterState(f gatectl.Filter) (key string, args []any) {
	switch {
	case !f.Enabled:
		return "system.filter_off", nil
	case f.Rules == 0:
		return "system.filter_empty", nil
	}
	return "system.filter_on", []any{f.Rules}
}

func documentStatus(s *gatectl.SystemInfo, requests *module.RequestLog, t i18n.Translator, add adder) {
	none := t.T("systemdoc.none")
	add(systemdoc.Overview, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.sys.storage"), "")
		var rows [][]string
		for _, d := range s.Disks {
			rows = append(rows, []string{d.Mount, d.Size, d.Used, d.Capacity})
		}
		w.Grid([]systemdoc.Column{{Title: t.T("systemdoc.sys.mount"), Width: 0.4, Mono: true}, {Title: t.T("systemdoc.core.size"), Width: 0.2},
			{Title: t.T("systemdoc.sys.used"), Width: 0.2}, {Title: "%", Width: 0.2}}, rows)
	})
	add(systemdoc.Network, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.sys.names"), "")
		servers := none
		if len(s.NTPServers) > 0 {
			servers = strings.Join(s.NTPServers, ", ")
		}
		trusted := none
		if s.NTPTrust != "" {
			trusted = t.T("systemdoc.sys.ntp_trusted_" + s.NTPTrust)
		}
		w.Details([][2]string{
			{t.T("systemdoc.sys.hostname"), strings.Trim(s.Hostname+"."+s.Domain, ".")},
			{t.T("systemdoc.sys.zone"), s.Zone},
			{t.T("systemdoc.sys.ntp"), servers},
			{t.T("systemdoc.sys.ntp_trusted"), trusted},
			{t.T("systemdoc.sys.ntp_status"), s.NTPStatus},
		})
	})
	if s.SSH != nil {
		add(systemdoc.Access, func(w *systemdoc.Writer) {
			w.Topic(t.T("system.ssh"), "")
			w.Details([][2]string{{t.T("system.ssh_key_only"), w.YesNo(s.SSH.KeyOnly)}})
		})
	}
	add(systemdoc.Logging, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.sys.remote_log"), t.T("systemdoc.sys.remote_log_intro"))
		target := t.T("systemdoc.sys.remote_log_none")
		if s.LogHost != "" {
			target = s.LogHost + ", Port " + strconv.Itoa(s.LogPort) + ", " + strings.ToUpper(s.LogProto)
		}
		rows := [][2]string{{t.T("systemdoc.sys.log_target"), target}}
		if _, key := logState(s); key != "" {
			text := t.T(key)
			if s.LogLink != nil && !s.LogLink.Detail.IsZero() {
				text += ": " + s.LogLink.Detail.In(t.Language)
			}
			rows = append(rows, [2]string{t.T("system.log_link"), text})
		}
		if s.LogHost != "" && s.LogProto == "tls" {
			if s.LogCA == "" {
				rows = append(rows, [2]string{t.T("system.log_ca"), t.T("systemdoc.sys.log_ca_system")})
			}
			for _, c := range cert.Authorities(s.LogCA) {
				rows = append(rows, [2]string{t.T("system.log_ca"), t.T("system.log_ca_active", c.Subject, c.NotAfter.Format("2006-01-02")) + ", SHA-256 " + c.Fingerprint})
			}
		}
		if requests != nil {
			state := t.T("systemdoc.no")
			if requests.Forwarded() {
				state = t.T("systemdoc.yes")
			}
			rows = append(rows, [2]string{t.T(requests.LabelKey), state})
		}
		w.Details(rows)
	})
	if s.SNMP != nil {
		add(systemdoc.Network, func(w *systemdoc.Writer) { documentSNMP(w, t.T, s.SNMP) })
	}
	add(systemdoc.Backup, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.sys.full_backup"), t.T("systemdoc.sys.full_backup_intro"))
		last := t.T("systemdoc.sys.full_backup_none")
		if !s.Backup.Finished.IsZero() {
			last = w.DateTime(s.Backup.Finished)
			if !s.Backup.Error.IsZero() {
				last += ": " + s.Backup.Error.In(t.Language)
			}
		}
		w.Details([][2]string{{t.T("systemdoc.sys.full_backup_last"), last}})
		if s.Offsite != nil {
			documentOffsite(w, t.T, s.Offsite)
		}
	})
}

func documentUpdates(u *gatectl.UpdateState, src updateSource, t i18n.Translator, add adder) {
	none := t.T("systemdoc.none")
	add(systemdoc.Changes, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.sys.updates"), t.T("systemdoc.sys.updates_intro"))
		pairs := [][2]string{{t.T("systemdoc.sys.mirror"), none}}
		if u.Mirror != "" {
			pairs[0][1] = u.Mirror
		}
		proxy := u.Proxy.Address()
		if proxy == "" {
			proxy = none
		}
		search, releases := t.T("systemdoc.sys.online_off"), none
		if src.Online {
			search = t.T("system.update_interval_" + src.Interval)
			if src.URL != "" {
				releases = src.URL
			}
		}
		pairs = append(pairs, [2]string{t.T("system.update_proxy"), proxy}, [2]string{t.T("systemdoc.sys.search"), search},
			[2]string{t.T("system.update_url"), releases})
		if run := u.Run; run != nil {
			text := w.DateTime(run.Started) + ", " + run.Summary.In(t.Language) + ", " + t.T("systemdoc.sys.run_"+run.State)
			if !run.Error.IsZero() {
				text += ": " + run.Error.In(t.Language)
			}
			pairs = append(pairs, [2]string{t.T("systemdoc.sys.last_run"), text})
		} else {
			pairs = append(pairs, [2]string{t.T("systemdoc.sys.last_run"), none})
		}
		if u.Restore != nil {
			pairs = append(pairs, [2]string{t.T("systemdoc.sys.restore"), u.Restore.Product + " " + u.Restore.Version + ", " + w.DateTime(u.Restore.Saved)})
		}
		if l := u.Latest; l != nil && !l.Checked.IsZero() {
			pairs = append(pairs, [2]string{t.T("systemdoc.sys.available"), t.T("systemdoc.sys.available_text", w.DateTime(l.Checked), l.Patches, l.Packages)})
		}
		w.Details(pairs)
	})
}

// interfaceName is the name of an interface with its MAC address and what it
// is on: the network cards of a link aggregation, the interface of a VLAN.
func interfaceName(i gatectl.Interface) string {
	text := strings.TrimSpace(i.Name + "\n" + i.MAC)
	switch {
	case i.Parent != "":
		text += "\n> " + i.Parent
	case len(i.Ports) > 0:
		text += "\nLACP: " + strings.Join(i.Ports, " ")
	case i.Bundle != "":
		text += "\n> " + i.Bundle
	}
	return text
}

// configured is the address of a card and the one it shares with the partner.
func configured(i gatectl.Interface, t i18n.Translator) string {
	text := strings.TrimSpace(i.Address + "\n" + i.Address6)
	if shared := sharedAddresses(i); shared != "" {
		text += "\n" + t.T("pair.shared_address", shared)
	}
	return text
}
