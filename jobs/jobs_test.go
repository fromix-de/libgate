package jobs

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"
)

func TestRunAllStopsAllTasksOnAnError(t *testing.T) {
	failure := errors.New("failed")
	stopped := false
	err := RunAll(context.Background(), map[string]Task{
		"done":    func(context.Context) error { return nil },
		"broken":  func(context.Context) error { return failure },
		"waiting": func(ctx context.Context) error { <-ctx.Done(); stopped = true; return ctx.Err() },
	})
	if !errors.Is(err, failure) || errors.Is(err, context.Canceled) || !stopped {
		t.Errorf("error = %v, stopped = %v", err, stopped)
	}
}

func TestPrune(t *testing.T) {
	retention, failure := 48*time.Hour, error(nil)
	var age time.Duration
	task := Prune("entries", func(_ context.Context, before time.Time) (int64, error) {
		age = time.Since(before)
		return 1, failure
	}, func() time.Duration { return retention }, slog.New(slog.DiscardHandler))
	for _, retention = range []time.Duration{48 * time.Hour, 24 * time.Hour} { // read on every run
		if err := task(t.Context()); err != nil || age < retention || age > retention+time.Minute {
			t.Errorf("removed entries older than %v, %v, want %v", age, err, retention)
		}
	}
	failure = errors.New("locked")
	if err := task(t.Context()); !errors.Is(err, failure) {
		t.Errorf("error = %v", err)
	}
}
