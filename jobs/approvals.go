package jobs

import (
	"context"
	"log/slog"
	"time"
)

// Approvals are the queries of a product with networks approved for a time.
type Approvals interface {
	CountExpiredNetworks(ctx context.Context, now time.Time) (int64, error)
	EndExpiredNetworks(ctx context.Context, now time.Time) (int64, error)
}

// EndApprovals ends the temporary approvals whose time is over: those of
// networks and those of the product, which count finds and end ends; what
// names them in the log. change runs a change and activates the new
// configuration; it is called only when there is something to end.
func EndApprovals[Q Approvals](q Q, change func(context.Context, func(Q) error) error, what string,
	count, end func(Q, context.Context, time.Time) (int64, error), logger *slog.Logger) func(context.Context) error {
	return func(ctx context.Context) error {
		now := time.Now()
		own, err := count(q, ctx, now)
		if err != nil {
			return err
		}
		networks, err := q.CountExpiredNetworks(ctx, now)
		if err != nil || own+networks == 0 {
			return err
		}
		return change(ctx, func(q Q) error {
			ended, err := end(q, ctx, now)
			if err != nil {
				return err
			}
			networks, err := q.EndExpiredNetworks(ctx, now)
			if err == nil {
				logger.Info("temporary approvals ended", what, ended, "networks", networks)
			}
			return err
		})
	}
}
