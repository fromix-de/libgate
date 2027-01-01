package system

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/webui"
)

// tasks names what the services of the appliance do (system.task_*).
var tasks = []string{"cron", "dhcpleased", "ntpd", "patchgate", "pflogd", "resolvd", "slaacd", "smtpd", "snmpd", "sndiod", "squid", "sshd", "sysloggate", "sysloggate_ng", "syslogd", "unbound"}

// instance is the number of an instance such as unbound_1.
var instance = regexp.MustCompile(`_\d+$`)

// pseudo are interfaces without a network behind them.
var pseudo = regexp.MustCompile(`^(lo|enc|pflog|pflow|pfsync)\d+$`)

// statusTables describes the tables of the page of the state: services
// first, because a stopped one needs attention.
func statusTables(p webui.Page, s *gatectl.SystemInfo) []tableSection {
	t := p.L.T
	tables := []tableSection{serviceTable(t, s), usageTable(t, s)}
	if links := linkTable(t, s); len(links.Table.Rows) > 0 {
		tables = append(tables, links)
	}
	return tables
}

func serviceTable(t func(string, ...any) string, s *gatectl.SystemInfo) tableSection {
	table := webui.EditTable{ID: "services", Columns: []webui.EditColumn{{Label: t("system.service"), Width: 25}, {Label: t("system.task"), Width: 30}, {Label: t("system.service_state"), Width: 30}}}
	if f := s.Filter; f != nil {
		key, args := filterState(*f)
		state := webui.EditCell{Mark: "on", Text: t(key, args...)}
		if !f.Active() {
			state = webui.EditCell{Mark: "bad", Empty: t(key, args...)}
		}
		table.Rows = append(table.Rows, webui.EditRow{Cells: []webui.EditCell{{Text: "pf", Mono: true}, {Text: t("system.filter")}, state}})
	}
	services := slices.Clone(s.Services)
	slices.SortStableFunc(services, func(a, b gatectl.Service) int {
		switch {
		case a.Running == b.Running:
			return 0
		case b.Running:
			return -1
		}
		return 1
	})
	running := 0
	for _, service := range services {
		state := webui.EditCell{Mark: "bad", Empty: t("system.stopped")}
		if service.Running {
			running++
			state = webui.EditCell{Mark: "on", Text: t("system.running")}
		}
		row := webui.EditRow{Cells: []webui.EditCell{{Text: service.Name, Mono: true}, {Text: task(t, service.Name)}, state}}
		if service.Restart {
			row.Do = &webui.EditAction{Path: base + "services/restart", Verb: t("system.restart"), Question: t("system.restart_question", service.Name),
				Hidden: []webui.EditValue{{Name: "service", Value: service.Name}}}
		}
		table.Rows = append(table.Rows, row)
	}
	if len(s.Switches) > 0 {
		table.Rows = append(table.Rows, webui.EditRow{Muted: true, Cells: []webui.EditCell{{Text: strings.Join(s.Switches, ", "), Mono: true},
			{Text: t("system.task_switch")}, {Mark: "on", Text: t("system.switched_on")}}})
	}
	section := tableSection{Heading: t("system.services"), Text: t("system.services_hint"), Table: table}
	if len(services) > 0 {
		section.Badge, section.State = t("system.services_running", running, len(services)), "ok"
		if running < len(services) {
			section.State = "warn"
		}
	}
	return section
}

func task(t func(string, ...any) string, service string) string {
	if name := instance.ReplaceAllString(service, ""); slices.Contains(tasks, name) {
		return t("system.task_" + name)
	}
	return ""
}

func usageTable(t func(string, ...any) string, s *gatectl.SystemInfo) tableSection {
	table := webui.EditTable{ID: "usage", Columns: []webui.EditColumn{{Label: t("system.storage"), Width: 25}, {Label: t("system.size"), Width: 15}, {Label: t("system.used"), Width: 30}, {Label: t("system.capacity"), Width: 30}}}
	add := func(name webui.EditCell, size, used, detail, level string) {
		table.Rows = append(table.Rows, webui.EditRow{Cells: []webui.EditCell{name, {Text: size}, {Text: used, Detail: detail}, {Level: level}}})
	}
	if m := s.RAM; m != nil {
		add(webui.EditCell{Text: t("system.memory")}, m.Size, m.Active, t("system.memory_detail", m.Free, m.Cache), m.Capacity)
	}
	if d := s.Paging; d != nil {
		add(webui.EditCell{Text: t("system.swap")}, d.Size, d.Used, "", d.Capacity)
	}
	for _, d := range s.Disks {
		add(webui.EditCell{Text: d.Mount, Mono: true}, d.Size, d.Used, "", d.Capacity)
	}
	return tableSection{Heading: t("system.usage"), Text: t("system.usage_hint"), Table: table}
}

func linkTable(t func(string, ...any) string, s *gatectl.SystemInfo) tableSection {
	table := webui.EditTable{ID: "links", Columns: []webui.EditColumn{{Label: t("system.interface"), Width: 25}, {Label: t("system.addresses"), Width: 40}, {Label: "MTU"}}}
	for _, l := range s.Links {
		if !pseudo.MatchString(l.Name) {
			table.Rows = append(table.Rows, webui.EditRow{Muted: len(l.Addresses) == 0, Cells: []webui.EditCell{{Text: l.Name, Mono: true}, {Text: strings.Join(l.Addresses, ", "), Mono: true}, {Text: fmt.Sprint(l.MTU)}}})
		}
	}
	return tableSection{Heading: t("system.interfaces"), Text: t("system.links_hint"), Table: table}
}

// uptime is the time since the boot in its two largest units.
func uptime(s *gatectl.SystemInfo) string {
	d := s.Time.Sub(s.Booted).Truncate(time.Minute)
	if s.Booted.IsZero() || d < 0 {
		return ""
	}
	days, hours, minutes := int(d.Hours())/24, int(d.Hours())%24, int(d.Minutes())%60
	if days > 0 {
		return fmt.Sprintf("%d d %d h", days, hours)
	}
	return fmt.Sprintf("%d h %d min", hours, minutes)
}

// clockState tells whether the clock follows a time server; ntpctl reports
// "clock synced" or "clock unsynced".
func clockState(s *gatectl.SystemInfo) (status, key string) {
	switch {
	case len(s.NTPServers) == 0:
		return "warn", "system.tile_no_ntp"
	case strings.Contains(s.NTPStatus, "unsynced"):
		return "warn", "system.tile_unsynced"
	case strings.Contains(s.NTPStatus, "synced"):
		return "ok", "system.tile_synced"
	}
	return "", ""
}
