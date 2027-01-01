package cli

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/product"
	"github.com/fromix-de/libgate/store"
)

type testConfig struct{ config.Base }

func (c testConfig) Common() config.Base   { return c.Base }
func (testConfig) CheckEnvironment() error { return errors.New("environment checked") }

// TestProgramChoosesTheAction: every line names the error of the one function
// it must reach.
func TestProgramChoosesTheAction(t *testing.T) {
	const path = "/etc/testgate/config.yaml"
	program := Program[testConfig]{
		Info: product.Info{Name: "testGate", Service: "testgate"},
		Load: func(got string) (testConfig, error) {
			if got == "missing" {
				return testConfig{}, errors.New("no configuration")
			}
			return testConfig{}, nil
		},
		Peek: func(c testConfig) (testConfig, error) { return c, nil },
		Open: func(ctx context.Context, _ testConfig) (*store.Store, error) {
			return store.Open(ctx, filepath.Join(t.TempDir(), "test.db"), time.Second, store.Schema{})
		},
		Helper: func(_ testConfig, action string, _ io.Reader, _ io.Writer) error {
			return errors.New("helper " + action)
		},
		Tools: []Tool{{Name: "tool", Run: func(io.Reader, io.Writer) error { return errors.New("tool ran") }}},
		Serve: func(context.Context, testConfig, *slog.Logger) error { return errors.New("served") },
	}
	for args, want := range map[string]string{
		"-config missing":                "no configuration",
		"-config missing -tool":          "tool ran",
		"-config " + path + " tls apply": "helper apply",
		"-config " + path + " tls":       `unknown command "tls"`,
		"-config " + path + " rm x":      `unknown command "rm x"`,
		"-config " + path + " tls a b":   `unknown command "tls a b"`,
		"-check-config":                  "environment checked",
		"-reset-second-factor nobody":    "nobody",
	} {
		if err := program.run(strings.Fields(args)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %v, want %q", args, err, want)
		}
	}
	if err := program.run([]string{"-version"}); err != nil {
		t.Error(err)
	}
}
