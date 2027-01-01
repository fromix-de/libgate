// Package jobs runs periodic and background tasks.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// Every runs task immediately and then at every interval until ctx is
// cancelled. Task errors are logged; they do not stop the loop.
func Every(ctx context.Context, interval time.Duration, logger *slog.Logger, name string, task func(context.Context) error) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := task(ctx); err != nil && ctx.Err() == nil {
			logger.Error("periodic task failed", "task", name, "error", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Task is a background task that runs until ctx is cancelled.
type Task func(ctx context.Context) error

// Periodic returns a Task that runs task at every interval, see Every.
func Periodic(interval time.Duration, logger *slog.Logger, name string, task func(context.Context) error) Task {
	return func(ctx context.Context) error { return Every(ctx, interval, logger, name, task) }
}

// RunAll starts all tasks and blocks until ctx is cancelled or a task
// fails, which stops the others. A task that finishes without error (for
// example the module runner when no module has a background task) does not
// stop the others.
func RunAll(ctx context.Context, tasks map[string]Task) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var group sync.WaitGroup
	errs := make(chan error, len(tasks))
	for name, task := range tasks {
		group.Go(func() {
			if err := task(ctx); err != nil && !errors.Is(err, context.Canceled) {
				errs <- fmt.Errorf("%s: %w", name, err)
				cancel()
			}
		})
	}
	group.Wait()
	close(errs)
	var result error
	for err := range errs {
		result = errors.Join(result, err)
	}
	return result
}

// Prune returns a task that removes what is older than retention, which is
// read on every run. what names it in the log.
func Prune(what string, remove func(ctx context.Context, before time.Time) (int64, error), retention func() time.Duration,
	logger *slog.Logger) func(context.Context) error {
	return func(ctx context.Context) error {
		removed, err := remove(ctx, time.Now().Add(-retention()))
		if err == nil && removed > 0 {
			logger.Info("old "+what+" removed", "count", removed)
		}
		return err
	}
}
