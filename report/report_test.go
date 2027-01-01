package report

import (
	"bytes"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fromix-de/libgate/i18n"
)

func TestReportHasCoverSectionsAndFooters(t *testing.T) {
	catalog, err := i18n.Load(fstest.MapFS{}, "", "en")
	if err != nil {
		t.Fatal(err)
	}
	meta := Meta{Product: "testGate", Version: "1.0", Hostname: "host01", GeneratedBy: "auditor",
		GeneratedAt: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC), Location: time.UTC}
	builder := New("Test report", meta, Palette{}, catalog.Translator("en"))
	builder.Cover(Cover{Figures: []Figure{{Value: 3, Label: "Sources"}}, Details: [][2]string{{"State", "active"}}, Intro: "Intro"})
	builder.NewPage()
	builder.Section("1. Sources", "All sources")
	builder.Item("web01", "192.0.2.1")
	builder.Text("No targets")
	var out bytes.Buffer
	if err := builder.Write(&out, "Footer host01"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"(Test report)", "(testGate 1.0)", "(2026-12-09 12:00 by auditor)", "(3)", "(Sources)", "(active)",
		"(1. Sources)", "(web01)", "(192.0.2.1)", "(No targets)", "(Footer host01)", "(Page 1 of 2)", "(Page 2 of 2)"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report misses %s", want)
		}
	}
}
