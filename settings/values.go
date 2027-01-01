// Package settings holds the values that can be changed in the web
// interface. They live in their own YAML file (settings_file in
// config.yaml), which the service may write; config.yaml itself stays
// read-only for the service.
//
// On the first start the file is created from the values in config.yaml.
// From then on the settings file wins for these keys.
//
// This package has the values every product shares. A product embeds Values
// in its own values and adds its sections to the file.
package settings

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/directory"
	"github.com/fromix-de/libgate/validate"
	"gopkg.in/yaml.v3"
)

// Values are the common settings that can be changed at runtime.
type Values struct {
	Product   ProductValues
	UI        UIValues
	Rules     RuleValues
	Clients   ClientValues
	Retention RetentionValues
	Auth      AuthValues
	Directory directory.Config
	Web       WebValues
	DNS       DNSValues
	Notify    NotifyValues
	Backup    BackupValues

	Documentation DocumentationValues

	// revision tells Live.Save which values these are based on; 0 for values
	// that did not come from Live.
	revision uint64
}

// DNSValues configure the reverse lookups of client addresses.
type DNSValues struct {
	Resolver string // ip:port of the DNS server
}

// WebValues configure the address of the web interface.
type WebValues struct {
	Listen string
}

// ProductValues are branding values. The product name is set in
// config.yaml only.
type ProductValues struct {
	Footer string
}

// UIValues are presentation values.
type UIValues struct {
	DefaultLanguage string
	Timezone        string
	PageSize        int
	LiveRows        int
}

// RuleValues configure lifetimes of rules.
type RuleValues struct {
	TTLChoices   []time.Duration
	DefaultTTL   time.Duration
	MaxCustomTTL time.Duration
}

// ClientValues configure host handling.
type ClientValues struct {
	AutoCreate bool
}

// RetentionValues configure how long data is kept.
type RetentionValues struct {
	LogDays   int
	StatsDays int
	AuditDays int // 0 keeps all entries
}

// AuthValues configure passwords and sessions.
type AuthValues struct {
	MinPasswordLength int
	SessionIdle       time.Duration
	SessionMax        time.Duration
}

// FromConfig takes the values from config.yaml. events are the
// notification events of the product.
func FromConfig(cfg config.Base, events []string) Values {
	return Values{
		Product:   ProductValues{Footer: cfg.Product.Footer},
		UI:        UIValues{DefaultLanguage: cfg.UI.DefaultLanguage, Timezone: cfg.UI.Timezone, PageSize: cfg.UI.PageSize, LiveRows: cfg.UI.LiveRows},
		Rules:     RuleValues{TTLChoices: slices.Clone(cfg.Rules.TTLChoices), DefaultTTL: cfg.Rules.DefaultTTL, MaxCustomTTL: cfg.Rules.MaxCustomTTL},
		Clients:   ClientValues{AutoCreate: cfg.Clients.AutoCreate},
		Retention: RetentionValues{LogDays: cfg.Logs.RetentionDays, StatsDays: cfg.Stats.RetentionDays, AuditDays: cfg.Audit.RetentionDays},
		Auth:      AuthValues{MinPasswordLength: cfg.Auth.MinPasswordLength, SessionIdle: cfg.Auth.SessionIdle, SessionMax: cfg.Auth.SessionMax},
		Directory: directory.Defaults(),
		Web:       WebValues{Listen: cfg.HTTP.Listen},
		DNS:       DNSValues{Resolver: cfg.DNS.Resolver},
		Notify:    DefaultNotify(events),
		Backup:    DefaultBackup(),
	}
}

// Common returns v. The values of a product inherit it.
func (v Values) Common() Values { return v }

// WithLocal returns v with those values of node that belong to one node only
// and are not shared by the nodes of a pair: the address of the web interface
// and where the system stands.
func (v Values) WithLocal(node Values) Values {
	v.Web.Listen = node.Web.Listen
	v.Documentation.Location = node.Documentation.Location
	return v
}

// ApplyTo writes the values into cfg.
func (v Values) ApplyTo(cfg *config.Base) {
	cfg.Product.Footer = v.Product.Footer
	cfg.UI.DefaultLanguage, cfg.UI.Timezone = v.UI.DefaultLanguage, v.UI.Timezone
	cfg.UI.PageSize, cfg.UI.LiveRows = v.UI.PageSize, v.UI.LiveRows
	cfg.Rules.TTLChoices = slices.Clone(v.Rules.TTLChoices)
	cfg.Rules.DefaultTTL, cfg.Rules.MaxCustomTTL = v.Rules.DefaultTTL, v.Rules.MaxCustomTTL
	cfg.Clients.AutoCreate = v.Clients.AutoCreate
	cfg.Logs.RetentionDays, cfg.Stats.RetentionDays = v.Retention.LogDays, v.Retention.StatsDays
	cfg.Audit.RetentionDays = v.Retention.AuditDays
	cfg.Auth.MinPasswordLength = v.Auth.MinPasswordLength
	cfg.Auth.SessionIdle, cfg.Auth.SessionMax = v.Auth.SessionIdle, v.Auth.SessionMax
	cfg.HTTP.Listen = v.Web.Listen
	cfg.DNS.Resolver = v.DNS.Resolver
}

// Validate checks the values that are not part of config.yaml; the product
// validates the others by applying them to its configuration. languages
// lists the available interface languages, nil skips that check; events are
// the notification events of the product.
func (v Values) Validate(languages, events []string) error {
	if languages != nil && !slices.Contains(languages, v.UI.DefaultLanguage) {
		return validate.Field("ui.default_language", validate.RuleOneOf, v.UI.DefaultLanguage)
	}
	if err := v.Notify.Validate(events); err != nil {
		return err
	}
	if err := v.Backup.Validate(); err != nil {
		return err
	}
	if err := v.Directory.Validate(); err != nil {
		return err
	}
	return v.Documentation.Validate()
}

// GeneralSections and ServiceSections are the common sections of the
// settings file. A product embeds both in its file layout, with its own
// sections between them. Durations are written as strings ("24h") so that
// the file stays readable.
type GeneralSections struct {
	Product struct {
		Footer string `yaml:"footer"`
	} `yaml:"product"`
	UI struct {
		DefaultLanguage string `yaml:"default_language"`
		Timezone        string `yaml:"timezone"`
		PageSize        int    `yaml:"page_size"`
		LiveRows        int    `yaml:"live_rows"`
	} `yaml:"ui"`
	Rules struct {
		TTLChoices   []string `yaml:"ttl_choices"`
		DefaultTTL   string   `yaml:"default_ttl"`
		MaxCustomTTL string   `yaml:"max_custom_ttl"`
	} `yaml:"rules"`
	Clients struct {
		AutoCreate bool `yaml:"auto_create"`
	} `yaml:"clients"`
	Logs struct {
		RetentionDays int `yaml:"retention_days"`
	} `yaml:"logs"`
	Stats struct {
		RetentionDays int `yaml:"retention_days"`
	} `yaml:"stats"`
	Audit struct {
		RetentionDays int `yaml:"retention_days"`
	} `yaml:"audit"`
	Auth struct {
		MinPasswordLength int    `yaml:"min_password_length"`
		SessionIdle       string `yaml:"session_idle"`
		SessionMax        string `yaml:"session_max"`
	} `yaml:"auth"`
}

// ServiceSections follow the product's own sections, see GeneralSections.
type ServiceSections struct {
	HTTP struct {
		Listen string `yaml:"listen"`
	} `yaml:"http"`
	DNS struct {
		Resolver string `yaml:"resolver"`
	} `yaml:"dns"`
	Notify NotifyValues `yaml:"notifications"`
	Backup BackupValues `yaml:"backup"`

	Directory     directory.Config    `yaml:"directory"`
	Documentation DocumentationValues `yaml:"documentation"`
}

// Sections returns the sections of the settings file for v.
func (v Values) Sections() (GeneralSections, ServiceSections) {
	var g GeneralSections
	g.Product.Footer = v.Product.Footer
	g.UI.DefaultLanguage, g.UI.Timezone, g.UI.PageSize, g.UI.LiveRows = v.UI.DefaultLanguage, v.UI.Timezone, v.UI.PageSize, v.UI.LiveRows
	for _, choice := range v.Rules.TTLChoices {
		g.Rules.TTLChoices = append(g.Rules.TTLChoices, FormatDuration(choice))
	}
	g.Rules.DefaultTTL, g.Rules.MaxCustomTTL = FormatDuration(v.Rules.DefaultTTL), FormatDuration(v.Rules.MaxCustomTTL)
	g.Clients.AutoCreate = v.Clients.AutoCreate
	g.Logs.RetentionDays, g.Stats.RetentionDays = v.Retention.LogDays, v.Retention.StatsDays
	g.Audit.RetentionDays = v.Retention.AuditDays
	g.Auth.MinPasswordLength = v.Auth.MinPasswordLength
	g.Auth.SessionIdle, g.Auth.SessionMax = FormatDuration(v.Auth.SessionIdle), FormatDuration(v.Auth.SessionMax)
	s := ServiceSections{Notify: v.Notify, Backup: v.Backup, Directory: v.Directory, Documentation: v.Documentation}
	s.HTTP.Listen = v.Web.Listen
	s.DNS.Resolver = v.DNS.Resolver
	return g, s
}

// FromSections returns the values of the sections. Missing lifetimes and
// sessions keep those of defaults.
func FromSections(g GeneralSections, s ServiceSections, defaults Values) (Values, error) {
	v := Values{
		Product:   ProductValues{Footer: g.Product.Footer},
		UI:        UIValues{DefaultLanguage: g.UI.DefaultLanguage, Timezone: g.UI.Timezone, PageSize: g.UI.PageSize, LiveRows: g.UI.LiveRows},
		Clients:   ClientValues{AutoCreate: g.Clients.AutoCreate},
		Retention: RetentionValues{LogDays: g.Logs.RetentionDays, StatsDays: g.Stats.RetentionDays, AuditDays: g.Audit.RetentionDays},
		Auth:      AuthValues{MinPasswordLength: g.Auth.MinPasswordLength, SessionIdle: defaults.Auth.SessionIdle, SessionMax: defaults.Auth.SessionMax},
		Directory: s.Directory,
		Web:       WebValues{Listen: s.HTTP.Listen},
		DNS:       DNSValues{Resolver: s.DNS.Resolver},
		Notify:    s.Notify,
		Backup:    s.Backup,

		Documentation: s.Documentation,
	}
	if g.Rules.TTLChoices == nil {
		v.Rules.TTLChoices = slices.Clone(defaults.Rules.TTLChoices)
	}
	for _, text := range g.Rules.TTLChoices {
		choice, err := time.ParseDuration(text)
		if err != nil {
			return Values{}, fmt.Errorf("rules.ttl_choices: %w", err)
		}
		v.Rules.TTLChoices = append(v.Rules.TTLChoices, choice)
	}
	var err error
	if v.Rules.DefaultTTL, err = time.ParseDuration(g.Rules.DefaultTTL); err != nil {
		return Values{}, fmt.Errorf("rules.default_ttl: %w", err)
	}
	if v.Rules.MaxCustomTTL, err = time.ParseDuration(g.Rules.MaxCustomTTL); err != nil {
		return Values{}, fmt.Errorf("rules.max_custom_ttl: %w", err)
	}
	for _, session := range []struct {
		key, text string
		value     *time.Duration
	}{{"auth.session_idle", g.Auth.SessionIdle, &v.Auth.SessionIdle}, {"auth.session_max", g.Auth.SessionMax, &v.Auth.SessionMax}} {
		if session.text == "" {
			continue
		}
		if *session.value, err = time.ParseDuration(session.text); err != nil {
			return Values{}, fmt.Errorf("%s: %w", session.key, err)
		}
	}
	return v, nil
}

// FormatDuration writes a duration without trailing zero units ("24h",
// "90m", "0s").
func FormatDuration(d time.Duration) string {
	text := d.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}

const header = `# %[1]s settings, written by the web interface (Settings).
# Only the keys below are allowed here; all other values stay in config.yaml.
# Edits by hand are possible; restart %[1]s afterwards.
`

// encodeFile returns the content of a settings file with the layout file.
func encodeFile(product string, file any) ([]byte, error) {
	var buffer bytes.Buffer
	fmt.Fprintf(&buffer, header, product)
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(file); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// decodeFile reads data into file, which holds the defaults. Unknown keys
// are rejected.
func decodeFile(data []byte, file any) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(file); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}
