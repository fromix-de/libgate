package webui

import (
	"html/template"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fromix-de/libgate/i18n"
)

func TestEditTableRowBody(t *testing.T) {
	page := Page{templates: template.Must(template.New("details").Parse(`<p>{{.}}</p>`))}
	html, err := page.EditTable(EditTable{ID: "list", Columns: []EditColumn{{Label: "Name"}}, Rows: []EditRow{
		{ID: "a", Verb: "Manage", Cells: []EditCell{{Text: "first"}}, Body: &EditBody{Template: "details", Data: "<b>"}},
		{ID: "b", Verb: "Manage", Cells: []EditCell{{Text: "second"}}, Body: &EditBody{Template: "details", Data: "x", Open: true}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<tbody class="row" id="a">`, `<tbody class="row unfolded" id="b">`, `aria-expanded="false">Manage`,
		`aria-expanded="true">Manage`, `<p>&lt;b&gt;</p>`, `<td colspan="2">`} {
		if !strings.Contains(string(html), want) {
			t.Errorf("table misses %s:\n%s", want, html)
		}
	}
	if _, err := page.EditTable(EditTable{Rows: []EditRow{{Body: &EditBody{Template: "unknown"}}}}); err == nil {
		t.Error("an unknown template was not reported")
	}
}

func TestEditTableDirect(t *testing.T) {
	catalog, err := i18n.Load(fstest.MapFS{}, "", "en")
	if err != nil {
		t.Fatal(err)
	}
	page := Page{L: catalog.Translator("en"), CSRF: "token"}
	html, err := page.EditTable(EditTable{ID: "list", Direct: true, Columns: []EditColumn{{Label: "Name"}},
		Rows: []EditRow{{Cells: []EditCell{{Text: "first", Link: "/one"}}, Remove: &EditForm{Path: "/list/1/delete", Confirm: "Sure?"}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<a href="/one">first</a>`, `action="/list/1/delete" data-confirm="Sure?"`,
		`name="csrf_token" value="token"`} {
		if !strings.Contains(string(html), want) {
			t.Errorf("table misses %s:\n%s", want, html)
		}
	}
	if strings.Contains(string(html), "_draft") || strings.Contains(string(html), "data-draft") {
		t.Error("a direct table must not use the draft")
	}
}

func TestEditTableLabeled(t *testing.T) {
	catalog, err := i18n.Load(fstest.MapFS{}, "", "en")
	if err != nil {
		t.Fatal(err)
	}
	page := Page{L: catalog.Translator("en"), CSRF: "token"}
	html, err := page.EditTable(EditTable{ID: "list", Action: "/list", Labeled: true, Columns: []EditColumn{{Label: "Name"}},
		Rows: []EditRow{{Edit: &EditForm{Key: "list 1"}, Notes: []string{"a note"},
			Cells: []EditCell{{Fields: []EditField{{Name: "host", Label: "Host", Value: "a"}, {Name: "port", Label: "Port", Value: "1"}}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<tr class="edit labeled"><td colspan="2">`, `<label for="form-list-0-port">Port</label>`,
		`id="form-list-0-port" form="form-list-0"`, "<p>a note</p>", `data-row-edit="form-list-0"`} {
		if !strings.Contains(string(html), want) {
			t.Errorf("table misses %s:\n%s", want, html)
		}
	}
}
