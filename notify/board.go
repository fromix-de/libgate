package notify

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/fromix-de/libgate/alarm"
	"github.com/fromix-de/libgate/store"
)

// Board keeps the alarms a periodic check found last, and records them as
// events of the daily summary.
type Board struct {
	mu   sync.Mutex
	list []alarm.Alarm
}

// Report replaces the alarms with those found at now.
func (b *Board) Report(ctx context.Context, q store.Queries, now time.Time, list []alarm.Alarm) error {
	b.mu.Lock()
	b.list = list
	b.mu.Unlock()
	var errs []error
	for _, a := range list {
		errs = append(errs, q.RecordSystemEvent(ctx, a.Event, a.Detail, now))
	}
	return errors.Join(errs...)
}

// Alarms is an AlarmSource.
func (b *Board) Alarms(context.Context) ([]alarm.Alarm, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.list), nil
}
