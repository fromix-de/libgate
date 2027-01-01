package webui

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/fromix-de/libgate/store"
)

// The settings pages share a frame: a menu on the left with groups that
// unfold, the draft bar and the review of the draft. Pages of the core, of the product and of modules get the frame
// when they belong to the settings (settingsLocation).

// Groups of the settings menu, by what somebody wants to do. Pages of the
// core, of the product and of the modules share them.
const (
	SettingsGroupNetwork       = "network"
	SettingsGroupSecurity      = "security"
	SettingsGroupUsers         = "users"
	SettingsGroupNotifications = "notifications"
	SettingsGroupWork          = "work"      // approvals and display: the daily work
	SettingsGroupOperation     = "operation" // state, updates, backup, maintenance

	settingsGroupTop = "" // without a heading, always visible
)

// SettingsLink is one entry of the settings menu.
type SettingsLink struct {
	Group    string
	Rank     int    // order in the group
	Path     string // with query for the tabs of the settings page
	LabelKey string
	Active   bool
	Drafted  bool   // the draft has entries saved on this page
	Count    int    // changes waiting on the page of the changes
	Search   string // words the search of the menu finds the entry by
	// Edit is the right the forms of the page need.
	Edit store.Right
}

// SettingsGroup is a block of the settings menu. With a title it unfolds;
// the group of the page shown is open.
type SettingsGroup struct {
	Name     string
	LabelKey string
	Links    []SettingsLink
	Open     bool
	Drafted  bool // the draft has entries saved on pages of the group
}

// linksContext is the data of the template "settingslinks".
type linksContext struct {
	Page  Page
	Links []SettingsLink
}

// SettingsFrame is the data of the frame of a settings page.
type SettingsFrame struct {
	Changes       SettingsLink // the page of the changes, apart from the groups
	Groups        []SettingsGroup
	Draft         []draftView
	Own           int    // entries of the draft the user may activate
	DraftJSON     string // entries for app.js: path, key and values
	NeedsPassword bool
	Authors       string
	Error         string
	Waiting       time.Time // deadline of a change to confirm, zero for none
	OnChanges     bool      // the page of the changes itself
	ReadOnly      bool      // the user may not change what the page shows
	Confirms      bool      // the user may confirm or take back changes of the system
}

// DraftOf lists the drafted form of path and key, if there is one.
func (f *SettingsFrame) DraftOf(path, key string) []draftView {
	if f == nil {
		return nil
	}
	for _, v := range f.Draft {
		if v.Path == path && v.Key == key {
			return []draftView{v}
		}
	}
	return nil
}

func (r *Renderer) addSettingsLinks(links []SettingsLink) {
	r.navMu.Lock()
	defer r.navMu.Unlock()
	r.settingsLinks = append(r.settingsLinks, links...)
}

// settingsLocation returns the address of the settings page a request shows,
// "" for a page outside the settings. A form is answered at its own path,
// for example /modules/system/confirm; what it shows is the page of the
// menu with the same title or, for the core, of the tab in data.
func (r *Renderer) settingsLocation(req *http.Request, titleKey string, data any) string {
	path := req.URL.Path
	if page, ok := data.(settingsPage); ok {
		return settingsPath(page.Tab)
	}
	switch {
	case path == "/settings/activate", titleKey == changesTitle:
		return changesPath
	case path == documentationPath, path == "/settings/"+TabDocumentation:
		return documentationPath
	case pathWithin(path, usersPath), path == "/settings/"+formPasswords:
		return usersPath
	case pathWithin(path, "/settings"):
		return path
	}
	r.navMu.RLock()
	defer r.navMu.RUnlock()
	found := ""
	for _, l := range r.settingsLinks {
		if l.Path == path {
			return path
		}
		if module := modulePath(l.Path); module != "" && strings.HasPrefix(path, module) && (found == "" || l.LabelKey == titleKey) {
			found = l.Path
		}
	}
	return found
}

// modulePath returns /modules/<name>/ of a module page, "" for others.
func modulePath(path string) string {
	parts := strings.SplitN(path, "/", 4)
	if len(parts) < 4 || parts[1] != "modules" {
		return ""
	}
	return "/modules/" + parts[2] + "/"
}

// SettingsPlace is the place of a page in the settings menu.
type SettingsPlace struct {
	Group string
	Rank  int // order in the group
}

// tabPlaces are the places of the tabs of the core. A product gives those of
// its own tabs in Product.TabPlaces.
var tabPlaces = map[string]SettingsPlace{
	TabWeb:           {SettingsGroupSecurity, 30},
	TabDirectory:     {SettingsGroupUsers, 20},
	TabNotifications: {SettingsGroupNotifications, 10},
	TabAnomalies:     {SettingsGroupNotifications, 20},
	TabApprovals:     {SettingsGroupWork, 10},
	TabDisplay:       {SettingsGroupWork, 20},
	TabBackup:        {SettingsGroupOperation, 30},
	TabRetention:     {SettingsGroupOperation, 50},
	// The file view lists config.yaml and the settings file: an expert view.
	TabFile: {SettingsGroupOperation, 90},
}

// tabRight returns the right to change a tab of the settings: those of the
// product and of the daily work belong to the rules. Who maps the groups of
// a directory to roles gives out rights.
func (r *Renderer) tabRight(tab string) store.Right {
	if _, own := r.product.TabPlaces[tab]; own {
		return store.RightRules
	}
	switch tab {
	case TabApprovals, TabAnomalies:
		return store.RightRules
	case TabDirectory:
		return store.RightAdmin
	}
	return store.RightSystem
}

// usersPath is the page of the users of the web interface.
const usersPath = "/users"

// settingsGroups returns the empty groups of the menu in their order.
func (r *Renderer) settingsGroups() []SettingsGroup {
	groups := []SettingsGroup{{Name: settingsGroupTop}}
	for _, name := range []string{SettingsGroupNetwork, SettingsGroupSecurity, SettingsGroupUsers,
		SettingsGroupNotifications, SettingsGroupWork, SettingsGroupOperation} {
		groups = append(groups, SettingsGroup{Name: name, LabelKey: "settings.group." + name})
	}
	return groups
}

// groupIndex finds a group by its name. A page of an unknown group stands
// in the last one, so that it never disappears.
func groupIndex(groups []SettingsGroup, name string) int {
	if i := slices.IndexFunc(groups, func(g SettingsGroup) bool { return g.Name == name }); i >= 0 {
		return i
	}
	return len(groups) - 1
}

// settingsMenu builds the menu with the page location marked: the page of
// the changes, which stands apart, and the groups. Without the modules of
// gateOS the groups have fewer entries.
func (r *Renderer) settingsMenu(req *http.Request, location string) (SettingsLink, []SettingsGroup) {
	links := []SettingsLink{{Group: settingsGroupTop, Rank: 10, Path: "/settings", LabelKey: "settings.overview"},
		{Group: SettingsGroupUsers, Rank: 10, Path: usersPath, LabelKey: "nav.users", Edit: store.RightSystem},
		{Group: SettingsGroupOperation, Rank: 80, Path: documentationPath, LabelKey: "nav.documentation", Edit: store.RightAudit}}
	for _, t := range r.product.SettingsTabs {
		place, ok := r.product.TabPlaces[t]
		if !ok {
			place = tabPlaces[t]
		}
		links = append(links, SettingsLink{Group: place.Group, Rank: place.Rank, Path: settingsPath(t), LabelKey: "settings.tab." + t, Edit: r.tabRight(t)})
	}
	r.navMu.RLock()
	links = append(links, r.settingsLinks...)
	r.navMu.RUnlock()
	slices.SortStableFunc(links, func(a, b SettingsLink) int { return a.Rank - b.Rank })

	// The search finds an entry by its title and by the words of
	// "<title key>.search", e.g. DNS and IP for "Network".
	tr := r.Translator(req)
	complete := func(link SettingsLink) SettingsLink {
		link.Active = link.Path == location
		link.Search = tr.T(link.LabelKey)
		if words := tr.T(link.LabelKey + ".search"); words != link.LabelKey+".search" {
			link.Search += " " + words
		}
		return link
	}
	groups := r.settingsGroups()
	for _, link := range links {
		i := groupIndex(groups, link.Group)
		link = complete(link)
		groups[i].Links = append(groups[i].Links, link)
		groups[i].Open = groups[i].Open || link.Active
	}
	groups = slices.DeleteFunc(groups, func(g SettingsGroup) bool { return len(g.Links) == 0 })
	return complete(SettingsLink{Path: changesPath, LabelKey: changesTitle}), groups
}

// settingsFrame builds the frame of the settings page location.
func (s *Server) settingsFrame(req *http.Request, location string) *SettingsFrame {
	user := CurrentUser(req)
	frame := &SettingsFrame{Waiting: s.waiting(), OnChanges: location == changesPath, Confirms: user.MayManageSystem()}
	frame.Changes, frame.Groups = s.Renderer.settingsMenu(req, location)
	for _, group := range frame.Groups {
		for _, link := range group.Links {
			frame.ReadOnly = frame.ReadOnly || link.Active && !user.May(link.Edit)
		}
	}
	views, err := s.draftViews(req)
	if err != nil {
		s.Logger.Error("reading the settings draft failed", "error", err)
		frame.Error = err.Error()
		return frame
	}
	frame.Draft = views
	for g := range frame.Groups {
		for l := range frame.Groups[g].Links {
			link := &frame.Groups[g].Links[l]
			// The overview has no fields of its own.
			link.Drafted = link.Path != "/settings" && slices.ContainsFunc(views, func(v draftView) bool { return v.Page == link.Path })
			frame.Groups[g].Drafted = frame.Groups[g].Drafted || link.Drafted
		}
	}
	type entry struct {
		Path   string              `json:"path"`
		Key    string              `json:"key"`
		Values map[string][]string `json:"values"`
		// The names only: the page must not contain the secrets.
		Secrets []string `json:"secrets,omitempty"`
	}
	var entries []entry
	var authors []string
	for _, v := range views {
		entries = append(entries, entry{v.Path, v.Key, v.Values, v.Secrets})
		if v.Own {
			frame.Own++
			frame.NeedsPassword = frame.NeedsPassword || v.Reauth
		}
		if !slices.Contains(authors, v.Author) {
			authors = append(authors, v.Author)
		}
	}
	if frame.Changes.Count = frame.Own; frame.Confirms && !frame.Waiting.IsZero() {
		frame.Changes.Count++
	}
	data, _ := json.Marshal(entries)
	frame.DraftJSON = string(data)
	frame.Authors = strings.Join(authors, ", ")
	return frame
}
