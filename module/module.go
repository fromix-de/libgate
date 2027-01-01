// Package module defines the extension points of a product.
//
// Modules are compiled into the binary. A module package registers a
// factory in its init function; the product build selects modules by
// importing their packages. At runtime a
// module only becomes active when it is enabled in the configuration.
//
// Besides the mandatory Module interface a module may implement any of the
// optional hook interfaces in this file and those the product defines (see
// Each).
package module

import (
	"context"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/fromix-de/libgate/alarm"
	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/pairstate"
	"github.com/fromix-de/libgate/sandbox"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/systemdoc"
)

// Module is implemented by every module.
type Module interface {
	// Name returns the module's unique identifier ([a-z][a-z0-9_]*).
	Name() string
	// Init configures the module. It runs before the sandbox is applied.
	Init(env Env) error
}

// Factory creates a new, uninitialised module instance.
type Factory func() Module

// Env gives a module access to the core services.
type Env struct {
	// Product is the name of the product program, e.g. "patchgate".
	Product string
	Logger  *slog.Logger
	Store   *store.Store
	Pages   PageRenderer
	// Reauthenticate checks the password of the signed-in user again, for
	// changes that need a separate confirmation. Nil refuses every check.
	Reauthenticate func(r *http.Request, password string) error
	// Audit records an action of the signed-in user in the audit log.
	Audit func(r *http.Request, action, details string) error
	// RequestLog is the log of the product that reaches the log host only
	// when it is switched on; nil if the product has none.
	RequestLog *RequestLog
	// ParentProxy returns the proxy the product forwards requests to, a
	// suggestion for the way to the updates; "" without one. May be nil.
	ParentProxy func() (host string, port int)
	// Pair returns the state of the pair the node belongs to, nil without
	// one. Nil for a product that cannot be paired.
	Pair   func() *pairstate.Status
	decode func(target any) error
}

// RequestLog is a log with personal data and one line for each request. The
// module that manages the log host shows its switch.
type RequestLog struct {
	LabelKey, HintKey string
	Forwarded         func() bool
	SetForwarded      func(ctx context.Context, on bool) error
}

// DecodeSettings decodes the module's "settings" block from the
// configuration into target. Unknown keys are rejected.
func (e Env) DecodeSettings(target any) error {
	return e.decode(target)
}

// PageRenderer renders module content inside the standard page layout.
type PageRenderer interface {
	// Location is the time zone of the web interface.
	Location() *time.Location
	RenderPage(w http.ResponseWriter, r *http.Request, titleKey string, content *template.Template, data any)
	// RenderChanges shows the page of the changes with the outcome of a
	// confirmation or of taking a change back.
	RenderChanges(w http.ResponseWriter, r *http.Request, outcome Outcome)
	// Translator returns the texts in the language of the requesting user.
	Translator(r *http.Request) i18n.Translator
}

// Outcome is what an action on the page of the changes reports: a text or a
// translation key.
type Outcome struct {
	Message, MessageKey string
	Error, ErrorKey     string
}

// Runner is a background task that runs until ctx is cancelled.
type Runner interface {
	Run(ctx context.Context) error
}

// Route is an HTTP endpoint below /modules/<name>/.
type Route struct {
	Method  string // GET or POST
	Path    string // relative path, e.g. "" or "status"
	Handler http.Handler
	// Right is what the user needs. A POST without one is for administrators.
	Right       store.Right
	NavLabelKey string // translation key; non-empty adds a navigation entry
	// SettingsGroup places the navigation entry in the settings menu
	// (webui.SettingsGroupNetwork …) instead of the module
	// navigation; SettingsRank orders the entries of a group.
	SettingsGroup string
	SettingsRank  int
	// EditRight is the right the forms of a settings page need; without it
	// the page is shown for reading.
	EditRight store.Right
	// Draft stores a POST in the settings draft; it is carried out when a
	// user with the right activates the draft, after checking the password.
	Draft bool
	// Shared marks a POST that changes the configuration both nodes of a
	// pair have in common; the passive node refuses it.
	Shared bool
	// Check refuses a form before it is stored in the draft. Without it the
	// handler of a Draft route is called to check the form and must support
	// webui.Checking.
	Check func(url.Values) error
	// Together carries out all drafted forms of this path in one request; the
	// handler reads them with webui.ReplayForms.
	Together bool
	// MaxBody raises the limit of the request body of this path, for
	// uploads; the handler streams the body and sets its own deadlines.
	MaxBody int64
}

// RouteProvider adds pages to the web interface. Requests are authenticated,
// CSRF-protected and their right is checked before they reach the handler.
type RouteProvider interface {
	Routes() []Route
}

// TranslationProvider supplies translation files named <language>.json.
type TranslationProvider interface {
	Translations() fs.FS
}

// SandboxPathProvider declares additional paths the module needs after the
// process has been sandboxed.
type SandboxPathProvider interface {
	SandboxPaths() []sandbox.Path
}

// Changes are the changes of the running system that are not settled: those
// waiting for a confirmation and the one that can be taken back.
type Changes struct {
	Open []OpenChange
	Last *LastChange
}

// OpenChange is active and is taken back at the deadline unless it is
// confirmed: a form with the token posted to Confirm keeps it.
type OpenChange struct {
	TitleKey string
	HintKey  string // with %s for the time of the deadline
	Summary  string
	Deadline time.Time
	Token    string
	Confirm  string
	TakeBack string // path that takes it back at once, "" if there is none
}

// LastChange can be taken back with a form posted to TakeBack.
type LastChange struct {
	Summary  string
	Token    string
	TakeBack string
}

// AuditFailed separates the content of an audit entry from the error of an
// action that failed; the history of the changes reads it.
const AuditFailed = " · failed: "

// ChangeReporter is a module whose changes need a confirmation.
type ChangeReporter interface {
	// Changes reads the changes from the system.
	Changes(r *http.Request) (Changes, error)
	// Waiting returns the deadline of the open change last seen, or the zero
	// time. It is called for every page and does not read the system.
	Waiting() time.Time
}

// UserObserver is told after a user of the web interface was created,
// changed (role, password) or deleted, after the change was stored. The
// module logs and audits its own errors; it cannot undo the change. A
// returned error tells the web interface to show a warning.
type UserObserver interface {
	UserChanged(r *http.Request, username string) error
}

// PacketFilter is implemented by a module that manages the packet filter of
// the system.
type PacketFilter interface {
	// SetOutbound allows the product the outgoing destinations it needs.
	SetOutbound(ctx context.Context, destinations gatectl.Outbound) error
}

// AlarmSource is a module that finds states of the system that need attention.
type AlarmSource interface {
	Alarms(ctx context.Context) ([]alarm.Alarm, error)
}

// Documenter is a module that describes its part of the system for the
// system documentation. What it cannot read it names as a gap.
type Documenter interface {
	Documentation(r *http.Request, t i18n.Translator) systemdoc.Contribution
}

// Tile summarises one settings area on the overview of the settings: the
// page, its title, a few current values and a status mark.
type Tile struct {
	Path      string   // page of the settings menu, with # for a part of it
	TitleKey  string   // translation key of the title
	Lines     []string // current values, already formatted
	Texts     []Text   // lines translated by the web interface, after Lines
	Status    string   // "", "ok", "warn" or "off"
	StatusKey string   // translation key of the status mark
}

// Text is a translation key with its arguments.
type Text struct {
	Key  string
	Args []any
}

// SettingsTiler is a module that summarises its settings on the overview.
// It is called on every view of the overview and must answer quickly.
type SettingsTiler interface {
	SettingsTiles(r *http.Request) []Tile
}
