package module

import (
	"io"
	"log/slog"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/fromix-de/libgate/config"
)

type testModule struct {
	settings struct {
		Text string `yaml:"text"`
	}
}

func (m *testModule) Name() string { return "testmod" }

func (m *testModule) Init(env Env) error { return env.DecodeSettings(&m.settings) }

func init() {
	Register("testmod", func() Module { return &testModule{} })
}

func settingsNode(t *testing.T, text string) yaml.Node {
	t.Helper()
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(text), &node); err != nil {
		t.Fatal(err)
	}
	return *node.Content[0]
}

func baseEnv() Env {
	return Env{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func TestLoadEnabledModule(t *testing.T) {
	configs := map[string]config.ModuleConfig{
		"testmod": {Enabled: true, Settings: settingsNode(t, "text: example")},
	}
	set, err := Load(configs, baseEnv())
	if err != nil {
		t.Fatal(err)
	}
	if len(set.modules) != 1 || set.modules[0].(*testModule).settings.Text != "example" {
		t.Fatalf("modules = %v", set.Names())
	}
}

func TestLoadErrors(t *testing.T) {
	cases := map[string]struct {
		configs map[string]config.ModuleConfig
	}{
		"unknown module":  {map[string]config.ModuleConfig{"missing": {Enabled: true}}},
		"unknown setting": {map[string]config.ModuleConfig{"testmod": {Enabled: true, Settings: settingsNode(t, "typo: 1")}}},
	}
	for name, tc := range cases {
		if _, err := Load(tc.configs, baseEnv()); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestDisabledModuleIsNotLoaded(t *testing.T) {
	set, err := Load(map[string]config.ModuleConfig{"testmod": {Enabled: false}}, baseEnv())
	if err != nil || len(set.Names()) != 0 {
		t.Fatalf("names = %v, err = %v", set.Names(), err)
	}
}

func TestRegisterRejectsInvalidNames(t *testing.T) {
	for _, name := range []string{"Bad", "testmod", "with-dash"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Register(%q) did not panic", name)
				}
			}()
			Register(name, func() Module { return &testModule{} })
		}()
	}
}
