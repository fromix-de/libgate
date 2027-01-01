package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/fromix-de/libgate/store"
)

const (
	// AuditInterval is the time between two cleanups of the audit log.
	AuditInterval = 24 * time.Hour
	// actionPrune is the action of those entries.
	actionPrune = "audit.prune"
)

// PruneAudit deletes audit entries older than days, which is read on every
// run; 0 keeps all of them. The newest entry among the actions that start
// with one of keep stays: reports name its time as the latest change. The
// cleanup is recorded in the audit log, except when it only removed records
// of earlier cleanups.
func PruneAudit(db *store.Store, days func() int, keep []string, logger *slog.Logger) func(context.Context) error {
	return func(ctx context.Context) error {
		limit := days()
		if limit == 0 {
			return nil
		}
		now := time.Now()
		before := now.AddDate(0, 0, -limit)
		return db.InTx(ctx, func(q store.Queries) error {
			records, err := q.DeleteAuditBefore(ctx, before, actionPrune, nil)
			if err != nil {
				return err
			}
			removed, err := q.DeleteAuditBefore(ctx, before, "", keep)
			if err != nil || removed == 0 {
				return err
			}
			logger.Info("old audit entries removed", "count", removed+records)
			return q.AddAudit(ctx, store.AuditEntry{Time: now, Username: store.SystemUser, Action: actionPrune,
				Details: fmt.Sprintf("entries=%d older_than=%s", removed, before.UTC().Format(time.RFC3339))})
		})
	}
}
