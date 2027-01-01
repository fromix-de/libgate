package settings

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"
	"time"

	"github.com/fromix-de/libgate/atomicfile"
	"github.com/fromix-de/libgate/config"
)

// ErrChangedOnDisk is returned by Save when the file was edited by hand
// since it was loaded.
var ErrChangedOnDisk = errors.New("settings file was changed on disk")

// ErrChangedMeanwhile is returned by Save when somebody else saved other
// values since these were read.
var ErrChangedMeanwhile = errors.New("the settings were changed by somebody else in the meantime")

// Outdated reports whether Save refused values because newer ones exist.
func Outdated(err error) bool {
	return errors.Is(err, ErrChangedOnDisk) || errors.Is(err, ErrChangedMeanwhile)
}

// ProductConfig is the configuration of a product: config.Base embedded in
// its own type.
type ProductConfig interface{ Common() config.Base }

// ProductSettings are the values of a product: Values embedded in its own
// type V, for the configuration C.
type ProductSettings[V any, C ProductConfig] interface {
	Common() Values
	WithCommon(Values) V
	ApplyTo(*C)
	Validate(base C, languages []string) error
}

// Format reads and writes the settings file of a product.
type Format[V ProductSettings[V, C], C ProductConfig] struct {
	FromConfig func(C) V
	Encode     func(V) ([]byte, error)
	Decode     func(data []byte, defaults V) (V, error)
}

// NewFormat returns the format with the YAML layout F. product is named in
// the file. Keys missing in a file keep the values of the defaults; unknown
// keys are rejected.
func NewFormat[F any, V ProductSettings[V, C], C ProductConfig](product string, fromConfig func(C) V, toFile func(V) F,
	fromFile func(file F, defaults V) (V, error)) Format[V, C] {
	return Format[V, C]{
		FromConfig: fromConfig,
		Encode:     func(values V) ([]byte, error) { return encodeFile(product, toFile(values)) },
		Decode: func(data []byte, defaults V) (V, error) {
			file := toFile(defaults)
			if err := decodeFile(data, &file); err != nil {
				var none V
				return none, err
			}
			return fromFile(file, defaults)
		},
	}
}

// Store is the access of the product independent services to the settings.
type Store interface {
	Common() Values
	CheckCommon(values Values, languages []string) error
	SaveCommon(values Values, languages []string) error
	CommonConfig() config.Base
	CommonBase() config.Base
	Location() *time.Location
	Path() string
	Content() ([]byte, error)
}

// Live holds the current values and the file they are stored in. It is
// safe for concurrent use.
type Live[V ProductSettings[V, C], C ProductConfig] struct {
	path   string
	base   C
	format Format[V, C]
	saving sync.Mutex // one Save at a time

	mu       sync.RWMutex
	values   V
	config   C
	location *time.Location
	hash     [sha256.Size]byte
}

// Load reads the settings file of cfg. When it does not exist yet it is
// created from the values in cfg. The returned Live yields cfg with the
// settings applied.
func (format Format[V, C]) Load(cfg C) (*Live[V, C], bool, error) {
	path := cfg.Common().SettingsFile
	live := &Live[V, C]{path: path, base: cfg, format: format}
	data, err := os.ReadFile(path)
	created := false
	var values V
	switch {
	case errors.Is(err, fs.ErrNotExist):
		values = format.FromConfig(cfg)
		if data, err = format.Encode(values); err != nil {
			return nil, false, err
		}
		if err := atomicfile.Write(path, data, 0o640); err != nil {
			return nil, false, fmt.Errorf("create settings file: %w", err)
		}
		created = true
	case err != nil:
		return nil, false, fmt.Errorf("read settings file: %w", err)
	default:
		if values, err = format.Decode(data, format.FromConfig(cfg)); err != nil {
			return nil, false, fmt.Errorf("settings file %s: %w", path, err)
		}
	}
	if err := values.Validate(cfg, nil); err != nil {
		return nil, false, fmt.Errorf("settings file %s: %w", path, err)
	}
	if err := live.set(values, sha256.Sum256(data)); err != nil {
		return nil, false, err
	}
	return live, created, nil
}

// Peek returns cfg with the values of an existing settings file applied,
// without creating the file. Command line tools use it, so that a tool run
// as root never creates the file with the wrong owner.
func (format Format[V, C]) Peek(cfg C) (C, error) {
	path := cfg.Common().SettingsFile
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("read settings file: %w", err)
	}
	values, err := format.Decode(data, format.FromConfig(cfg))
	if err != nil {
		return cfg, fmt.Errorf("settings file %s: %w", path, err)
	}
	values.ApplyTo(&cfg)
	return cfg, nil
}

// NewLive returns a Live without a file, for tests and tools.
func (format Format[V, C]) NewLive(cfg C, values V) (*Live[V, C], error) {
	live := &Live[V, C]{base: cfg, format: format}
	return live, live.set(values, [sha256.Size]byte{})
}

func (l *Live[V, C]) set(values V, hash [sha256.Size]byte) error {
	merged := l.base
	values.ApplyTo(&merged)
	location, err := time.LoadLocation(values.Common().UI.Timezone)
	if err != nil {
		return fmt.Errorf("ui.timezone: %w", err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	common := values.Common()
	common.revision = l.values.Common().revision + 1
	l.values, l.config, l.location, l.hash = values.WithCommon(common), merged, location, hash
	return nil
}

// Values returns the current values.
func (l *Live[V, C]) Values() V {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.values
}

// Config returns config.yaml with the current settings applied.
func (l *Live[V, C]) Config() C {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.config
}

// Location returns the configured time zone.
func (l *Live[V, C]) Location() *time.Location {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.location
}

// Path returns the settings file.
func (l *Live[V, C]) Path() string { return l.path }

// Base returns config.yaml without the settings.
func (l *Live[V, C]) Base() C { return l.base }

// Defaults are the values of config.yaml, the standard of the settings.
func (l *Live[V, C]) Defaults() V { return l.format.FromConfig(l.base) }

// Encode returns the file content for values.
func (l *Live[V, C]) Encode(values V) ([]byte, error) { return l.format.Encode(values) }

// Decode reads file content; missing keys have the values of config.yaml.
func (l *Live[V, C]) Decode(data []byte) (V, error) {
	return l.format.Decode(data, l.format.FromConfig(l.base))
}

// Check validates values like Save without writing them.
func (l *Live[V, C]) Check(values V, languages []string) error {
	return values.Validate(l.base, languages)
}

// Save validates values, writes them to the file and makes them current.
// It refuses to overwrite a file that was edited since it was loaded and
// values that were saved since these were read. Values from elsewhere, such
// as the partner of a pair, replace the current ones.
func (l *Live[V, C]) Save(values V, languages []string) error {
	l.saving.Lock()
	defer l.saving.Unlock()
	l.mu.RLock()
	expected, current := l.hash, l.values.Common().revision
	l.mu.RUnlock()
	if l.path != "" {
		content, err := os.ReadFile(l.path)
		if err != nil {
			return fmt.Errorf("read settings file: %w", err)
		}
		if sha256.Sum256(content) != expected {
			return ErrChangedOnDisk
		}
	}
	if revision := values.Common().revision; revision != 0 && revision != current {
		return ErrChangedMeanwhile
	}
	if err := l.Check(values, languages); err != nil {
		return err
	}
	data, err := l.format.Encode(values)
	if err != nil {
		return err
	}
	if l.path != "" {
		if err := atomicfile.Write(l.path, data, 0o640); err != nil {
			return fmt.Errorf("write settings file: %w", err)
		}
	}
	return l.set(values, sha256.Sum256(data))
}

// Common returns the current common values.
func (l *Live[V, C]) Common() Values { return l.Values().Common() }

// CheckCommon validates the current values with other common values.
func (l *Live[V, C]) CheckCommon(values Values, languages []string) error {
	return l.Check(l.Values().WithCommon(values), languages)
}

// SaveCommon is Save for the common values. With a product value saved since
// values were read, their revision is outdated as well.
func (l *Live[V, C]) SaveCommon(values Values, languages []string) error {
	return l.Save(l.Values().WithCommon(values), languages)
}

// CommonConfig returns the common part of Config.
func (l *Live[V, C]) CommonConfig() config.Base { return l.Config().Common() }

// CommonBase returns the common part of Base.
func (l *Live[V, C]) CommonBase() config.Base { return l.base.Common() }

// Content returns the current file content.
func (l *Live[V, C]) Content() ([]byte, error) {
	if l.path == "" {
		return l.format.Encode(l.Values())
	}
	return os.ReadFile(l.path)
}
