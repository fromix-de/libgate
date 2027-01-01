package webui

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fromix-de/libgate/activate"
	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/store"
)

var flashKeyPattern = regexp.MustCompile(`^[a-z_]{1,40}$`)

// The first and the last section of the side menu are the same for every
// product.
var (
	NavStart = NavSection{Items: []NavItem{
		{Path: "/", LabelKey: "nav.overview"},
		{Path: "/log", LabelKey: "nav.log", Also: []string{"/approve", "/ignored"}},
	}}
	NavSystem = NavSection{LabelKey: "nav.section.system", Items: []NavItem{
		// Users and the system settings of gateOS are pages of the settings.
		{Path: "/settings", LabelKey: "nav.settings", Right: store.RightSettings, Also: []string{usersPath, "/documentation", "/modules/system"}},
		// The commissioning shows only while one of its steps is open.
		{Path: setupPath, LabelKey: "setup.title", Right: store.RightSettings, OnlyWithBadge: true, SearchKey: "setup.search"},
	}}
)

// NavItem is one entry of the main navigation.
type NavItem struct {
	Path     string
	LabelKey string
	Active   bool
	// Also marks the entry active on other paths, Except inactive below one
	// of its own.
	Also   []string
	Except []string
	// Right hides the entry from users without it.
	Right store.Right
	// OnlyWithBadge hides the entry from the menu while nothing waits on
	// its page; the search of the interface still finds it.
	OnlyWithBadge bool
	// SearchKey names further words the search of the interface finds the
	// entry by.
	SearchKey string
	// Badge is what waits on the page, filled per request.
	Badge NavBadge
}

// NavBadge counts what waits on a page of the side menu. Level is "act"
// for decisions, "soon" for things that run out or wait for activation and
// "info" for plain counts.
type NavBadge struct {
	Count int
	Level string
}

// JumpSearch is a page that searches for a text given as parameter q.
type JumpSearch struct {
	Path     string
	LabelKey string // with %s for the text
}

// JumpLink is an entry of the search of the whole interface: a page of the
// side menu or of the settings with the words it is found by.
type JumpLink struct {
	Path   string
	Label  string
	Group  string
	Search string
}

// NavSection is a titled block of the side menu. The first section has no
// title.
type NavSection struct {
	LabelKey string
	Items    []NavItem
}

// Flash is a one-time message shown after a redirect.
type Flash struct {
	Error bool
	Text  string
}

// Page is the data passed to every template.
type Page struct {
	TitleKey  string
	L         i18n.Translator
	User      store.User
	CSRF      string
	Product   config.Product
	Branding  Branding
	HasLogo   bool
	Nav       []NavSection
	Theme     string // "", "light" or "dark"
	Status    activate.Status
	Flash     *Flash
	Languages []string
	Path      string
	Data      any
	Content   template.HTML // pre-rendered, auto-escaped module content
	Version   string        // version of the running program
	// Pair is the banner of a node that belongs to a pair.
	Pair *PairBanner
	// Settings is the frame of a settings page, nil on other pages.
	Settings *SettingsFrame
	// Jump lists the pages the search of the interface finds, Searches the
	// pages it hands its text to.
	Jump     []JumpLink
	Searches []JumpSearch
	// templates are those of the page, for the rows of its tables.
	templates *template.Template
}

// Renderer executes templates inside the common layout.
type Renderer struct {
	product   Product
	pages     map[string]*template.Template
	catalog   *i18n.Catalog
	settings  settings.Store
	hasLogo   bool
	version   string
	status    func() activate.Status
	logger    *slog.Logger
	navMu     sync.RWMutex
	moduleNav []NavItem
	// settingsLinks are the module pages of the settings menu.
	settingsLinks []SettingsLink
	// frame builds the frame of settings pages; set by the server.
	frame func(*http.Request, string) *SettingsFrame
	// badges counts what waits on the pages of the side menu; set by the
	// server.
	badges func(*http.Request) map[string]NavBadge
	// pair builds the banner of a pair; set by the server.
	pair func(i18n.Translator) *PairBanner
	// changes shows the page of the changes; set by the server.
	changes func(http.ResponseWriter, *http.Request, module.Outcome)
}

// RendererSettings configures a Renderer.
type RendererSettings struct {
	Product Product
	// Settings supplies product name, footer, default language and time
	// zone, which can change at runtime.
	Settings settings.Store
	// HasLogo tells whether a logo is configured.
	HasLogo bool
	// Version is the version of the running program.
	Version string
	// Status returns the outcome of the last activation of the generated
	// configuration; every page shows its error.
	Status func() activate.Status
}

// theme returns the validated colour scheme of the request: "light",
// "dark" or "" to follow the system setting.
func (r *Renderer) theme(req *http.Request) string {
	cookie, err := req.Cookie(r.product.Branding.ThemeCookie)
	if err != nil {
		return ""
	}
	switch cookie.Value {
	case "light", "dark":
		return cookie.Value
	}
	return ""
}

// NewRenderer parses all templates.
func NewRenderer(options RendererSettings, catalog *i18n.Catalog, logger *slog.Logger) (*Renderer, error) {
	renderer := &Renderer{
		product:  options.Product,
		pages:    map[string]*template.Template{},
		catalog:  catalog,
		settings: options.Settings,
		hasLogo:  options.HasLogo,
		version:  options.Version,
		status:   options.Status,
		logger:   logger,
	}
	core, coreErr := fs.Sub(templateFiles, "templates")
	product, productErr := fs.Sub(options.Product.Files, "templates")
	if err := errors.Join(coreErr, productErr); err != nil {
		return nil, fmt.Errorf("open templates: %w", err)
	}
	for _, files := range []fs.FS{core, product} {
		if err := renderer.parsePages(files, core, product); err != nil {
			return nil, err
		}
	}
	return renderer, nil
}

// parsePages parses the pages (page_<name>.html) of files. Each page is
// combined with the shared templates of the core and the product; those of
// the product come last, so that they fill the blocks of the core.
func (r *Renderer) parsePages(files, core, product fs.FS) error {
	names, err := fs.Glob(files, "page_*.html")
	if err != nil {
		return fmt.Errorf("list templates: %w", err)
	}
	for _, name := range names {
		page := template.New("").Funcs(r.funcs()).Funcs(r.product.Funcs)
		if err := errors.Join(parseShared(page, core), parseFile(page, files, name), parseShared(page, product)); err != nil {
			return fmt.Errorf("parse %s: %w", name, err)
		}
		key := strings.TrimSuffix(strings.TrimPrefix(name, "page_"), ".html")
		if _, exists := r.pages[key]; exists {
			return fmt.Errorf("page %s exists in the core and the product", key)
		}
		r.pages[key] = page
	}
	return nil
}

// parseShared parses all templates of files that are not pages.
func parseShared(page *template.Template, files fs.FS) error {
	names, err := fs.Glob(files, "*.html")
	if err != nil {
		return err
	}
	for _, name := range names {
		if strings.HasPrefix(name, "page_") {
			continue
		}
		if err := parseFile(page, files, name); err != nil {
			return err
		}
	}
	return nil
}

func parseFile(page *template.Template, files fs.FS, name string) error {
	_, err := page.ParseFS(files, name)
	return err
}

// AddModuleNav adds navigation entries of modules. It must be called before
// the server starts.
func (r *Renderer) AddModuleNav(items []NavItem) {
	r.navMu.Lock()
	defer r.navMu.Unlock()
	r.moduleNav = append(r.moduleNav, items...)
}

// explained is a short text and its explanation, "" for none.
type explained struct{ Text, Info string }

func (r *Renderer) funcs() template.FuncMap {
	return template.FuncMap{
		"datetime": r.DateTime,
		// minute and clock split datetime for the live log: the minute
		// heads a group of rows, the clock time stands in the row.
		"minute":   func(t time.Time) string { return t.In(r.Location()).Format("2006-01-02 15:04") },
		"clock":    func(t time.Time) string { return t.In(r.Location()).Format("15:04:05") },
		"duration": formatDuration,
		// explainctx is the data of the template "explained".
		"explainctx": func(text, info string) explained { return explained{Text: text, Info: info} },
		"langname":   languageName,
		"hostwrap":   hostWithBreaks,
		"count":      formatCount,
		"percent":    formatPercent,
		"svgnum": func(value float64) string {
			return strconv.FormatFloat(value, 'f', 2, 64)
		},
		"valuectx": func(page Page, value any) ValueContext { return ValueContext{Page: page, Value: value} },
		"setupctx": func(page Page, step SetupStep) setupContext { return setupContext{Page: page, Step: step} },
		"heroctx": func(page Page, state, title, text string) heroContext {
			return heroContext{Page: page, State: state, Title: title, Text: text}
		},
		"linksctx": func(page Page, links []SettingsLink) linksContext {
			return linksContext{Page: page, Links: links}
		},
		"listctx": func(page Page, list TopList) listContext {
			return listContext{Page: page, List: list}
		},
		"anomalyctx": func(page Page, host AnomalyHost) anomalyContext {
			return anomalyContext{Page: page, Host: host}
		},
		"reactionlist": func(page Page, reactions []store.AnomalyReaction, withHost bool, returnTo string) ReactionList {
			return ReactionList{Page: page, Reactions: reactions, WithHost: withHost, ReturnTo: returnTo}
		},
		"int64": func(n int) int64 { return int64(n) },
		// kilobytes rounds a file size up to whole kilobytes (1024 bytes).
		"kilobytes": func(size int64) int64 { return (size + 1023) / 1024 },
		"seriesctx": func(page Page, chart SeriesChart, class, labelKey string) seriesContext {
			return seriesContext{Page: page, Chart: chart, Class: class, LabelKey: labelKey}
		},
		"contains": func(ids []int64, id int64) bool {
			return slices.Contains(ids, id)
		},
	}
}

// hostWithBreaks escapes a host name and allows a line break before each
// dot, so that a long name wraps between its labels instead of inside one.
func hostWithBreaks(host string) template.HTML {
	labels := strings.Split(host, ".")
	for i, label := range labels {
		labels[i] = template.HTMLEscapeString(label)
	}
	return template.HTML(strings.Join(labels, "<wbr>."))
}

// formatDuration renders a TTL in whole days, hours or minutes.
func formatDuration(translator i18n.Translator, d time.Duration) string {
	switch {
	case d%(24*time.Hour) == 0:
		return translator.T("duration.days", int(d/(24*time.Hour)))
	case d%time.Hour == 0:
		return translator.T("duration.hours", int(d/time.Hour))
	default:
		return translator.T("duration.minutes", int(d/time.Minute))
	}
}

// userLanguage returns the language of the requesting user.
func (r *Renderer) userLanguage(req *http.Request) string {
	if language := CurrentUser(req).Language; language != "" {
		return language
	}
	return r.settings.CommonConfig().UI.DefaultLanguage
}

// DateTime formats t in the configured time zone.
func (r *Renderer) DateTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(r.Location()).Format("2006-01-02 15:04:05")
}

// Location returns the configured time zone.
func (r *Renderer) Location() *time.Location {
	return r.settings.Location()
}

// Translator returns the translator for the requesting user.
func (r *Renderer) Translator(req *http.Request) i18n.Translator {
	return r.catalog.Translator(r.userLanguage(req))
}

// Page builds the common page data for a request.
func (r *Renderer) Page(req *http.Request, titleKey string, data any) Page {
	current, _ := req.Context().Value(sessionKey).(signedIn)
	user := current.user
	language := r.userLanguage(req)
	var frame *SettingsFrame
	path := req.URL.Path
	if user.MayReadSettings() && r.frame != nil {
		if location := r.settingsLocation(req, titleKey, data); location != "" {
			frame, path = r.frame(req, location), location
		}
	}
	nav := r.nav(req.URL.Path, user)
	if r.badges != nil {
		badges := r.badges(req)
		for s := range nav {
			for i := range nav[s].Items {
				nav[s].Items[i].Badge = badges[nav[s].Items[i].Path]
			}
		}
	}
	jump := r.jump(req, nav)
	for i := range nav {
		nav[i].Items = slices.DeleteFunc(nav[i].Items, func(item NavItem) bool {
			return item.OnlyWithBadge && item.Badge.Count == 0
		})
	}
	var pair *PairBanner
	if r.pair != nil {
		pair = r.pair(r.catalog.Translator(language))
	}
	return Page{
		Pair:      pair,
		Settings:  frame,
		TitleKey:  titleKey,
		L:         r.catalog.Translator(language),
		User:      user,
		CSRF:      current.csrf,
		Product:   r.settings.CommonConfig().Product,
		Branding:  r.product.Branding,
		HasLogo:   r.hasLogo,
		Nav:       nav,
		Jump:      jump,
		Searches:  r.product.Searches,
		Theme:     r.theme(req),
		Status:    r.status(),
		Flash:     r.flash(req, language),
		Languages: r.catalog.Languages(),
		Path:      path,
		Data:      data,
		Version:   r.version,
	}
}

func (r *Renderer) nav(current string, user store.User) []NavSection {
	r.navMu.RLock()
	defer r.navMu.RUnlock()
	sections := make([]NavSection, 0, len(r.product.Navigation)+1)
	for _, section := range r.product.Navigation {
		// A section can be empty for a user with few rights.
		if items := navItems(section.Items, current, user); len(items) > 0 {
			sections = append(sections, NavSection{LabelKey: section.LabelKey, Items: items})
		}
	}
	if items := navItems(r.moduleNav, current, user); len(items) > 0 {
		sections = append(sections, NavSection{LabelKey: "nav.section.modules", Items: items})
	}
	return sections
}

// jump lists the pages of the side menu and, for users who may read them,
// those of the settings for the search of the interface.
func (r *Renderer) jump(req *http.Request, nav []NavSection) []JumpLink {
	tr := r.Translator(req)
	var links []JumpLink
	for _, section := range nav {
		group := ""
		if section.LabelKey != "" {
			group = tr.T(section.LabelKey)
		}
		for _, item := range section.Items {
			label := tr.T(item.LabelKey)
			search := label
			if item.SearchKey != "" {
				search += " " + tr.T(item.SearchKey)
			}
			links = append(links, JumpLink{Path: item.Path, Label: label, Group: group, Search: search})
		}
	}
	if !CurrentUser(req).MayReadSettings() {
		return links
	}
	settings := tr.T("nav.settings")
	changes, groups := r.settingsMenu(req, "")
	for _, group := range append([]SettingsGroup{{Links: []SettingsLink{changes}}}, groups...) {
		for _, link := range group.Links {
			links = append(links, JumpLink{Path: link.Path, Label: tr.T(link.LabelKey), Group: settings, Search: link.Search})
		}
	}
	return links
}

func navItems(items []NavItem, current string, user store.User) []NavItem {
	result := make([]NavItem, 0, len(items))
	for _, item := range items {
		if !user.May(item.Right) {
			continue
		}
		within := func(path string) bool { return pathWithin(current, path) }
		item.Active = (within(item.Path) || slices.ContainsFunc(item.Also, within)) && !slices.ContainsFunc(item.Except, within)
		result = append(result, item)
	}
	return result
}

func pathWithin(current, path string) bool {
	if path == "/" {
		return current == "/"
	}
	return current == path || strings.HasPrefix(current, path+"/")
}

// flash reads ?ok=<key> or ?err=<key>. Only keys of the catalog's flash
// namespace are shown; the value itself is never echoed.
func (r *Renderer) flash(req *http.Request, language string) *Flash {
	translator := r.catalog.Translator(language)
	for _, candidate := range []struct {
		param   string
		isError bool
	}{{"ok", false}, {"err", true}} {
		key := req.URL.Query().Get(candidate.param)
		if key == "" || !flashKeyPattern.MatchString(key) {
			continue
		}
		text := translator.T("flash." + key)
		if text == "flash."+key {
			text = translator.T("flash.unknown")
		}
		return &Flash{Error: candidate.isError, Text: text}
	}
	return nil
}

// Render executes the named page template.
func (r *Renderer) Render(w http.ResponseWriter, req *http.Request, status int, name, titleKey string, data any) {
	templates, ok := r.pages[name]
	if !ok {
		r.logger.Error("unknown template", "name", name)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	page := r.Page(req, titleKey, data)
	page.templates = templates
	r.execute(w, status, templates, "layout", page)
}

// signIn renders the sign-in page. It tells a visitor nothing about the
// system but the name of the product.
func (r *Renderer) signIn(w http.ResponseWriter, req *http.Request, status int, data signInPage, errorKey string) {
	language := r.userLanguage(req)
	page := Page{TitleKey: "sign_in.title", L: r.catalog.Translator(language), Product: r.settings.CommonConfig().Product,
		Branding: r.product.Branding, HasLogo: r.hasLogo, Theme: r.theme(req), Data: data, Flash: r.flash(req, language)}
	if errorKey != "" {
		page.Flash = &Flash{Error: true, Text: page.L.T(errorKey)}
	}
	if data.Code {
		page.TitleKey = "sign_in.code_title"
	}
	r.execute(w, status, r.pages["signin"], "signin", page)
}

func (r *Renderer) execute(w http.ResponseWriter, status int, tmpl *template.Template, name string, data any) {
	var buffer bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buffer, name, data); err != nil {
		r.logger.Error("rendering template failed", "template", name, "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if _, err := buffer.WriteTo(w); err != nil {
		r.logger.Debug("writing response failed", "error", err)
	}
}

// RenderPage renders module content inside the layout. It implements
// module.PageRenderer.
func (r *Renderer) RenderPage(w http.ResponseWriter, req *http.Request, titleKey string, content *template.Template, data any) {
	page := r.Page(req, titleKey, data)
	page.templates = content
	var buffer bytes.Buffer
	if err := content.Execute(&buffer, page); err != nil {
		r.logger.Error("rendering module content failed", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	// The content was produced by html/template and is therefore escaped.
	page.Content = template.HTML(buffer.String())
	r.execute(w, http.StatusOK, r.pages["module"], "layout", page)
}

// Fragment renders the template name of a page, for example one table row
// for server-sent events.
func (r *Renderer) Fragment(page, name string, data any) (string, error) {
	var buffer bytes.Buffer
	if err := r.pages[page].ExecuteTemplate(&buffer, name, data); err != nil {
		return "", err
	}
	return buffer.String(), nil
}

// languageName shows a language code in its own language; an unknown code
// stays as it is.
func languageName(code string) string {
	switch code {
	case "de":
		return "Deutsch"
	case "en":
		return "English"
	}
	return code
}
