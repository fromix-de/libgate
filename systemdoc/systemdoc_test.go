package systemdoc

import (
	"bytes"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/redact"
	"github.com/fromix-de/libgate/report"
)

func render(t *testing.T, d Document) string {
	t.Helper()
	catalog, err := i18n.Load(fstest.MapFS{}, "", "en")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	meta := report.Meta{Product: "testGate", Version: "1", Hostname: "host1", GeneratedBy: "admin",
		GeneratedAt: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC), Location: time.UTC}
	if err := Render(&out, d, meta, report.Palette{}, catalog.Translator("en")); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestRenderPlatform(t *testing.T) {
	d := Document{ID: "DOK-1", Operator: Operator{Name: "Agency", Classification: "RESTRICTED"}, Contributions: []Contribution{{
		Platform: true, Gaps: []string{"ntpd: down"},
		Parts: []Part{{Chapter: Network, Write: func(w *Writer) {
			w.Topic("Interfaces", "")
			w.Grid([]Column{{Title: "Name", Width: 1}}, [][]string{{"em0"}})
			// Fill pages, so that later chapters move.
			w.Preformatted(strings.Repeat("line\n", 200), 7, w.Palette().Text)
		}}},
		// A contribution that did not hide the secret itself.
		Files: []redact.File{{Path: "/etc/a.conf", Content: "password: S3cr3t\n"}},
	}}}
	content := render(t, d)
	for _, want := range []string{"(2.1  Interfaces)", "(em0)", "RESTRICTED", "ntpd: down", "(12.1  /etc/a.conf)", "(Agency)"} {
		if !strings.Contains(content, want) {
			t.Errorf("document misses %q", want)
		}
	}
	for _, unwanted := range []string{"S3cr3t", "without gateOS"} {
		if strings.Contains(content, unwanted) {
			t.Errorf("document contains %q", unwanted)
		}
	}
	if again := render(t, d); again != content {
		t.Error("the same content gives another document")
	}
}

func TestRenderNamesMissingPlatform(t *testing.T) {
	if content := render(t, Document{ID: "DOK-1"}); !strings.Contains(content, "without gateOS") {
		t.Error("missing platform is not named")
	}
}

// TestContentsPages compares the pages of the table of contents with the
// pages the headings are on.
func TestContentsPages(t *testing.T) {
	d := Document{Contributions: []Contribution{{Platform: true, Parts: []Part{
		{Chapter: Overview, Write: func(w *Writer) {
			for range 60 {
				w.Topic("Topic", "intro")
				w.Text(strings.Repeat("text ", 300))
			}
		}},
	}}}}
	catalog, err := i18n.Load(fstest.MapFS{}, "", "en")
	if err != nil {
		t.Fatal(err)
	}
	meta := report.Meta{Location: time.UTC}
	first := d.layout(nil, meta, report.Palette{}, catalog.Translator("en"))
	second := d.layout(first.entries, meta, report.Palette{}, catalog.Translator("en"))
	if second.offset < 3 || len(second.entries) != 60+len(Chapters) {
		t.Fatalf("offset %d, %d entries", second.offset, len(second.entries))
	}
	for i := range first.entries {
		if first.entries[i] != second.entries[i] {
			t.Errorf("entry %d moved: %+v, %+v", i, first.entries[i], second.entries[i])
		}
	}
}

func TestProductTable(t *testing.T) {
	const own = `
edition: IT-Grundschutz-Kompendium, Edition 2023
version: 9999-01-01
modules:
  - id: OPS.1.1.5
    title: Protokollierung
    requirements:
      - {id: A3, level: B, chapters: [logging], system: {de: s, en: s}, operator: {de: o, en: o}}
  - id: DER.1
    title: Detektion
    requirements:
      - {id: A6, level: S, chapters: [logging], system: {de: s, en: s}, operator: {de: o, en: o}}
`
	table, err := ProductTable([]byte(own), "de", "en")
	if err != nil {
		t.Fatal(err)
	}
	if table.Version != "9999-01-01" || table.Modules[len(table.Modules)-1].ID != "DER.1" {
		t.Errorf("version %s, last module %s", table.Version, table.Modules[len(table.Modules)-1].ID)
	}
	for _, m := range table.Modules {
		if m.ID == "OPS.1.1.5" && (m.Requirements[0].ID != "A3" || m.Requirements[1].ID != "A4") {
			t.Errorf("order: %+v", m.Requirements)
		}
	}
	for name, bad := range map[string]string{"twice": strings.Replace(own, "id: A3", "id: A4", 1), "edition": strings.Replace(own, "2023", "2022", 1)} {
		if _, err := ProductTable([]byte(bad), "de", "en"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseTable(t *testing.T) {
	const good = `
edition: E
version: 1
modules:
  - id: A.1
    title: T
    requirements:
      - {id: A1, level: B, chapters: [network], system: {en: s}, operator: {en: o}}
      - {id: A2, level: H, platform: true, chapters: [files], system: {en: only-platform}, operator: {en: o}}
`
	table, err := ParseTable([]byte(good), "en")
	if err != nil {
		t.Fatal(err)
	}
	content := render(t, Document{Contributions: []Contribution{{Baseline: table}}})
	if !strings.Contains(content, "(A.1.A1)") || strings.Contains(content, "only-platform") || !strings.Contains(content, "without guarantee") {
		t.Error("table is not written as expected")
	}
	for name, bad := range map[string]string{
		"language": good, "chapter": strings.Replace(good, "network", "nothing", 1), "level": strings.Replace(good, "level: B", "level: X", 1),
		"twice": strings.Replace(good, "id: A2", "id: A1", 1), "key": good + "other: 1\n", "empty": "edition: E\nversion: 1\n",
	} {
		languages := []string{"en"}
		if name == "language" {
			languages = append(languages, "de")
		}
		if _, err := ParseTable([]byte(bad), languages...); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
