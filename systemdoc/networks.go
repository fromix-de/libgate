package systemdoc

import (
	"strings"

	"github.com/fromix-de/libgate/store"
)

// Networks writes the approved networks; nothing when there are none. groups
// are the names of the groups.
func (w *Writer) Networks(networks []store.Network, groups map[int64]string) {
	if len(networks) == 0 {
		return
	}
	w.Topic(w.T.T("networks.report"), w.T.T("networks.intro"))
	var rows [][]string
	for _, n := range networks {
		var names, excluded []string
		for _, id := range n.GroupIDs {
			names = append(names, groups[id])
		}
		for _, address := range n.Excluded {
			excluded = append(excluded, address.String())
		}
		valid := w.T.T("ttl.permanent")
		if !n.Permanent() {
			valid = w.DateTime(n.ExpiresAt)
		}
		rows = append(rows, []string{n.Prefix.String(), n.Name, strings.Join(names, ", "), strings.Join(excluded, "\n"), valid,
			w.DateTime(n.CreatedAt) + " " + n.CreatedBy})
	}
	w.Grid([]Column{{Title: w.T.T("networks.network"), Width: 0.18, Mono: true}, {Title: w.T.T("networks.name"), Width: 0.17},
		{Title: w.T.T("networks.groups"), Width: 0.17}, {Title: w.T.T("networks.excluded"), Width: 0.18, Mono: true},
		{Title: w.T.T("networks.valid"), Width: 0.14}, {Title: w.T.T("networks.approved"), Width: 0.16}}, rows)
}
