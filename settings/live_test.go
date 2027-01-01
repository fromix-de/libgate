package settings_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/settings/settingstest"
)

// TestSaveKeepsChangesOfOthers: of two changes based on the same values the
// second is refused instead of taking back the first.
func TestSaveKeepsChangesOfOthers(t *testing.T) {
	cfg := settingstest.Defaults()
	cfg.SettingsFile = filepath.ToSlash(filepath.Join(t.TempDir(), "settings.yaml"))
	live, _, err := settingstest.Format.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	first, second := live.Common(), live.Common()
	first.Product.Footer, second.Backup.Keep = "first", 3
	if err := live.SaveCommon(first, nil); err != nil {
		t.Fatal(err)
	}
	if err := live.SaveCommon(second, nil); !errors.Is(err, settings.ErrChangedMeanwhile) || !settings.Outdated(err) {
		t.Errorf("second change: %v", err)
	}
	if now := live.Common(); now.Product.Footer != "first" || now.Backup.Keep == 3 {
		t.Errorf("values %+v", now)
	}
	// The file of the partner replaces everything.
	content, err := live.Content()
	if err != nil {
		t.Fatal(err)
	}
	partner, err := settingstest.Format.Decode(content, settingstest.Format.FromConfig(cfg))
	if err != nil {
		t.Fatal(err)
	}
	partner.Product.Footer = "partner"
	if err := live.Save(partner, nil); err != nil || live.Common().Product.Footer != "partner" {
		t.Errorf("values of the partner: %v", err)
	}
}
