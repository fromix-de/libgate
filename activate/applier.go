package activate

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/fromix-de/libgate/alarm"
)

// Status describes the outcome of the most recent apply.
type Status struct {
	LastApplied time.Time
	LastError   string
	Event       string // kind of the system event of LastError
	ErrorAt     time.Time
}

// Config connects an Applier to a product. Q is the product's type for
// database queries.
type Config[Q any] struct {
	// InTx runs fn in a database transaction.
	InTx func(ctx context.Context, fn func(Q) error) error
	// Install generates the configuration from the state visible to q and
	// installs it with a Writer. It reports whether files were written.
	Install func(ctx context.Context, q Q) (bool, error)
	// NotActivated is the error of the Target for installed files the
	// program did not load. Such a change is stored nevertheless.
	NotActivated error
	// Event returns the kind of the system event that tells of a failure,
	// Record stores it.
	Event  func(error) string
	Record func(ctx context.Context, kind, detail string, at time.Time) error
	Logger *slog.Logger
}

// Applier serialises all changes of the generated configuration.
type Applier[Q any] struct {
	config Config[Q]
	now    func() time.Time

	mu     sync.Mutex
	status Status
}

// NewApplier creates an Applier.
func NewApplier[Q any](config Config[Q]) *Applier[Q] {
	return &Applier[Q]{config: config, now: time.Now}
}

// Change runs mutate in a transaction, regenerates the configuration from
// the resulting state and commits only if the program accepts it. If it
// accepts the files but can not load them, the change is committed and the
// error is returned and recorded in Status. A change that has begun is
// finished even if ctx is cancelled: program and database must not differ.
func (a *Applier[Q]) Change(ctx context.Context, mutate func(Q) error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	filesWritten := false
	var applyErr error
	err := a.config.InTx(ctx, func(q Q) error {
		if err := mutate(q); err != nil {
			return err
		}
		filesWritten, applyErr = a.config.Install(ctx, q)
		if errors.Is(applyErr, a.config.NotActivated) {
			return nil
		}
		return applyErr
	})
	if err != nil && filesWritten {
		// The commit failed after new files were installed: bring the files
		// back in line with the database state that is actually stored.
		if syncErr := a.resync(ctx); syncErr != nil {
			a.fail(ctx, syncErr)
			return errors.Join(err, syncErr)
		}
		return err
	}
	if applyErr != nil {
		a.fail(ctx, applyErr)
		return applyErr
	}
	if err != nil {
		return err
	}
	a.succeed()
	return nil
}

func (a *Applier[Q]) resync(ctx context.Context) error {
	return a.config.InTx(ctx, func(q Q) error {
		_, err := a.config.Install(ctx, q)
		return err
	})
}

// Sync regenerates the configuration from the current database state. It is
// used at startup and when temporary entries expire.
func (a *Applier[Q]) Sync(ctx context.Context) error {
	return a.Change(ctx, func(Q) error { return nil })
}

// Run executes action while no change is applied, for example a restart of
// the program, and records its outcome in Status. Like Change it finishes
// what it has begun.
func (a *Applier[Q]) Run(ctx context.Context, action func(context.Context) error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	if err := action(ctx); err != nil {
		a.fail(ctx, err)
		return err
	}
	a.succeed()
	return nil
}

// Hold runs action while no change is applied and leaves Status alone, for
// example to read a consistent state.
func (a *Applier[Q]) Hold(action func() error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return action()
}

// Status returns the outcome of the most recent apply.
func (a *Applier[Q]) Status() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status
}

// Alarms returns the failure of the last apply.
func (a *Applier[Q]) Alarms(context.Context) ([]alarm.Alarm, error) {
	status := a.Status()
	if status.LastError == "" {
		return nil, nil
	}
	return []alarm.Alarm{{Event: status.Event, Detail: status.LastError}}, nil
}

// fail keeps err as the current status and records it as a system event for
// the daily notification.
func (a *Applier[Q]) fail(ctx context.Context, err error) {
	a.config.Logger.Error("applying the configuration failed", "error", err)
	a.status.LastError, a.status.Event, a.status.ErrorAt = err.Error(), a.config.Event(err), a.now()
	if err := a.config.Record(ctx, a.status.Event, a.status.LastError, a.status.ErrorAt); err != nil {
		a.config.Logger.Error("recording the system event failed", "kind", a.status.Event, "error", err)
	}
}

func (a *Applier[Q]) succeed() {
	a.status = Status{LastApplied: a.now()}
}
