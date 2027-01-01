package webui

import (
	"context"
	"html/template"
	"io/fs"
	"net/http"

	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/product"
	"github.com/fromix-de/libgate/report"
	"github.com/fromix-de/libgate/systemdoc"
)

// Product describes what a product adds to the common web interface. The
// layout, the stylesheet and the script are the same for all products.
type Product struct {
	Info     product.Info
	Branding Branding
	// Files has two directories. "templates" holds the product's pages
	// (page_*.html) and shared templates (all other *.html files), of which
	// "producttab" shows the settings tabs of the product. "static" is served
	// below /static/ next to the files of the core and must contain theme.css
	// with the colours of the product.
	Files fs.FS
	// Funcs are additional template functions.
	Funcs template.FuncMap
	// Searches are pages the search of the interface hands its text to as
	// parameter q, for example the log.
	Searches []JumpSearch
	// Navigation is the side menu. Modules get a section of their own.
	Navigation []NavSection
	// SettingsTabs are the tabs of the settings page in display order: the
	// tabs of the core (TabDisplay …) and those of the product.
	SettingsTabs []string
	// TabPlaces are the places of the product's own tabs in the settings
	// menu.
	TabPlaces map[string]SettingsPlace
	// Uploads are the paths that accept files up to http.max_import_bytes.
	Uploads []string
	// Local are paths of the product whose forms concern one node only, with
	// a slash at the end for all paths below. All other forms are refused
	// on the passive node of a pair.
	Local []string
	// AutoCreateHosts offers the setting that adds unknown hosts of the log
	// automatically.
	AutoCreateHosts bool
	// ReportColors are the colours of the PDF reports.
	ReportColors report.Palette
	// Indicators are the keys of the anomaly indicators.
	Indicators []string
	// NotifyEvents are the selectable events of the daily summary.
	NotifyEvents []string
	// ErrorKeys maps errors of the product to keys of the "flash" texts.
	ErrorKeys []ErrorKey
}

// Branding names the built-in images of a product in the directory static of Product.Files.
type Branding struct {
	// Logo contains the product name. Width and Height are its
	// proportions.
	Logo          string
	Width, Height int
	// Mark is the width of the emblem at the left edge of Logo, in the
	// units of Width; the start page shows the emblem alone. Zero means
	// that the logo has no emblem.
	Mark        int
	Favicon     string
	FaviconType string
	// ThemeCookie stores the colour scheme chosen in the side menu.
	// Cookies are shared between ports, so each product has its own name.
	ThemeCookie string
}

// ErrorKey maps an error to a message key.
type ErrorKey struct {
	Err error
	Key string
}

// Extension is the part of a product that needs the running server.
type Extension struct {
	// Routes registers the pages of the product.
	Routes func(mux *http.ServeMux)
	// Tabs are the settings tabs of the product by key.
	Tabs map[string]SettingsTab
	// SystemValues lists the product's read-only values of config.yaml.
	SystemValues func() []SystemValue
	// Tiles summarise the settings of the product on the overview of the
	// settings; nil adds none.
	Tiles func(r *http.Request) []module.Tile
	// Timeline returns the hourly counts for the charts.
	Timeline Timeline
	// Documentation describes the function of the product for the system
	// documentation; nil adds nothing.
	Documentation func(r *http.Request, t i18n.Translator) (systemdoc.Contribution, error)
	// NavBadges counts what waits on the pages of the side menu, by path and
	// the same for every user. Pages reuse the counts for badgeAge.
	NavBadges func(ctx context.Context) (map[string]NavBadge, error)
	// Setup is the checklist of the commissioning; nil for a product without
	// one.
	Setup *Setup
	// Networks lets administrators approve whole networks; nil for a product
	// without approvals.
	Networks *Networks
	// FieldLabels are the text keys of the labels of the product's own
	// settings by their key in the settings file. Those of the indicators are
	// known.
	FieldLabels map[string]string
}

// SettingsTab is a tab of the settings page provided by the product.
type SettingsTab struct {
	// Load returns the data of the tab, SettingsPage.Extra.
	Load func(r *http.Request) (any, error)
	// Save stores the submitted form. On an error it returns the data that
	// shows the form with the submitted values. Tabs without a form of
	// their own have no Save.
	Save func(r *http.Request) (any, error)
}

// SystemValue is a read-only value from config.yaml.
type SystemValue struct {
	Key   string
	Value string
}
