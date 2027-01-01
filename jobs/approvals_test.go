package jobs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

type approvals struct{ own, networks int64 }

func (a *approvals) CountExpiredNetworks(context.Context, time.Time) (int64, error) {
	return a.networks, nil
}

func (a *approvals) EndExpiredNetworks(context.Context, time.Time) (int64, error) {
	ended := a.networks
	a.networks = 0
	return ended, nil
}

func (a *approvals) count(context.Context, time.Time) (int64, error) { return a.own, nil }

func (a *approvals) end(context.Context, time.Time) (int64, error) {
	ended := a.own
	a.own = 0
	return ended, nil
}

func TestEndApprovalsChangesOnlyWhenOneIsOver(t *testing.T) {
	queries := &approvals{}
	changes := 0
	var failure error
	change := func(_ context.Context, fn func(*approvals) error) error {
		changes++
		if failure != nil {
			return failure
		}
		return fn(queries)
	}
	task := EndApprovals(queries, change, "rules", (*approvals).count, (*approvals).end, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, test := range []struct {
		own, networks int64
		changes       int
	}{{0, 0, 0}, {1, 0, 1}, {0, 2, 2}, {3, 1, 3}} {
		queries.own, queries.networks = test.own, test.networks
		if err := task(context.Background()); err != nil {
			t.Fatal(err)
		}
		if changes != test.changes || queries.own+queries.networks != 0 {
			t.Errorf("%+v: %d changes, left %+v", test, changes, *queries)
		}
	}
	queries.own, failure = 1, errors.New("squid rejected the configuration")
	if err := task(context.Background()); !errors.Is(err, failure) {
		t.Errorf("error = %v", err)
	}
}
