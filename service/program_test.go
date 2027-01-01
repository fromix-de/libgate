package service

import (
	"context"
	"embed"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fromix-de/libgate/activate"
	"github.com/fromix-de/libgate/anomaly"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/notify"
	"github.com/fromix-de/libgate/product"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/settings/settingstest"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/webui"
)

//go:embed testdata/*.json
var texts embed.FS

type queries struct{ store.Queries }

func (queries) DeleteStatsBefore(context.Context, time.Time) (int64, error) { return 0, nil }

type summary struct{}

func (summary) Indicators(context.Context, time.Time) ([]anomaly.Indicator, error) { return nil, nil }
func (summary) DescribeHost(i18n.Translator, string, anomaly.Host) string          { return "" }
func (summary) DescribeEvent(i18n.Translator, store.SystemEvent, func(time.Time) string) string {
	return ""
}
func (summary) Example(time.Time) ([]notify.Finding, []store.SystemEvent) { return nil, nil }

type live = settings.Live[settingstest.Values, settingstest.Config]

// TestServeRunsUntilItIsCancelled starts a product with nothing of its own.
func TestServeRunsUntilItIsCancelled(t *testing.T) {
	dir := t.TempDir()
	cfg := settingstest.Defaults()
	cfg.Path = filepath.Join(dir, "config.yaml")
	cfg.SettingsFile = filepath.Join(dir, "settings.yaml")
	cfg.Database.Path = filepath.Join(dir, "test.db")
	cfg.Database.BackupDir = filepath.Join(dir, "backup")
	cfg.HTTP.Listen, cfg.HTTP.TLS = freeAddress(t), false
	cfg.Sandbox.Enabled = false
	if err := os.WriteFile(cfg.Path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	files := filepath.Join(dir, "web")
	for _, name := range []string{"templates", "static"} {
		if err := os.MkdirAll(filepath.Join(files, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ran := make(chan struct{})
	failure := errors.New("the product does not start")
	program := Product[settingstest.Values, settingstest.Config, queries]{
		Info: product.Info{Name: "testGate", Service: "testgate"}, Version: "1.2.3", Settings: settingstest.Format,
		Open: func(ctx context.Context, path string, busyTimeout time.Duration) (*store.Product[queries], error) {
			return store.OpenProduct(ctx, path, busyTimeout, embed.FS{}, func(q store.Queries) queries { return queries{q} })
		},
		Texts:   func(extraDir, fallback string) (*i18n.Catalog, error) { return i18n.Load(texts, extraDir, fallback) },
		Summary: func(*store.Product[queries], *live) notify.Source { return summary{} },
		Build:   func(context.Context, *Service, *store.Product[queries], *live) error { return failure },
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := program.Serve(ctx, cfg, logger); !errors.Is(err, failure) {
		t.Fatalf("error = %v, want that of Build", err)
	}

	program.Build = func(_ context.Context, s *Service, _ *store.Product[queries], _ *live) error {
		page := webui.Product{Info: s.Info, Files: os.DirFS(files)}
		if err := s.Load(page, func() activate.Status { return activate.Status{} }, module.Env{}); err != nil {
			return err
		}
		s.Background("product", func(ctx context.Context) error {
			close(ran)
			<-ctx.Done()
			return nil
		})
		return s.Start(func(common webui.Deps) Web { return bare{webui.NewServer(common)} })
	}
	done := make(chan error, 1)
	go func() { done <- program.Serve(ctx, cfg, logger) }()
	select {
	case <-ran:
	case err := <-done:
		t.Fatalf("the service ended early: %v", err)
	case <-time.After(20 * time.Second):
		t.Fatal("the task of the product did not start")
	}
	if _, err := os.Stat(cfg.SettingsFile); err != nil {
		t.Errorf("the settings file was not created: %v", err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("error at the end = %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the service did not end")
	}
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

type bare struct{ *webui.Server }

func (bare) Handler() (http.Handler, error) { return http.NotFoundHandler(), nil }
