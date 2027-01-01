package webui

import (
	"bytes"
	"html/template"
)

// Rarely needed settings stand folded at the end of a page:
//
//	<details class="advanced">{{.Advanced}} … </details>
//
// What a reader must not miss stays outside: switches of the protection,
// access lists, the state of certificates and warnings. A field names its
// standard in data-default (for a switch "1" or ""); app.js then counts the
// fields that differ from it in the heading. It unfolds the part when it has
// values of the draft, a refused field or a word searched for.
var advancedHead = template.Must(template.New("advanced").Parse(
	`<summary><span>{{.L.T "settings.advanced"}}</span> <span class="note" data-advanced-note data-none="{{.L.T "settings.advanced_none"}}" data-single="{{.L.T "settings.advanced_one"}}" data-many="{{.L.T "settings.advanced_many"}}"></span></summary>`))

// Advanced renders the heading of the folded part of a settings page.
func (p Page) Advanced() (template.HTML, error) {
	var out bytes.Buffer
	err := advancedHead.Execute(&out, p)
	return template.HTML(out.String()), err // escaped by html/template
}
