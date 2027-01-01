// Package service assembles the parts every product service consists of: pair
// exchange, sign-in, modules, notifications, backups, reverse lookups, web
// interface, sandbox and the background tasks. A product adds its own parts
// between New, Load and Start.
package service

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path"
	"time"

	"github.com/fromix-de/libgate/activate"
	"github.com/fromix-de/libgate/anomaly"
	"github.com/fromix-de/libgate/backup"
	"github.com/fromix-de/libgate/cert"
	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/dnsptr"
	"github.com/fromix-de/libgate/firewall"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/jobs"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/notify"
	"github.com/fromix-de/libgate/pairstate"
	"github.com/fromix-de/libgate/product"
	"github.com/fromix-de/libgate/sandbox"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/webui"
)

// Parts are what a product hands over.
type Parts struct {
	Info    product.Info
	Version string
	// Config is config.yaml with the settings file applied, as it was at
	// startup. Values that can change at runtime are read from Settings.
	Config   config.Base
	Settings settings.Store
	Store    *store.Store
	Catalog  *i18n.Catalog
	// Summary collects the product's events for the daily e-mail.
	Summary notify.Source
	Logger  *slog.Logger
}

// Service holds the common components of a running product.
type Service struct {
	Parts
	Hostname string
	// Pair exchanges the state with the other node. Its content needs the
	// product: call Share before Start.
	Pair    *pairstate.Exchange
	Auth    *webui.Authenticator
	Modules *module.Set
	// Firewall passes the connections of the product to the packet filter.
	Firewall *firewall.Client
	Notifier *notify.Service
	Backups  *backup.Service
	PTR      *dnsptr.Worker
	// Certificates keeps the alarms of the product's certificates.
	Certificates notify.Board

	logo     []byte
	page     webui.Product
	renderer *webui.Renderer
	web      Web
	listener *webui.Listener
	tasks    map[string]jobs.Task
}

// Web is the web interface of a product, which embeds webui.Server.
type Web interface {
	Handler() (http.Handler, error)
	CloseStreams()
	Audit(ctx context.Context, q webui.AuditWriter, r *http.Request, action, details string) error
}

// pairDir is the exchange directory for the state of a pair, next to the
// database. It exists only on a paired node.
const pairDir = "pair"

// New prepares the components that need nothing of the product.
func New(parts Parts) (*Service, error) {
	cfg := parts.Config
	s := &Service{Parts: parts, tasks: map[string]jobs.Task{}}
	var err error
	if s.logo, err = webui.LoadLogo(cfg.Product.LogoPath); err != nil {
		return nil, err
	}
	if s.Hostname, err = os.Hostname(); err != nil {
		s.Logger.Warn("host name unknown, using localhost in notification e-mails", "error", err)
		s.Hostname = "localhost"
	}
	s.Pair = &pairstate.Exchange{Dir: path.Join(path.Dir(cfg.Database.Path), pairDir), Name: s.Info.Service, Version: s.Version,
		Store: s.Store, Logger: s.Logger, Now: time.Now}
	if s.Auth, err = webui.NewAuthenticator(s.Store, s.Settings, s.Pair.Status, s.Logger); err != nil {
		return nil, err
	}
	s.Backups = &backup.Service{Info: s.Info, Store: s.Store, Settings: s.Settings, Dir: cfg.Database.BackupDir, Logger: s.Logger, Now: time.Now}
	s.Backups.RemoveLeftovers()
	s.Notifier = &notify.Service{
		Store: s.Store, Settings: s.Settings, Source: s.Summary, Service: s.Info.Service, Pair: s.Pair.Status,
		Catalog: s.Catalog, Hostname: s.Hostname, Logger: s.Logger, Now: time.Now,
		Mailer: notify.SMTP{Addr: cfg.Mail.SMTP, Timeout: cfg.Mail.Timeout, Hello: s.Hostname},
		Alarms: []notify.AlarmSource{s.Backups.Alarms, s.Certificates.Alarms},
	}
	resolver := func() dnsptr.Resolver {
		return dnsptr.Resolver{Server: s.Settings.CommonConfig().DNS.Resolver, Timeout: cfg.DNS.Timeout}
	}
	s.PTR = dnsptr.NewWorker(resolver, s.Store,
		dnsptr.WorkerSettings{MinTTL: cfg.DNS.MinTTL, MaxTTL: cfg.DNS.MaxTTL, NegativeTTL: cfg.DNS.NegativeTTL, QueueSize: cfg.DNS.QueueSize},
		s.Logger)
	return s, nil
}

// Load prepares the pages and loads the modules. status returns the state of
// the active configuration; env holds what only the product can offer to the
// modules.
func (s *Service) Load(page webui.Product, status func() activate.Status, env module.Env) error {
	s.page = page
	var err error
	s.renderer, err = webui.NewRenderer(webui.RendererSettings{
		Product: page, Settings: s.Settings, HasLogo: len(s.logo) > 0, Version: s.Version, Status: status,
	}, s.Catalog, s.Logger)
	if err != nil {
		return err
	}
	env.Product, env.Logger, env.Store, env.Pages = s.Info.Service, s.Logger, s.Store, s.renderer
	env.Reauthenticate, env.Pair = s.Auth.Reauthenticate, s.Pair.Status
	// The web interface writes the audit log of the modules. It is created
	// after them, but no module is asked before Start.
	env.Audit = func(r *http.Request, action, details string) error {
		return s.web.Audit(r.Context(), s.Store.Q(), r, action, details)
	}
	if s.Modules, err = module.Load(s.Config.Modules, env); err != nil {
		return err
	}
	for _, translations := range s.Modules.Translations() {
		if err = s.Catalog.Merge(translations); err != nil {
			return err
		}
	}
	s.Firewall = firewall.New(s.Modules.SetOutbound, firewall.Services(s.Settings), s.Logger)
	s.Notifier.Alarms = append(s.Notifier.Alarms, s.Modules.Alarms, s.Firewall.Alarms)
	return nil
}

// State is the state of a product that the nodes of a pair share.
type State interface {
	pairstate.Product
	// Recover takes back an adoption that did not finish.
	Recover(ctx context.Context) error
}

// Share hands the state of the product to the exchange of the pair.
func (s *Service) Share(ctx context.Context, state State) error {
	s.Pair.Product = state
	return state.Recover(ctx)
}

// common returns the services of the common web interface. With TLS it
// creates a missing certificate.
func (s *Service) common() (webui.Deps, error) {
	cfg := s.Config.HTTP
	var certificates *cert.WebStore
	if cfg.TLS {
		certificate, err := cert.HostCertificate(cfg.CertFile, cfg.KeyFile, s.Hostname, s.Logger)
		if err != nil {
			return webui.Deps{}, err
		}
		certificates = cert.NewWebStore(cfg.CertFile, cfg.KeyFile, certificate)
	}
	s.listener = webui.NewListener(cfg, certificates, s.Logger)
	return webui.Deps{Product: s.page, Config: s.Config, Settings: s.Settings, WebCertificates: certificates, Store: s.Store,
		Notifier: s.Notifier, Backups: s.Backups, Catalog: s.Catalog, Modules: s.Modules, Renderer: s.renderer, Auth: s.Auth,
		Logo: s.logo, Logger: s.Logger, Listener: s.listener, Pair: s.Pair.Status, Version: s.Version, Hostname: s.Hostname}, nil
}

// promises are the pledge(2) promises of the service:
//
//	stdio       basic operation
//	rpath wpath cpath fattr flock  database, logs and generated files
//	inet        HTTP listener and DNS queries over UDP
//	proc exec   running doas(1) for the program of the product and the
//	            certificate helper
const promises = "stdio rpath wpath cpath fattr flock inet proc exec"

// Start opens the web interface returned by create and sandboxes the process
// with the paths of the product and the common ones. Nothing that needs
// access to other files may run after this point.
func (s *Service) Start(create func(webui.Deps) Web, paths ...sandbox.Path) error {
	common, err := s.common()
	if err != nil {
		return err
	}
	s.web = create(common)
	handler, err := s.web.Handler()
	if err != nil {
		return err
	}
	s.listener.Handle(handler, s.web.CloseStreams)
	if err = s.listener.Listen(s.Config.HTTP.Listen); err != nil {
		return err
	}
	if !s.Config.Sandbox.Enabled {
		s.Logger.Warn("sandbox disabled by configuration")
		return nil
	}
	if !sandbox.Supported() {
		s.Logger.Info("pledge/unveil not available on this operating system")
	}
	return sandbox.Apply(append(paths, s.sandboxPaths()...), promises)
}

func (s *Service) sandboxPaths() []sandbox.Path {
	cfg := s.Config
	paths := []sandbox.Path{
		{Path: path.Dir(cfg.Database.Path), Permissions: "rwc"},
		{Path: os.DevNull, Permissions: "rw"},
		// The settings file is replaced through a temporary file in its
		// own directory; config.yaml is only read (for the backup).
		{Path: path.Dir(cfg.SettingsFile), Permissions: "rwc"},
		{Path: cfg.Path, Permissions: "r"},
	}
	// A missing directory cannot be unveiled; the nightly backup then
	// reports the missing directory instead of stopping the service.
	if _, err := os.Stat(cfg.Database.BackupDir); err == nil {
		paths = append(paths, sandbox.Path{Path: cfg.Database.BackupDir, Permissions: "rwc"})
	}
	if cfg.HTTP.TLS {
		// The certificate of the web interface is replaced at runtime.
		paths = append(paths, sandbox.Path{Path: path.Dir(cfg.HTTP.CertFile), Permissions: "rwc"},
			sandbox.Path{Path: path.Dir(cfg.HTTP.KeyFile), Permissions: "rwc"})
	}
	return append(paths, s.Modules.SandboxPaths()...)
}

// Intervals of the common tasks.
const (
	// FirewallInterval is how often the connections of the packet filter are
	// compared with those the product needs; the transfers are limited.
	FirewallInterval = 10 * time.Second
	// anomalyInterval is how often the indicators are evaluated to end
	// acknowledgements of hosts that are no longer flagged. The indicators
	// work on hourly statistics, so a shorter interval gains little.
	anomalyInterval = 15 * time.Minute

	// alarmInterval is how often the states that are reported at once are
	// checked; gatectl renews those of the system and of the pair every
	// minute.
	alarmInterval = time.Minute
	// backupInterval is how often the nightly backup checks whether its time
	// of day has passed.
	backupInterval = time.Minute
)

// Background adds a task that runs until the service ends.
func (s *Service) Background(name string, task jobs.Task) { s.tasks[name] = task }

// Every adds a task that runs at the start and then at every interval. An
// error is logged and ends nothing.
func (s *Service) Every(interval time.Duration, name string, task func(context.Context) error) {
	s.Background(name, jobs.Periodic(interval, s.Logger, name, task))
}

// Days returns a retention time of the settings, read at every call.
func (s *Service) Days(read func(config.Base) int) func() time.Duration {
	return func() time.Duration { return time.Duration(read(s.Settings.CommonConfig())) * 24 * time.Hour }
}

// settleAnomalies evaluates the anomaly indicators, so that an
// acknowledgement ends as soon as its host is no longer flagged, even when
// nobody opens the overview in the meantime.
func (s *Service) settleAnomalies(ctx context.Context) error {
	now := time.Now()
	indicators, err := s.Summary.Indicators(ctx, now)
	if err != nil {
		return err
	}
	_, err = anomaly.Settle(ctx, s.Store.Q(), indicators, now)
	return err
}

// Run starts the tasks of the product and the common ones and blocks until
// ctx is cancelled or a component fails. policyActions are the audit entries
// that document the policy and are kept longer (see jobs.PruneAudit).
func (s *Service) Run(ctx context.Context, policyActions []string) error {
	s.Background("ptr", s.PTR.Run)
	s.Background("modules", s.Modules.RunAll)
	s.Background("http", s.listener.Run)
	s.Every(jobs.AuditInterval, "audit-retention",
		jobs.PruneAudit(s.Store, func() int { return s.Settings.CommonConfig().Audit.RetentionDays }, policyActions, s.Logger))
	s.Every(s.Config.Logs.RetentionInterval, "event-retention", jobs.Prune("system events", s.Store.Q().DeleteSystemEventsBefore,
		s.Days(func(cfg config.Base) int { return cfg.Logs.RetentionDays }), s.Logger))
	s.Every(anomalyInterval, "anomaly-reactions", s.settleAnomalies)
	s.Every(s.Config.Mail.CheckInterval, "notify", s.Notifier.Run)
	s.Every(alarmInterval, "alarms", s.Notifier.Watch)
	s.Every(backupInterval, "backup", s.Backups.Run)
	s.Every(pairstate.Interval, "pair", s.Pair.Run)
	s.Logger.Info(s.Info.Name+" started", "version", s.Version, "listen", s.Config.HTTP.Listen, "modules", s.Modules.Names())
	return jobs.RunAll(ctx, s.tasks)
}
