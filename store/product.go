package store

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"time"
)

// Product is the store of a product: the core store with queries of the type
// Q, which add the statements of the product to those of the core.
type Product[Q any] struct {
	*Store
	extend func(Queries) Q
}

// OpenProduct opens the database at path like Open. files holds the
// migrations of the product in the folder migrations.
func OpenProduct[Q any](ctx context.Context, path string, busyTimeout time.Duration, files embed.FS,
	extend func(Queries) Q) (*Product[Q], error) {
	migrations, err := fs.Sub(files, "migrations")
	if err != nil {
		return nil, fmt.Errorf("open migrations: %w", err)
	}
	db, err := Open(ctx, path, busyTimeout, Schema{Migrations: migrations})
	if err != nil {
		return nil, err
	}
	return &Product[Q]{Store: db, extend: extend}, nil
}

// Extend adds the statements of the product to core queries, for code shared
// by all products that hands over its transaction.
func (p *Product[Q]) Extend(q Queries) Q { return p.extend(q) }

// Q returns queries that run outside a transaction.
func (p *Product[Q]) Q() Q { return p.extend(p.Store.Q()) }

// InTx runs fn inside a transaction. The transaction is committed when fn
// returns nil and rolled back otherwise.
func (p *Product[Q]) InTx(ctx context.Context, fn func(Q) error) error {
	return p.Store.InTx(ctx, func(q Queries) error { return fn(p.extend(q)) })
}
