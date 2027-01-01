package webui

import (
	"bytes"
	"html/template"
	"slices"
)

// zoneGroups are the time zones offered for selection, by their names in the
// IANA database.
var zoneGroups = []struct {
	Key   string
	Zones []string
}{
	{"zone.group_near", []string{"Europe/Berlin", "Europe/Vienna", "Europe/Zurich", "Europe/Luxembourg", "Europe/Brussels", "Europe/Amsterdam",
		"Europe/Paris", "Europe/Copenhagen", "Europe/Prague", "Europe/Warsaw"}},
	{"zone.group_europe", []string{"Europe/Athens", "Europe/Belgrade", "Europe/Bratislava", "Europe/Bucharest", "Europe/Budapest", "Europe/Chisinau",
		"Europe/Dublin", "Europe/Helsinki", "Europe/Istanbul", "Europe/Kyiv", "Europe/Lisbon", "Europe/Ljubljana", "Europe/London", "Europe/Madrid",
		"Europe/Malta", "Europe/Oslo", "Europe/Riga", "Europe/Rome", "Europe/Sarajevo", "Europe/Sofia", "Europe/Stockholm", "Europe/Tallinn",
		"Europe/Vilnius", "Europe/Zagreb", "Atlantic/Reykjavik", "Asia/Nicosia"}},
	{"zone.group_world", []string{"Africa/Cairo", "Africa/Johannesburg", "Africa/Lagos", "Africa/Nairobi", "America/Anchorage", "America/Argentina/Buenos_Aires",
		"America/Bogota", "America/Chicago", "America/Denver", "America/Los_Angeles", "America/Mexico_City", "America/New_York", "America/Sao_Paulo",
		"America/Toronto", "Asia/Bangkok", "Asia/Dubai", "Asia/Hong_Kong", "Asia/Jakarta", "Asia/Jerusalem", "Asia/Karachi", "Asia/Kolkata",
		"Asia/Riyadh", "Asia/Seoul", "Asia/Shanghai", "Asia/Singapore", "Asia/Tashkent", "Asia/Tbilisi", "Asia/Tokyo", "Australia/Perth",
		"Australia/Sydney", "Pacific/Auckland", "Pacific/Honolulu"}},
}

var zoneSelect = template.Must(template.New("zones").Parse(`<select id="{{.Name}}" name="{{.Name}}">
{{- if .Other}}<option selected>{{.Current}}</option>{{end}}
{{- if .Local}}<option value="Local"{{if eq .Current "Local"}} selected{{end}}>{{.L.T "settings.timezone_local"}}</option>{{end}}
<option{{if eq .Current "UTC"}} selected{{end}}>UTC</option>
{{- range .Groups}}<optgroup label="{{$.L.T .Key}}">{{range .Zones}}<option{{if eq . $.Current}} selected{{end}}>{{.}}</option>{{end}}</optgroup>{{end}}</select>`))

// ZoneSelect renders the selection of a time zone. A current zone that is
// not in the list, for example one chosen in the installer, stays selected.
// local offers the zone of the system as well.
func (p Page) ZoneSelect(name, current string, local bool) (template.HTML, error) {
	known := current == "UTC" || local && current == "Local"
	for _, g := range zoneGroups {
		known = known || slices.Contains(g.Zones, current)
	}
	var out bytes.Buffer
	err := zoneSelect.Execute(&out, map[string]any{"Name": name, "Current": current, "Local": local, "Other": !known, "Groups": zoneGroups, "L": p.L})
	return template.HTML(out.String()), err // escaped by html/template
}
