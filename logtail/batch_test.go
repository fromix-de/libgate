package logtail

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/fromix-de/libgate/store"
)

type metaMap map[string]string

func (m metaMap) GetMeta(_ context.Context, key string) (string, error) {
	if v, ok := m[key]; ok {
		return v, nil
	}
	return "", store.ErrNotFound
}

func (m metaMap) SetMeta(_ context.Context, key, value string) error {
	m[key] = value
	return nil
}

// TestBatches: a failed batch is repeated, and a new run resumes behind the
// last stored one.
func TestBatches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	appendText(t, path, "a\nb\nc\n")
	b := Batches{Tailer: &Tailer{Path: path, PollInterval: time.Millisecond, MaxLineBytes: 100, Logger: slog.New(slog.DiscardHandler)},
		Key: "log", Size: 2, Interval: 5 * time.Millisecond}
	meta := metaMap{}
	run := func(want int) (got []string) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		failed := false
		err := b.Run(ctx, meta, func(ctx context.Context, batch []Line) error {
			if !failed {
				failed = true
				return errors.New("database is locked")
			}
			for _, line := range batch {
				got = append(got, line.Text)
			}
			if len(got) >= want {
				defer cancel()
			}
			return b.Save(ctx, meta, batch)
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("run: %v", err)
		}
		return got
	}
	if got := run(3); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("first run: %q", got)
	}
	appendText(t, path, "d\n")
	if got := run(1); !slices.Equal(got, []string{"d"}) {
		t.Errorf("second run: %q", got)
	}
	meta["log.offset"] = "x"
	if err := b.Run(context.Background(), meta, nil); err == nil {
		t.Error("invalid position accepted")
	}
}
