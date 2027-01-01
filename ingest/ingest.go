// Package ingest moves the log of the program behind a product into the
// database and to the live view.
package ingest

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/dnsptr"
	"github.com/fromix-de/libgate/events"
	"github.com/fromix-de/libgate/logtail"
	"github.com/fromix-de/libgate/store"
)

// Queries are the queries of a product, which embed store.Queries.
type Queries interface {
	logtail.Meta
	TouchClient(ctx context.Context, address string, seen time.Time, create bool) (store.ClientSeen, error)
}

// Log is the log of a product with entries E and the rows V of its live
// view.
type Log[Q Queries, E, V any] struct {
	Path string
	// Key names the position in the database and the log in messages, for
	// example "access_log".
	Key      string
	Settings config.Logs
	Store    *store.Product[Q]
	Parse    func(line string) (E, error)
	// Origin returns the host an entry comes from and its time. create tells
	// whether the entry adds an unknown host.
	Origin func(E) (address string, at time.Time, create bool)
	// Save stores the entries of a batch and returns the rows to publish.
	// hosts are the known hosts of the batch by address.
	Save   func(ctx context.Context, q Q, entries []E, hosts map[string]store.ClientSeen) ([]V, error)
	Broker *events.Broker[[]V]
	PTR    *dnsptr.Worker
	Logger *slog.Logger
}

// Run reads the log until ctx is cancelled.
func (l *Log[Q, E, V]) Run(ctx context.Context) error {
	batches := logtail.Batches{
		Tailer: &logtail.Tailer{Path: l.Path, PollInterval: l.Settings.PollInterval, MaxLineBytes: l.Settings.MaxLineBytes, Logger: l.Logger},
		Key:    l.Key, Size: l.Settings.BatchSize, Interval: l.Settings.BatchInterval, StartAtEnd: !l.Settings.ReadExistingOnFirstRun}
	return batches.Run(ctx, l.Store.Q(), func(ctx context.Context, lines []logtail.Line) error {
		entries := l.parse(lines)
		var rows []V
		var hosts map[string]store.ClientSeen
		err := l.Store.InTx(ctx, func(q Q) error {
			var err error
			if hosts, err = l.touch(ctx, q, entries); err != nil {
				return err
			}
			if rows, err = l.Save(ctx, q, entries, hosts); err != nil {
				return err
			}
			return batches.Save(ctx, q, lines)
		})
		if err != nil {
			return err
		}
		l.resolve(hosts)
		if len(rows) > 0 {
			l.Broker.Publish(rows)
		}
		return nil
	})
}

func (l *Log[Q, E, V]) parse(lines []logtail.Line) []E {
	entries := make([]E, 0, len(lines))
	for _, line := range lines {
		if entry, err := l.Parse(line.Text); err == nil {
			entries = append(entries, entry)
		}
	}
	if malformed := len(lines) - len(entries); malformed > 0 {
		l.Logger.Warn("skipped malformed log lines", "log", l.Key, "count", malformed)
	}
	return entries
}

// touch stores when the hosts of the entries were last seen and returns the
// known ones.
func (l *Log[Q, E, V]) touch(ctx context.Context, q Q, entries []E) (map[string]store.ClientSeen, error) {
	type origin struct {
		latest time.Time
		create bool
	}
	origins := map[string]origin{}
	for _, entry := range entries {
		address, at, create := l.Origin(entry)
		o := origins[address]
		if at.After(o.latest) {
			o.latest = at
		}
		o.create = o.create || create
		origins[address] = o
	}
	hosts, refused := make(map[string]store.ClientSeen, len(origins)), 0
	for address, o := range origins {
		host, err := q.TouchClient(ctx, address, o.latest, o.create)
		if errors.Is(err, store.ErrNotFound) {
			if o.create {
				refused++
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		hosts[address] = host
	}
	if refused > 0 {
		l.Logger.Warn("too many hosts, new ones are not added to the list", "log", l.Key, "count", refused)
	}
	return hosts, nil
}

// resolve queues the hosts whose name from the DNS has expired.
func (l *Log[Q, E, V]) resolve(hosts map[string]store.ClientSeen) {
	now := time.Now()
	for address, host := range hosts {
		if host.PTRExpiresAt.Before(now) {
			l.PTR.Enqueue(host.ID, address)
		}
	}
}
