// Package webui is the common web interface of the products: layout, theme,
// sign-in, protection of forms, users, audit log, settings, statistics and
// live streams. A product adds its pages through Product and Extension.
package webui

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/fromix-de/libgate/backup"
	"github.com/fromix-de/libgate/cert"
	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/notify"
	"github.com/fromix-de/libgate/pairstate"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/store"
)

//go:embed templates/*.html
var templateFiles embed.FS

//go:embed static
var staticFiles embed.FS

// Deps are the services used by the web interface.
type Deps struct {
	Product Product
	// Config is config.yaml with the settings applied at startup; Settings
	// has the current settings.
	Config   config.Base
	Settings settings.Store
	// WebCertificates is the certificate of the web interface; nil when
	// it is served over plain HTTP.
	WebCertificates *cert.WebStore
	Store           *store.Store
	Notifier        *notify.Service
	Backups         *backup.Service
	Catalog         *i18n.Catalog
	Modules         *module.Set
	Renderer        *Renderer
	Auth            *Authenticator
	// Logo replaces the built-in logo; empty without a configured one.
	Logo   []byte
	Logger *slog.Logger
	// Listener moves the web interface to a new address; nil applies a
	// changed address at the next start.
	Listener Rebinder
	// Pair returns the state of the pair the node belongs to, nil without
	// one; nil for a product that cannot be paired.
	Pair func() *pairstate.Status
	// Version and Hostname identify the system in reports.
	Version  string
	Hostname string
}

// Rebinder moves the web interface to another listen address.
type Rebinder interface {
	Rebind(listen string) error
}

// Server handles the HTTP requests of the common pages. Products embed it
// in their own server.
type Server struct {
	Deps
	extension      Extension
	mux            *http.ServeMux // routes without middleware, for replaying the draft
	trustedProxies map[netip.Addr]struct{}
	bodyLimits     map[string]int64 // request body limits of module upload paths
	shared         map[string]bool  // module paths that change the configuration of both nodes of a pair
	together       map[string]bool  // module paths whose drafted forms are one request
	now            func() time.Time
	// closing is closed when the HTTP server shuts down, so that event
	// streams end instead of holding the shutdown until its timeout.
	closing   chan struct{}
	closeOnce sync.Once
	// documenting allows one system documentation at a time.
	documenting sync.Mutex
	badges      cached[map[string]NavBadge] // of the product
	setupOpen   cached[NavBadge]
}

// NewServer creates the server.
func NewServer(deps Deps) *Server {
	trusted := map[netip.Addr]struct{}{}
	for _, proxy := range deps.Config.HTTP.TrustedProxies {
		trusted[netip.MustParseAddr(proxy).Unmap()] = struct{}{}
	}
	return &Server{Deps: deps, trustedProxies: trusted, now: time.Now, closing: make(chan struct{})}
}

// Now returns the current time.
func (s *Server) Now() time.Time { return s.now() }

// CloseStreams ends all open event streams. It is meant for
// http.Server.RegisterOnShutdown; ordinary requests are not affected.
func (s *Server) CloseStreams() {
	s.closeOnce.Do(func() { close(s.closing) })
}

// conf returns the configuration with the current settings.
func (s *Server) conf() config.Base {
	return s.Settings.CommonConfig()
}

// Handler returns the complete HTTP handler with all security middleware:
// the common pages, those of the product and those of the modules.
func (s *Server) Handler(extension Extension) (http.Handler, error) {
	s.extension = extension
	if s.Renderer != nil {
		s.Renderer.frame = s.settingsFrame
		s.Renderer.badges = s.navBadges
		s.Renderer.pair = s.pairBanner
		s.Renderer.changes = func(w http.ResponseWriter, r *http.Request, outcome module.Outcome) {
			s.showChanges(w, r, http.StatusOK, changesPage{Outcome: outcome})
		}
	}
	mux := http.NewServeMux()
	s.mux = mux
	static, err := fs.Sub(staticFiles, "static")
	productStatic, productErr := fs.Sub(s.Product.Files, "static")
	if err = errors.Join(err, productErr); err != nil {
		return nil, fmt.Errorf("open static files: %w", err)
	}
	s.routes(mux)
	s.setupRoutes(mux)
	s.networkRoutes(mux)
	extension.Routes(mux)
	s.moduleRoutes(mux)
	protection := http.NewCrossOriginProtection()
	var handler http.Handler = mux
	handler = s.passive(handler)
	handler = s.checkCSRF(handler)
	handler = s.errorPages(handler)
	handler = s.authenticate(s.openRoutes(http.StripPrefix("/static/", http.FileServerFS(overlay{static, productStatic}))), handler)
	handler = protection.Handler(handler)
	handler = limitBody(s.conf().HTTP.MaxBodyBytes, s.conf().HTTP.MaxImportBytes, s.Product.Uploads, s.bodyLimits, handler)
	return securityHeaders(handler), nil
}

func (s *Server) routes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+signOutPath, s.handleSignOut)
	mux.Handle("POST /anomalies/reactions", Require(store.RightApprove, s.handleAnomalyReaction))
	mux.Handle("POST /anomalies/reactions/{id}/delete", Require(store.RightApprove, WithID(s.handleDeleteAnomalyReaction)))

	mux.Handle("GET /users", Require(store.RightSettings, s.handleUsers))
	mux.Handle("POST /users", Require(store.RightSystem, s.handleCreateUser))
	mux.Handle("POST /users/{id}", Require(store.RightSystem, WithID(s.handleUpdateUser)))
	mux.Handle("POST /users/{id}/delete", Require(store.RightSystem, WithID(s.handleDeleteUser)))
	mux.Handle("POST /users/{id}/second-factor/reset", Require(store.RightSystem, WithID(s.handleResetSecondFactor)))
	mux.HandleFunc("GET /account", s.handleAccount)
	mux.HandleFunc("POST /account/second-factor/{action}", s.handleSecondFactor)
	mux.HandleFunc("POST /account", s.handleUpdateAccount)

	mux.HandleFunc("GET /stats/series", s.handleSeries)

	mux.Handle("GET /audit", Require(store.RightAudit, s.handleAudit))
	mux.Handle("GET /audit/export.pdf", Require(store.RightAudit, s.handleAuditExport))

	mux.Handle("GET /documentation", Require(store.RightAudit, s.handleDocumentation))
	mux.Handle("POST /documentation", Require(store.RightAudit, s.handleCreateDocumentation))

	mux.Handle("GET /settings", Require(store.RightSettings, s.handleSettings))
	mux.Handle("POST /settings/{tab}", guarded{func(path string) store.Right { return s.tabRight(strings.TrimPrefix(path, "/settings/")) },
		s.draftable(false, s.settingsBase, nil, s.handleSaveSettings)})
	mux.Handle("GET "+changesPath, Require(store.RightSettings, s.handleReview))
	// The draft asks for the right of each entry.
	mux.Handle("POST /settings/activate", Require(store.RightSettings, s.handleActivate))
	mux.Handle("POST /settings/draft/discard", Require(store.RightSettings, s.handleDiscardDraft))
	mux.Handle("POST /settings/draft/{id}/delete", Require(store.RightSettings, WithID(s.handleDeleteDraftEntry)))
	mux.Handle("POST /settings/notifications/{action}", Require(store.RightSystem, s.handleNotification))
	mux.Handle("POST "+directoryTestPath, Require(store.RightAdmin, s.handleDirectoryTest))
	mux.Handle("POST /settings/web/certificate/{action}", Require(store.RightSystem, s.handleWebCertificate))
	mux.Handle("GET /settings/web/certificate/csr", Require(store.RightSystem, s.handleDownloadWebCSR))
	// A backup holds password hashes and the secrets of the second factor.
	mux.Handle("POST /settings/backup", Require(store.RightAdmin, s.handleBackup))
	mux.Handle("POST /settings/backup/schedule", Require(store.RightSystem, s.draftable(false, s.settingsBase, nil, s.handleBackupSchedule)))
	mux.Handle("GET /settings/backup/files/{name}", Require(store.RightAdmin, s.handleBackupFile))
}

// moduleRoutes mounts module routes below /modules/<name>/ and adds their
// navigation entries.
func (s *Server) moduleRoutes(mux *http.ServeMux) {
	var nav []NavItem
	var links []SettingsLink
	for _, provided := range s.Modules.Routes() {
		for _, route := range provided.Routes {
			path := "/modules/" + provided.Module + "/" + route.Path
			pattern := path
			if route.Path == "" {
				pattern += "{$}"
			}
			handler := route.Handler.ServeHTTP
			if route.Draft && route.Method == http.MethodPost {
				handler = s.draftable(true, nil, route.Check, handler)
				if route.Together {
					if s.together == nil {
						s.together = map[string]bool{}
					}
					s.together[path] = true
				}
			}
			if route.Shared {
				if s.shared == nil {
					s.shared = map[string]bool{}
				}
				s.shared[path] = true
			}
			right := route.Right
			if right == 0 && route.Method != http.MethodGet {
				right = store.RightAdmin
			}
			mux.Handle(route.Method+" "+pattern, Require(right, handler))
			if route.MaxBody > 0 && route.Method == http.MethodPost {
				if s.bodyLimits == nil {
					s.bodyLimits = map[string]int64{}
				}
				s.bodyLimits[path] = route.MaxBody
			}
			switch {
			case route.NavLabelKey != "" && route.SettingsGroup != "":
				links = append(links, SettingsLink{Group: route.SettingsGroup, Rank: route.SettingsRank, Path: path, LabelKey: route.NavLabelKey, Edit: route.EditRight})
			case route.NavLabelKey != "":
				nav = append(nav, NavItem{Path: path, LabelKey: route.NavLabelKey, Right: right})
			}
		}
	}
	s.Renderer.AddModuleNav(nav)
	s.Renderer.addSettingsLinks(links)
}

func (s *Server) handleLogo(w http.ResponseWriter, r *http.Request) {
	if len(s.Logo) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(s.Logo))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	if _, err := w.Write(s.Logo); err != nil {
		s.Logger.Debug("writing logo failed", "error", err)
	}
}

// overlay serves the files of the core and those of the product.
type overlay struct{ core, product fs.FS }

// Open implements fs.FS. A file of the core takes precedence.
func (o overlay) Open(name string) (fs.File, error) {
	file, err := o.core.Open(name)
	if err != nil {
		return o.product.Open(name)
	}
	return file, nil
}
