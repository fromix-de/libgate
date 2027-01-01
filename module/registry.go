package module

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"regexp"
	"sort"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/fromix-de/libgate/alarm"
	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/sandbox"
	"github.com/fromix-de/libgate/systemdoc"
)

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

var (
	registryMu sync.Mutex
	factories  = map[string]Factory{}
)

// Register makes a module available. It is called from init functions and
// panics on programming errors (invalid or duplicate names).
func Register(name string, factory Factory) {
	registryMu.Lock()
	defer registryMu.Unlock()
	if !namePattern.MatchString(name) {
		panic(fmt.Sprintf("module: invalid module name %q", name))
	}
	if _, exists := factories[name]; exists {
		panic(fmt.Sprintf("module: duplicate module %q", name))
	}
	factories[name] = factory
}

// Set holds the active modules.
type Set struct {
	modules []Module
}

// Load creates and initialises every module enabled in configs.
func Load(configs map[string]config.ModuleConfig, base Env) (*Set, error) {
	names := make([]string, 0, len(configs))
	for name := range configs {
		names = append(names, name)
	}
	sort.Strings(names)
	set := &Set{}
	for _, name := range names {
		settings := configs[name]
		if !settings.Enabled {
			continue
		}
		instance, err := create(name)
		if err != nil {
			return nil, err
		}
		env := base
		env.Logger = base.Logger.With("module", name)
		env.decode = settingsDecoder(settings.Settings)
		if err := instance.Init(env); err != nil {
			return nil, fmt.Errorf("init module %s: %w", name, err)
		}
		set.modules = append(set.modules, instance)
	}
	return set, nil
}

func create(name string) (Module, error) {
	registryMu.Lock()
	factory, ok := factories[name]
	registryMu.Unlock()
	if !ok {
		return nil, fmt.Errorf("module %q is configured but not compiled in", name)
	}
	instance := factory()
	if instance.Name() != name {
		return nil, fmt.Errorf("module registered as %q reports name %q", name, instance.Name())
	}
	return instance, nil
}

func settingsDecoder(node yaml.Node) func(any) error {
	return func(target any) error {
		if node.Kind == 0 {
			return nil
		}
		encoded, err := yaml.Marshal(&node)
		if err != nil {
			return fmt.Errorf("encode module settings: %w", err)
		}
		decoder := yaml.NewDecoder(bytes.NewReader(encoded))
		decoder.KnownFields(true)
		if err := decoder.Decode(target); err != nil {
			return fmt.Errorf("decode module settings: %w", err)
		}
		return nil
	}
}

// Documentation collects the contributions of the modules to the system
// documentation.
func (s *Set) Documentation(r *http.Request, t i18n.Translator) []systemdoc.Contribution {
	if s == nil {
		return nil
	}
	var all []systemdoc.Contribution
	for _, instance := range s.modules {
		if documenter, ok := instance.(Documenter); ok {
			all = append(all, documenter.Documentation(r, t))
		}
	}
	return all
}

// SetOutbound passes the outgoing destinations to the module that manages
// the packet filter. Without such a module (a product without
// gateOS) the operator maintains the rules and nothing happens.
func (s *Set) SetOutbound(ctx context.Context, destinations gatectl.Outbound) error {
	if s == nil {
		return nil
	}
	for _, instance := range s.modules {
		if filter, ok := instance.(PacketFilter); ok {
			return filter.SetOutbound(ctx, destinations)
		}
	}
	return nil
}

// Alarms collects the alarms of the modules. It is safe on a nil set.
func (s *Set) Alarms(ctx context.Context) ([]alarm.Alarm, error) {
	if s == nil {
		return nil, nil
	}
	var all []alarm.Alarm
	var errs []error
	for _, instance := range s.modules {
		if source, ok := instance.(AlarmSource); ok {
			list, err := source.Alarms(ctx)
			all, errs = append(all, list...), append(errs, err)
		}
	}
	return all, errors.Join(errs...)
}

// SettingsTiles collects the tiles of the modules for the overview of the
// settings. It is safe on a nil set.
func (s *Set) SettingsTiles(r *http.Request) []Tile {
	if s == nil {
		return nil
	}
	var tiles []Tile
	for _, instance := range s.modules {
		if tiler, ok := instance.(SettingsTiler); ok {
			tiles = append(tiles, tiler.SettingsTiles(r)...)
		}
	}
	return tiles
}

// Changes collects the unsettled changes of the modules. It is safe on a nil
// set.
func (s *Set) Changes(r *http.Request) (Changes, error) {
	var all Changes
	var errs []error
	if s == nil {
		return all, nil
	}
	for _, instance := range s.modules {
		if reporter, ok := instance.(ChangeReporter); ok {
			c, err := reporter.Changes(r)
			errs = append(errs, err)
			all.Open = append(all.Open, c.Open...)
			if c.Last != nil {
				all.Last = c.Last
			}
		}
	}
	return all, errors.Join(errs...)
}

// Waiting returns the next deadline of a change waiting for a confirmation,
// or the zero time. It is safe on a nil set.
func (s *Set) Waiting() time.Time {
	var next time.Time
	if s == nil {
		return next
	}
	for _, instance := range s.modules {
		if reporter, ok := instance.(ChangeReporter); ok {
			if t := reporter.Waiting(); !t.IsZero() && (next.IsZero() || t.Before(next)) {
				next = t
			}
		}
	}
	return next
}

// Names returns the names of the active modules.
func (s *Set) Names() []string {
	names := make([]string, 0, len(s.modules))
	for _, instance := range s.modules {
		names = append(names, instance.Name())
	}
	return names
}

// RunAll starts all runners and returns when every runner has stopped. The
// first error (other than cancellation) is returned.
func (s *Set) RunAll(ctx context.Context) error {
	var group sync.WaitGroup
	errs := make(chan error, len(s.modules))
	for _, instance := range s.modules {
		runner, ok := instance.(Runner)
		if !ok {
			continue
		}
		group.Add(1)
		go func(name string) {
			defer group.Done()
			if err := runner.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
				errs <- fmt.Errorf("module %s: %w", name, err)
			}
		}(instance.Name())
	}
	group.Wait()
	close(errs)
	return <-errs
}

// NamedRoutes pairs routes with the module that provides them.
type NamedRoutes struct {
	Module string
	Routes []Route
}

// Routes returns the HTTP routes of all modules.
func (s *Set) Routes() []NamedRoutes {
	var result []NamedRoutes
	for _, instance := range s.modules {
		if provider, ok := instance.(RouteProvider); ok {
			result = append(result, NamedRoutes{Module: instance.Name(), Routes: provider.Routes()})
		}
	}
	return result
}

// Translations returns the translation file systems of all modules.
func (s *Set) Translations() []fs.FS {
	var result []fs.FS
	for _, instance := range s.modules {
		if provider, ok := instance.(TranslationProvider); ok {
			result = append(result, provider.Translations())
		}
	}
	return result
}

// SandboxPaths returns the additional paths requested by modules.
func (s *Set) SandboxPaths() []sandbox.Path {
	var result []sandbox.Path
	for _, instance := range s.modules {
		if provider, ok := instance.(SandboxPathProvider); ok {
			result = append(result, provider.SandboxPaths()...)
		}
	}
	return result
}

// UserChanged tells the modules that a user was created, changed or
// deleted. It is safe on a nil set.
func (s *Set) UserChanged(r *http.Request, username string) error {
	if s == nil {
		return nil
	}
	var err error
	for _, instance := range s.modules {
		if observer, ok := instance.(UserObserver); ok {
			err = errors.Join(err, observer.UserChanged(r, username))
		}
	}
	return err
}
