// Package config holds the part of the YAML configuration every product
// shares. A product embeds Base in its own configuration with
// `yaml:",inline"` and adds its sections.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fromix-de/libgate/validate"
	"gopkg.in/yaml.v3"
)

// Base is the product independent configuration.
type Base struct {
	Product  Product                 `yaml:"product"`
	HTTP     HTTP                    `yaml:"http"`
	Database Database                `yaml:"database"`
	Logs     Logs                    `yaml:"logs"`
	Stats    Stats                   `yaml:"stats"`
	Audit    Audit                   `yaml:"audit"`
	DNS      DNS                     `yaml:"dns"`
	Mail     Mail                    `yaml:"mail"`
	Rules    Rules                   `yaml:"rules"`
	Clients  Clients                 `yaml:"clients"`
	UI       UI                      `yaml:"ui"`
	Auth     Auth                    `yaml:"auth"`
	Presets  Presets                 `yaml:"presets"`
	Sandbox  Sandbox                 `yaml:"sandbox"`
	Modules  map[string]ModuleConfig `yaml:"modules"`
	// SettingsFile holds the values that can be changed in the web
	// interface (see package settings). Its directory must be writable by
	// the service user.
	SettingsFile string `yaml:"settings_file"`
	// Path is the file the configuration was loaded from.
	Path string `yaml:"-"`
}

// Product contains branding values shown in the web interface.
type Product struct {
	Name     string `yaml:"name"`
	LogoPath string `yaml:"logo_path"`
	Footer   string `yaml:"footer"`
}

// HTTP configures the web server.
type HTTP struct {
	// Listen is the address of the web interface: a port ("8443", all
	// interfaces) or ip:port. Initial value; afterwards it is changed in
	// the web interface (settings file).
	Listen string `yaml:"listen"`
	// TLS serves the web interface over HTTPS. Plain HTTP is only allowed
	// on a loopback address, behind a reverse proxy on the same system.
	TLS bool `yaml:"tls"`
	// CertFile and KeyFile are the certificate of the web interface. When
	// both are missing, a self-signed certificate is created at start.
	CertFile          string        `yaml:"cert_file"`
	KeyFile           string        `yaml:"key_file"`
	TrustedProxies    []string      `yaml:"trusted_proxies"`
	ReadHeaderTimeout time.Duration `yaml:"read_header_timeout"`
	ReadTimeout       time.Duration `yaml:"read_timeout"`
	WriteTimeout      time.Duration `yaml:"write_timeout"`
	IdleTimeout       time.Duration `yaml:"idle_timeout"`
	ShutdownTimeout   time.Duration `yaml:"shutdown_timeout"`
	MaxBodyBytes      int64         `yaml:"max_body_bytes"`
	MaxImportBytes    int64         `yaml:"max_import_bytes"`
	MaxEventStreams   int           `yaml:"max_event_streams"`
	EventHeartbeat    time.Duration `yaml:"event_heartbeat"`
}

// Database configures the SQLite database.
type Database struct {
	Path        string        `yaml:"path"`
	BusyTimeout time.Duration `yaml:"busy_timeout"`
	// BackupDir holds the nightly backups. It is a directory of its own,
	// so that the backup of an installation by install.sh does not
	// include them.
	BackupDir string `yaml:"backup_dir"`
}

// Logs configures access log ingestion and retention.
type Logs struct {
	PollInterval           time.Duration `yaml:"poll_interval"`
	BatchSize              int           `yaml:"batch_size"`
	BatchInterval          time.Duration `yaml:"batch_interval"`
	MaxLineBytes           int           `yaml:"max_line_bytes"`
	ReadExistingOnFirstRun bool          `yaml:"read_existing_on_first_run"`
	RetentionDays          int           `yaml:"retention_days"`
	RetentionInterval      time.Duration `yaml:"retention_interval"`
}

// Upper limits of the values that can be changed in the web interface.
const (
	maxDays = 36500 // 100 years
	maxRows = 1000  // rows of one page

	maxSessionIdle = 12 * time.Hour
	maxSession     = 7 * 24 * time.Hour
)

// MinAuditDays is the shortest retention of the audit log.
const MinAuditDays = 90

// Audit configures the audit log.
type Audit struct {
	// RetentionDays is 0 to keep all entries, or at least MinAuditDays.
	RetentionDays int `yaml:"retention_days"`
}

// Stats configures the dashboard statistics.
type Stats struct {
	RetentionDays     int             `yaml:"retention_days"`
	RetentionInterval time.Duration   `yaml:"retention_interval"`
	Ranges            []time.Duration `yaml:"ranges"`
	TopN              int             `yaml:"top_n"`
}

// DNS configures reverse lookups of client addresses.
type DNS struct {
	Resolver    string        `yaml:"resolver"`
	Timeout     time.Duration `yaml:"timeout"`
	MinTTL      time.Duration `yaml:"min_ttl"`
	MaxTTL      time.Duration `yaml:"max_ttl"`
	NegativeTTL time.Duration `yaml:"negative_ttl"`
	QueueSize   int           `yaml:"queue_size"`
}

// Mail configures the delivery of notification e-mails through a local
// mail server.
type Mail struct {
	SMTP    string        `yaml:"smtp"` // ip:port, without authentication or TLS
	Timeout time.Duration `yaml:"timeout"`
	// CheckInterval is how often the daily summary checks whether it is
	// due or must be sent again after an error.
	CheckInterval time.Duration `yaml:"check_interval"`
}

// Rules configures temporary rules.
type Rules struct {
	ExpiryCheckInterval time.Duration   `yaml:"expiry_check_interval"`
	TTLChoices          []time.Duration `yaml:"ttl_choices"`
	DefaultTTL          time.Duration   `yaml:"default_ttl"`
	MaxCustomTTL        time.Duration   `yaml:"max_custom_ttl"`
}

// Clients configures client handling.
type Clients struct {
	AutoCreate bool `yaml:"auto_create"`
}

// UI configures presentation.
type UI struct {
	DefaultLanguage string `yaml:"default_language"`
	LocalesDir      string `yaml:"locales_dir"`
	Timezone        string `yaml:"timezone"`
	PageSize        int    `yaml:"page_size"`
	LiveRows        int    `yaml:"live_rows"`
}

// Auth configures authentication.
type Auth struct {
	BcryptCost          int           `yaml:"bcrypt_cost"`
	MinPasswordLength   int           `yaml:"min_password_length"`
	FailureDelay        time.Duration `yaml:"failure_delay"`
	MaxConcurrentChecks int           `yaml:"max_concurrent_checks"`
	// SessionIdle ends a session without activity, SessionMax every session
	// after that time.
	SessionIdle time.Duration `yaml:"session_idle"`
	SessionMax  time.Duration `yaml:"session_max"`
}

// Presets configures the initial preset seed.
type Presets struct {
	SeedFile string `yaml:"seed_file"`
}

// Sandbox configures pledge(2) and unveil(2) on OpenBSD.
type Sandbox struct {
	Enabled bool `yaml:"enabled"`
}

// ModuleConfig enables a compiled-in module and carries its settings.
type ModuleConfig struct {
	Enabled  bool      `yaml:"enabled"`
	Settings yaml.Node `yaml:"settings"`
}

// Common returns c. The configuration of a product inherits it.
func (c Base) Common() Base { return c }

// Defaults returns the values used when a key is omitted. service names the
// files and directories, product is the displayed name.
func Defaults(service, product string) Base {
	data := "/var/db/" + service
	return Base{
		Product: Product{Name: product},
		HTTP: HTTP{
			Listen:            "8443",
			TLS:               true,
			CertFile:          data + "/webui.crt",
			KeyFile:           data + "/webui.key",
			TrustedProxies:    []string{"127.0.0.1"},
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      60 * time.Second,
			IdleTimeout:       120 * time.Second,
			ShutdownTimeout:   10 * time.Second,
			MaxBodyBytes:      1 << 20,
			MaxImportBytes:    5 << 20,
			MaxEventStreams:   32,
			EventHeartbeat:    25 * time.Second,
		},
		Database: Database{Path: data + "/" + service + ".db", BusyTimeout: 30 * time.Second, BackupDir: data + "-backups"},
		Logs: Logs{
			PollInterval:      time.Second,
			BatchSize:         500,
			BatchInterval:     time.Second,
			MaxLineBytes:      64 << 10,
			RetentionDays:     30,
			RetentionInterval: time.Hour,
		},
		Stats: Stats{
			RetentionDays:     365,
			RetentionInterval: time.Hour,
			Ranges:            []time.Duration{24 * time.Hour, 7 * 24 * time.Hour, 30 * 24 * time.Hour},
			TopN:              10,
		},
		Audit: Audit{RetentionDays: 730},
		DNS: DNS{
			Resolver:    "127.0.0.1:53",
			Timeout:     2 * time.Second,
			MinTTL:      5 * time.Minute,
			MaxTTL:      24 * time.Hour,
			NegativeTTL: 15 * time.Minute,
			QueueSize:   1024,
		},
		Mail: Mail{
			SMTP:          "127.0.0.1:25",
			Timeout:       30 * time.Second,
			CheckInterval: 5 * time.Minute,
		},
		Rules: Rules{
			ExpiryCheckInterval: 30 * time.Second,
			TTLChoices:          []time.Duration{time.Hour, 24 * time.Hour, 7 * 24 * time.Hour},
			MaxCustomTTL:        365 * 24 * time.Hour,
		},
		Clients: Clients{AutoCreate: true},
		UI: UI{
			DefaultLanguage: "de",
			LocalesDir:      "",
			Timezone:        "Local",
			PageSize:        100,
			LiveRows:        200,
		},
		Auth: Auth{
			BcryptCost:          12,
			MinPasswordLength:   12,
			FailureDelay:        time.Second,
			MaxConcurrentChecks: 4,
			SessionIdle:         15 * time.Minute,
			SessionMax:          8 * time.Hour,
		},
		Sandbox:      Sandbox{Enabled: true},
		SettingsFile: "/etc/" + service + "/settings/settings.yaml",
	}
}

// Loadable is a pointer to the configuration C of a product, which embeds
// Base.
type Loadable[C any] interface {
	*C
	Validate() error
	setPath(path string)
}

func (c *Base) setPath(path string) { c.Path = path }

// Load reads the YAML file at path, applies it on top of defaults and
// validates the result. Unknown keys are rejected to surface typos early.
func Load[C any, P Loadable[C]](path string, defaults C) (C, error) {
	var none C
	data, err := os.ReadFile(path)
	if err != nil {
		return none, fmt.Errorf("read config: %w", err)
	}
	cfg := P(&defaults)
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
		return none, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return none, fmt.Errorf("config %s: %w", path, err)
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return none, fmt.Errorf("config path: %w", err)
	}
	cfg.setPath(filepath.ToSlash(absolute))
	return defaults, nil
}

// Validate checks all values for consistency.
func (c Base) Validate() error {
	checks := []func() error{
		c.validatePaths,
		c.validateDurations,
		c.validateLimits,
		c.validateNetwork,
	}
	for _, check := range checks {
		if err := check(); err != nil {
			return err
		}
	}
	if _, err := validate.Name(c.Product.Name); err != nil {
		return fmt.Errorf("product.name: %w", err)
	}
	if _, err := validate.Text(c.Product.Footer, 200); err != nil {
		return validate.Field("product.footer", validate.RuleText, 200)
	}
	if c.Auth.BcryptCost < 10 || c.Auth.BcryptCost > 31 {
		return errors.New("auth.bcrypt_cost must be between 10 and 31")
	}
	if c.Auth.MinPasswordLength < 8 || c.Auth.MinPasswordLength > validate.MaxPasswordBytes {
		return validate.Field("auth.min_password_length", validate.RuleRange, 8, validate.MaxPasswordBytes)
	}
	return nil
}

// Directory is a directory the service needs, with the configuration key it
// comes from.
type Directory struct{ Key, Path string }

// CheckEnvironment verifies that the directories of the database and the
// settings file exist.
func (c Base) CheckEnvironment() error {
	return CheckDirectories([]Directory{
		{"database.path (directory)", filepath.Dir(c.Database.Path)},
		{"settings_file (directory)", filepath.Dir(c.SettingsFile)},
	})
}

// CheckDirectories verifies that directories exist on this system. The
// sandbox can only expose paths whose directories exist, so a missing
// directory would otherwise surface as an unveil error.
func CheckDirectories(directories []Directory) error {
	var errs []error
	for _, dir := range directories {
		info, err := os.Stat(dir.Path)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("%s: %w", dir.Key, err))
		case !info.IsDir():
			errs = append(errs, fmt.Errorf("%s: %s is not a directory", dir.Key, dir.Path))
		}
	}
	return errors.Join(errs...)
}

// CheckPaths validates the paths in required, and those in optional that
// are not empty. The map keys are the configuration keys.
func CheckPaths(required, optional map[string]string) error {
	for key, value := range required {
		if err := validate.AbsolutePath(value); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	for key, value := range optional {
		if value == "" {
			continue
		}
		if err := validate.AbsolutePath(value); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	return nil
}

func (c Base) validatePaths() error {
	return CheckPaths(map[string]string{
		"database.path":       c.Database.Path,
		"database.backup_dir": c.Database.BackupDir,
		"settings_file":       c.SettingsFile,
		"http.cert_file":      c.HTTP.CertFile,
		"http.key_file":       c.HTTP.KeyFile,
	}, map[string]string{
		"product.logo_path": c.Product.LogoPath,
		"ui.locales_dir":    c.UI.LocalesDir,
		"presets.seed_file": c.Presets.SeedFile,
	})
}

func (c Base) validateDurations() error {
	positive := map[string]time.Duration{
		"http.read_header_timeout":    c.HTTP.ReadHeaderTimeout,
		"http.read_timeout":           c.HTTP.ReadTimeout,
		"http.write_timeout":          c.HTTP.WriteTimeout,
		"http.idle_timeout":           c.HTTP.IdleTimeout,
		"http.shutdown_timeout":       c.HTTP.ShutdownTimeout,
		"http.event_heartbeat":        c.HTTP.EventHeartbeat,
		"database.busy_timeout":       c.Database.BusyTimeout,
		"logs.poll_interval":          c.Logs.PollInterval,
		"logs.batch_interval":         c.Logs.BatchInterval,
		"logs.retention_interval":     c.Logs.RetentionInterval,
		"stats.retention_interval":    c.Stats.RetentionInterval,
		"dns.timeout":                 c.DNS.Timeout,
		"dns.min_ttl":                 c.DNS.MinTTL,
		"dns.max_ttl":                 c.DNS.MaxTTL,
		"dns.negative_ttl":            c.DNS.NegativeTTL,
		"mail.timeout":                c.Mail.Timeout,
		"mail.check_interval":         c.Mail.CheckInterval,
		"rules.expiry_check_interval": c.Rules.ExpiryCheckInterval,
		"rules.max_custom_ttl":        c.Rules.MaxCustomTTL,
	}
	for key, value := range positive {
		if value <= 0 {
			return validate.Field(key, validate.RulePositive)
		}
	}
	if c.DNS.MinTTL > c.DNS.MaxTTL {
		return errors.New("dns.min_ttl must not exceed dns.max_ttl")
	}
	if c.Auth.FailureDelay < 0 {
		return errors.New("auth.failure_delay must not be negative")
	}
	// The settings page shows whole minutes and hours.
	if d := c.Auth.SessionIdle; d < time.Minute || d > maxSessionIdle || d%time.Minute != 0 {
		return validate.Field("auth.session_idle", validate.RuleRange, 1, int(maxSessionIdle/time.Minute))
	}
	if d := c.Auth.SessionMax; d < time.Hour || d > maxSession || d%time.Hour != 0 {
		return validate.Field("auth.session_max", validate.RuleRange, 1, int(maxSession/time.Hour))
	}
	defaultListed := c.Rules.DefaultTTL == 0
	for _, choice := range c.Rules.TTLChoices {
		if choice <= 0 || choice > c.Rules.MaxCustomTTL || choice%time.Second != 0 {
			return validate.Field("rules.ttl_choices", validate.RuleTTLChoices)
		}
		defaultListed = defaultListed || choice == c.Rules.DefaultTTL
	}
	if !defaultListed {
		return validate.Field("rules.default_ttl", validate.RuleTTLDefault)
	}
	if len(c.Stats.Ranges) == 0 {
		return errors.New("stats.ranges must not be empty")
	}
	for _, statsRange := range c.Stats.Ranges {
		if statsRange <= 0 || statsRange%time.Hour != 0 || statsRange > time.Duration(c.Stats.RetentionDays)*24*time.Hour {
			return errors.New("stats.ranges must be whole hours, positive and not exceed stats.retention_days")
		}
	}
	if _, err := time.LoadLocation(c.UI.Timezone); err != nil {
		return validate.Field("ui.timezone", validate.RuleZone, c.UI.Timezone)
	}
	return nil
}

func (c Base) validateLimits() error {
	positive := map[string]int64{
		"http.max_body_bytes":        c.HTTP.MaxBodyBytes,
		"http.max_import_bytes":      c.HTTP.MaxImportBytes,
		"http.max_event_streams":     int64(c.HTTP.MaxEventStreams),
		"logs.batch_size":            int64(c.Logs.BatchSize),
		"logs.max_line_bytes":        int64(c.Logs.MaxLineBytes),
		"stats.top_n":                int64(c.Stats.TopN),
		"dns.queue_size":             int64(c.DNS.QueueSize),
		"auth.max_concurrent_checks": int64(c.Auth.MaxConcurrentChecks),
	}
	for key, value := range positive {
		if value <= 0 {
			return validate.Field(key, validate.RulePositive)
		}
	}
	for _, limit := range []struct {
		key        string
		value, max int
	}{
		{"logs.retention_days", c.Logs.RetentionDays, maxDays}, {"stats.retention_days", c.Stats.RetentionDays, maxDays},
		{"ui.page_size", c.UI.PageSize, maxRows}, {"ui.live_rows", c.UI.LiveRows, maxRows},
	} {
		if limit.value < 1 || limit.value > limit.max {
			return validate.Field(limit.key, validate.RuleRange, 1, limit.max)
		}
	}
	if c.Audit.RetentionDays != 0 && (c.Audit.RetentionDays < MinAuditDays || c.Audit.RetentionDays > maxDays) {
		return validate.Field("audit.retention_days", validate.RuleZeroOrRange, MinAuditDays, maxDays)
	}
	if c.Stats.TopN > 100 {
		return errors.New("stats.top_n must not exceed 100")
	}
	return nil
}

func (c Base) validateNetwork() error {
	if err := ValidateWebListen(c.HTTP.Listen, c.HTTP.TLS); err != nil {
		return err
	}
	if _, err := netip.ParseAddrPort(c.DNS.Resolver); err != nil {
		return validate.Field("dns.resolver", validate.RuleAddressPort)
	}
	if _, err := netip.ParseAddrPort(c.Mail.SMTP); err != nil {
		return fmt.Errorf("mail.smtp must be ip:port: %w", err)
	}
	for _, proxy := range c.HTTP.TrustedProxies {
		if _, err := netip.ParseAddr(proxy); err != nil {
			return fmt.Errorf("http.trusted_proxies: %w", err)
		}
	}
	return nil
}

// ParseListen reads a listen value: a port for all addresses, or an address
// with its port for each protocol, "192.0.2.1:8443 [2001:db8::1]:8443". With
// a port alone the addresses are nil.
func ParseListen(listen string) (addresses []netip.AddrPort, port int, err error) {
	invalid := errors.New("must be a port or ip:port, one for each protocol with the same port")
	if port, err := strconv.Atoi(listen); err == nil {
		if port < 1 || port > 65535 {
			return nil, 0, invalid
		}
		return nil, port, nil
	}
	for text := range strings.FieldsSeq(listen) {
		a, err := netip.ParseAddrPort(text)
		if err != nil || a.Port() == 0 || a.Addr().Zone() != "" || a.Addr().Is4In6() {
			return nil, 0, invalid
		}
		addresses = append(addresses, a)
	}
	if len(addresses) == 0 || len(addresses) > 2 || strings.Join(strings.Fields(listen), " ") != listen {
		return nil, 0, invalid
	}
	if first, last := addresses[0], addresses[len(addresses)-1]; len(addresses) == 2 &&
		(first.Port() != last.Port() || first.Addr().Is4() == last.Addr().Is4()) {
		return nil, 0, invalid
	}
	return addresses, int(addresses[0].Port()), nil
}

// ValidateWebListen checks the address of the web interface, see
// ParseListen. Without TLS only a loopback address is allowed, because the
// browser sends the credentials with every request.
func ValidateWebListen(listen string, tls bool) error {
	if port, err := strconv.Atoi(listen); err == nil && (port < 1 || port > 65535) {
		return validate.Field("http.listen", validate.RuleRange, 1, 65535)
	}
	addresses, _, err := ParseListen(listen)
	if err != nil {
		return validate.Field("http.listen", validate.RuleListen)
	}
	if !tls && (addresses == nil || slices.ContainsFunc(addresses, func(a netip.AddrPort) bool { return !a.Addr().IsLoopback() })) {
		return validate.Field("http.listen", validate.RuleLoopback)
	}
	return nil
}

// ListenAddresses returns the addresses of a listen value, ":8443" for a port
// alone.
func ListenAddresses(listen string) []string {
	if _, err := strconv.Atoi(listen); err == nil {
		return []string{":" + listen}
	}
	return strings.Fields(listen)
}

// ListenPort returns the port of a valid listen value.
func ListenPort(listen string) string {
	_, port, err := ParseListen(listen)
	if err != nil {
		return ""
	}
	return strconv.Itoa(port)
}
