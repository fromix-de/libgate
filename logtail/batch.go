package logtail

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/fromix-de/libgate/store"
)

// Meta keeps the position in the database.
type Meta interface {
	GetMeta(ctx context.Context, key string) (string, error)
	SetMeta(ctx context.Context, key, value string) error
}

// Batches hands the lines of a file to a product in batches, so that each
// is stored in one transaction together with the position behind it.
type Batches struct {
	Tailer     *Tailer
	Key        string // of the position, e.g. "access_log"
	Size       int
	Interval   time.Duration // a smaller batch is handed over after it
	StartAtEnd bool          // without a known position
}

// Run calls store for every batch until ctx is cancelled. The function must
// call Save in its transaction. A failed batch is repeated; meanwhile no new
// lines are consumed, so the tailer is throttled instead of losing data.
func (b Batches) Run(ctx context.Context, meta Meta, store func(context.Context, []Line) error) error {
	start, err := b.load(ctx, meta)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	lines := make(chan Line, b.Size)
	tailErr := make(chan error, 1)
	go func() { tailErr <- b.Tailer.Run(ctx, start, b.StartAtEnd, lines) }()
	ticker := time.NewTicker(b.Interval)
	defer ticker.Stop()
	var batch []Line
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-tailErr:
			return fmt.Errorf("tail %s: %w", b.Key, err)
		case line := <-lines:
			batch = append(batch, line)
			if len(batch) < b.Size {
				continue
			}
		case <-ticker.C:
			if len(batch) == 0 {
				continue
			}
		}
		for {
			err := store(ctx, batch)
			if err == nil {
				break
			}
			b.Tailer.Logger.Warn("storing log lines failed, retrying", "log", b.Key, "error", err)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(b.Interval):
			}
		}
		batch = batch[:0]
	}
}

// Save stores the position behind the batch.
func (b Batches) Save(ctx context.Context, meta Meta, batch []Line) error {
	position := batch[len(batch)-1].Position
	if err := meta.SetMeta(ctx, b.Key+".file_id", strconv.FormatUint(position.FileID, 10)); err != nil {
		return err
	}
	return meta.SetMeta(ctx, b.Key+".offset", strconv.FormatInt(position.Offset, 10))
}

func (b Batches) load(ctx context.Context, meta Meta) (Position, error) {
	number := func(name string) (uint64, error) {
		value, err := meta.GetMeta(ctx, b.Key+name)
		if errors.Is(err, store.ErrNotFound) {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		n, err := strconv.ParseUint(value, 10, 63)
		if err != nil {
			return 0, fmt.Errorf("invalid %s in database: %w", b.Key+name, err)
		}
		return n, nil
	}
	fileID, err := number(".file_id")
	if err != nil {
		return Position{}, err
	}
	offset, err := number(".offset")
	return Position{FileID: fileID, Offset: int64(offset)}, err
}
