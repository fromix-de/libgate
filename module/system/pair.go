package system

import (
	"net/http"
	"strings"
	"time"

	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/pairstate"
	"github.com/fromix-de/libgate/systemdoc"
)

// The page of the pair shows what gatectl reports. The pair is changed on
// the console: joining and leaving hand over the whole configuration.

const pairPath = base + "pair"

type pairView struct {
	Status   *pairstate.Status
	Fine     bool // paired and without a problem; the banner names problems
	Facts    [][2]string
	Commands [][2]string // purpose and command
}

// pairCommands are the commands the page names, in the order of their use.
var pairCommands = [][2]string{
	{"pair.command.add", "gatectl ha add"}, {"pair.command.share", "gatectl ha share"},
	{"pair.command.show", "gatectl show ha"}, {"pair.command.resolve", "gatectl ha resolve local | partner"},
	{"pair.command.master", "gatectl ha master HOST"},
	{"pair.command.prefer", "gatectl ha prefer HOST | none"}, {"pair.command.leave", "gatectl ha leave"},
}

func (p *page) pairStatus() *pairstate.Status {
	if p.env.Pair == nil {
		return nil
	}
	return p.env.Pair()
}

func (p *page) showPair(w http.ResponseWriter, r *http.Request) {
	t := p.env.Pages.Translator(r)
	v := pairView{Status: p.pairStatus()}
	v.Fine = v.Status != nil && v.Status.Paired && len(v.Status.Problems(time.Now())) == 0
	location := p.env.Pages.Location()
	v.Facts = pairFacts(v.Status, t, func(at time.Time) string { return at.In(location).Format("2006-01-02 15:04") })
	for _, c := range pairCommands {
		v.Commands = append(v.Commands, [2]string{t.T(c[0]), c[1]})
	}
	p.env.Pages.RenderPage(w, r, "pair.title", pairTmpl, v)
}

// pairRole names the role of this node.
func pairRole(s *pairstate.Status) string {
	switch {
	case !s.Paired:
		return "pair.role_open"
	case len(s.Shared) == 0:
		return "pair.role_none"
	case s.Active:
		return "pair.role_active"
	}
	return "pair.role_passive"
}

// pairFacts lists the state of the pair for the page and the documentation.
func pairFacts(s *pairstate.Status, t i18n.Translator, at func(time.Time) string) [][2]string {
	if s == nil {
		return nil
	}
	when := func(v time.Time) string {
		if v.IsZero() {
			return t.T("pair.never")
		}
		return at(v)
	}
	role := t.T(pairRole(s))
	if len(s.Shared) > 0 && !s.Since.IsZero() {
		role += " " + t.T("pair.since", at(s.Since))
	}
	partner := s.Partner
	if s.Management != "" {
		partner += " (" + s.Management + ")"
	}
	shared := strings.Join(s.Shared, ", ")
	if shared == "" {
		shared = t.T("pair.shared_none")
	}
	preferred := s.Preferred
	if preferred == "" {
		preferred = t.T("pair.preferred_none")
	} else if s.Stay {
		preferred = t.T("pair.preferred_stay", preferred)
	}
	return [][2]string{
		{t.T("pair.role"), role}, {t.T("pair.partner"), partner}, {t.T("pair.shared"), shared}, {t.T("pair.preferred"), preferred},
		{t.T("pair.contact"), when(s.Contact)}, {t.T("pair.synced"), when(s.Synced)},
	}
}

// pairTile shows the pair on the overviews; a problem counts as a task.
func (p *page) pairTile(now time.Time) *module.Tile {
	s := p.pairStatus()
	if s == nil {
		return nil
	}
	tile := &module.Tile{Path: pairPath, TitleKey: "pair.title",
		Lines: []string{s.Partner}, Texts: []module.Text{{Key: pairRole(s)}}}
	if len(s.Problems(now)) > 0 {
		tile.Status, tile.StatusKey = "warn", "pair.tile_problem"
	}
	return tile
}

// documentPair describes the pair in the system documentation.
func documentPair(s *pairstate.Status, t i18n.Translator, location *time.Location, add adder) {
	add(systemdoc.Network, func(w *systemdoc.Writer) {
		w.Topic(t.T("pair.title"), t.T("pair.document"))
		w.Details(pairFacts(s, t, w.DateTime))
		for _, problem := range s.Problems(time.Now()) {
			w.Text(problem.Text(t, location))
		}
	})
}

var pairTmpl = pageTemplate(`{{with .Data}}
<section class="card">
<div class="section-head"><h2>{{$.L.T "pair.state"}}</h2><p class="hint">{{$.L.T "pair.hint"}}</p></div>
{{if .Status}}
<dl class="facts">{{range .Facts}}<dt>{{index . 0}}</dt><dd>{{index . 1}}</dd>{{end}}</dl>
{{if .Fine}}<p><span class="badge ok">{{$.L.T "pair.fine"}}</span></p>{{end}}
{{with .Status.Error}}<p class="hint mono">{{.}}</p>{{end}}
{{else}}<p>{{$.L.T "pair.none"}}</p>{{end}}
</section>
<section class="card">
<div class="section-head"><h2>{{$.L.T "pair.commands"}}</h2><p class="hint">{{$.L.T "pair.commands_hint"}}</p></div>
<dl class="facts">{{range .Commands}}<dt>{{index . 0}}</dt><dd class="mono">{{index . 1}}</dd>{{end}}</dl>
</section>
{{end}}`)
