package sharedstate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/fromix-de/libgate/store"
)

// metaUndo holds the settings file from before an adoption until the
// database has stored the new state. The settings file is not part of the
// transaction: Recover takes it back if the service stopped in between.
const metaUndo = "pair.settings_undo"

// Content is a pointer to the state T of a product: a struct with JSON tags.
// Entries refer to each other by name and address, because the database ids
// differ between the nodes.
type Content[T, Q any] interface {
	*T
	// Settle removes what has expired and brings the entries into a fixed
	// order.
	Settle(now time.Time) error
	// Check validates every value like the web interface does.
	Check() error
	// SettingsFile is a settings file without the values of one node.
	SettingsFile() string
	// Write stores the state in place of the present one.
	Write(ctx context.Context, q Q, now time.Time) error
}

// Queries are the queries of a product, which embed store.Queries.
type Queries interface{ Core() store.Queries }

// Values are the settings of a product.
type Values[V any] interface {
	// WithLocal returns the values with those of one node from local.
	WithLocal(local V) V
}

// Settings are the current settings, settings.Live.
type Settings[V any] interface {
	Values() V
	Save(values V, languages []string) error
	Encode(V) ([]byte, error)
	Decode([]byte) (V, error)
}

// Applier applies changes of the policy, see package activate.
type Applier[Q any] interface {
	Hold(fn func() error) error
	Change(ctx context.Context, fn func(Q) error) error
	Sync(ctx context.Context) error
}

// Product connects a product with queries Q, settings V and content T to the
// exchange of package pairstate.
type Product[Q Queries, V Values[V], T any, C Content[T, Q]] struct {
	Store    *store.Product[Q]
	Settings Settings[V]
	Applier  Applier[Q]
	// NotActivated is the error of a state that was stored, but that the
	// program of the product did not load.
	NotActivated error
	Languages    []string
	// Read collects the state visible to q, settled at now.
	Read func(ctx context.Context, q Q, values V, now time.Time) (C, error)
	// Prepare runs before a state is adopted; optional.
	Prepare func(ctx context.Context) error
}

// Hold runs fn while no change is applied.
func (p Product[Q, V, T, C]) Hold(fn func() error) error { return p.Applier.Hold(fn) }

// Export returns the shared state.
func (p Product[Q, V, T, C]) Export(ctx context.Context, q store.Queries, now time.Time) (json.RawMessage, error) {
	content, err := p.Read(ctx, p.Store.Extend(q), p.Settings.Values(), now)
	if err != nil {
		return nil, err
	}
	return json.Marshal(content)
}

// decode reads content strictly.
func (p Product[Q, V, T, C]) decode(data json.RawMessage) (C, error) {
	content := C(new(T))
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(content); err != nil {
		return content, fmt.Errorf("read shared state: %w", err)
	}
	return content, nil
}

// Settle returns content without expired entries.
func (p Product[Q, V, T, C]) Settle(data json.RawMessage, now time.Time) (json.RawMessage, error) {
	content, err := p.decode(data)
	if err != nil {
		return nil, err
	}
	if err := content.Settle(now); err != nil {
		return nil, err
	}
	return json.Marshal(content)
}

// Adopt replaces the shared state. The program of the product checks the
// resulting configuration before anything is stored.
func (p Product[Q, V, T, C]) Adopt(ctx context.Context, data json.RawMessage, now time.Time, within func(store.Queries) error) (bool, error) {
	content, err := p.decode(data)
	if err != nil {
		return false, err
	}
	expected, err := p.Settle(data, now)
	if err != nil {
		return false, err
	}
	if err := content.Check(); err != nil {
		return false, err
	}
	if p.Prepare != nil {
		if err := p.Prepare(ctx); err != nil {
			return false, err
		}
	}
	before := p.Settings.Values()
	values, err := p.Settings.Decode([]byte(content.SettingsFile()))
	if err != nil {
		return false, fmt.Errorf("shared settings: %w", err)
	}
	values = values.WithLocal(before)
	undo, err := p.Settings.Encode(before)
	if err != nil {
		return false, err
	}
	if err := p.Store.Q().Core().SetMeta(ctx, metaUndo, string(undo)); err != nil {
		return false, err
	}

	saved := false
	err = p.Applier.Change(ctx, func(q Q) error {
		if err := within(q.Core()); err != nil {
			return err
		}
		if err := content.Write(ctx, q, now); err != nil {
			return err
		}
		if err := q.Core().DeleteMeta(ctx, metaUndo); err != nil {
			return err
		}
		// The generated configuration may depend on the settings as well.
		if err := p.Settings.Save(values, p.Languages); err != nil {
			return fmt.Errorf("shared settings: %w", err)
		}
		saved = true
		// The result must be the state of the partner to the last byte.
		// Otherwise the nodes would take the difference for a change.
		result, err := p.Export(ctx, q.Core(), now)
		if err != nil {
			return err
		}
		if !bytes.Equal(result, expected) {
			return errors.New("the state can not be reproduced on this node")
		}
		return nil
	})
	if err == nil || errors.Is(err, p.NotActivated) {
		return true, err
	}
	// Taking back must not depend on a cancelled context.
	ctx = context.WithoutCancel(ctx)
	if saved {
		if undoErr := p.Recover(ctx); undoErr != nil {
			return false, errors.Join(err, undoErr)
		}
		return false, errors.Join(err, p.Applier.Sync(ctx))
	}
	return false, errors.Join(err, p.Store.Q().Core().DeleteMeta(ctx, metaUndo))
}

// Recover takes back the settings of an adoption that did not finish. At the
// start it must run before the configuration is applied for the first time.
func (p Product[Q, V, T, C]) Recover(ctx context.Context) error {
	q := p.Store.Q().Core()
	text, err := q.GetMeta(ctx, metaUndo)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	values, err := p.Settings.Decode([]byte(text))
	if err != nil {
		return fmt.Errorf("take back the settings: %w", err)
	}
	if err := p.Settings.Save(values, nil); err != nil {
		return fmt.Errorf("take back the settings: %w", err)
	}
	return q.DeleteMeta(ctx, metaUndo)
}
