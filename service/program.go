package service

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/jobs"
	"github.com/fromix-de/libgate/notify"
	"github.com/fromix-de/libgate/product"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/store"
)

// Queries are the statements of a product that the common tasks need.
type Queries interface {
	DeleteStatsBefore(ctx context.Context, cutoff time.Time) (int64, error)
}

// Product describes the service of a product with the settings V, the
// configuration C and the database queries Q.
type Product[V settings.ProductSettings[V, C], C settings.ProductConfig, Q Queries] struct {
	Info     product.Info
	Version  string
	Settings settings.Format[V, C]
	// Open opens the database, Texts loads the texts of the product with
	// those of the core (see i18n.Load).
	Open  func(ctx context.Context, path string, busyTimeout time.Duration) (*store.Product[Q], error)
	Texts func(extraDir, fallback string) (*i18n.Catalog, error)
	// Summary returns the source of the anomalies and the daily e-mail.
	Summary func(*store.Product[Q], *settings.Live[V, C]) notify.Source
	// Build adds the parts of the product and starts the web interface.
	Build func(context.Context, *Service, *store.Product[Q], *settings.Live[V, C]) error
	// PolicyActions are the audit entries that document the policy and are
	// kept longer (see jobs.PruneAudit).
	PolicyActions []string
}

// OpenStore opens the database of cfg for the command line.
func (p Product[V, C, Q]) OpenStore(ctx context.Context, cfg C) (*store.Store, error) {
	db, err := p.open(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return db.Store, nil
}

func (p Product[V, C, Q]) open(ctx context.Context, cfg C) (*store.Product[Q], error) {
	database := cfg.Common().Database
	return p.Open(ctx, database.Path, database.BusyTimeout)
}

// Serve runs the service until ctx is cancelled.
func (p Product[V, C, Q]) Serve(ctx context.Context, cfg C, logger *slog.Logger) (err error) {
	db, err := p.open(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	db.LogAudit(logger)
	live, created, err := p.Settings.Load(cfg)
	if err != nil {
		return err
	}
	if created {
		logger.Info("settings file created from config.yaml", "path", live.Path())
	}
	base := live.CommonConfig()
	catalog, err := p.Texts(base.UI.LocalesDir, base.UI.DefaultLanguage)
	if err != nil {
		return err
	}
	s, err := New(Parts{Info: p.Info, Version: p.Version, Config: base, Settings: live, Store: db.Store, Catalog: catalog,
		Summary: p.Summary(db, live), Logger: logger})
	if err != nil {
		return err
	}
	s.Every(base.Stats.RetentionInterval, "stats-retention", jobs.Prune("statistics", db.Q().DeleteStatsBefore,
		s.Days(func(cfg config.Base) int { return cfg.Stats.RetentionDays }), logger))
	if err := p.Build(ctx, s, db, live); err != nil {
		return err
	}
	return s.Run(ctx, p.PolicyActions)
}
