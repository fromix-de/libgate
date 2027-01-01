// Package settingstest provides a product with nothing but the common
// settings, for the tests of the core.
package settingstest

import (
	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/settings"
)

// Events are the notification events of the test product.
var Events = []string{settings.EventNewHosts, "busy", "backup", "broken"}

// Config and Values are the configuration and settings of the test product.
type (
	Config struct {
		config.Base `yaml:",inline"`
	}
	Values struct{ settings.Values }
)

// WithCommon returns v with other common values.
func (v Values) WithCommon(common settings.Values) Values { return Values{common} }

// ApplyTo writes the values into cfg.
func (v Values) ApplyTo(cfg *Config) { v.Values.ApplyTo(&cfg.Base) }

// Validate checks the values together with the configuration.
func (v Values) Validate(base Config, languages []string) error {
	// The files are in temporary folders, whose paths are not valid on
	// every system.
	base.SettingsFile, base.Database.Path, base.Database.BackupDir = "/settings.yaml", "/test.db", "/backup"
	v.ApplyTo(&base)
	if err := base.Base.Validate(); err != nil {
		return err
	}
	return v.Values.Validate(languages, Events)
}

type file struct {
	settings.GeneralSections `yaml:",inline"`
	settings.ServiceSections `yaml:",inline"`
}

func toFile(v Values) file {
	general, service := v.Sections()
	return file{general, service}
}

// Format reads and writes the settings file of the test product.
var Format = settings.NewFormat("testGate",
	func(cfg Config) Values { return Values{settings.FromConfig(cfg.Base, Events)} }, toFile,
	func(f file, defaults Values) (Values, error) {
		common, err := settings.FromSections(f.GeneralSections, f.ServiceSections, defaults.Values)
		return Values{common}, err
	})

// Defaults returns the default configuration of the test product.
func Defaults() Config { return Config{config.Defaults("testgate", "testGate")} }

// New returns settings without a file.
func New(values settings.Values) (*settings.Live[Values, Config], error) {
	return Format.NewLive(Defaults(), Values{values})
}
