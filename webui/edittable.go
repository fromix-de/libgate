package webui

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// EditTable is the table of all settings that are lists: every row shows
// its values, turns into a form in place, and its changes go to the draft. A
// page names columns, rows and allowed actions only; showing, editing,
// adding, removing and marking what is in the draft happens here and in the
// part "Tables of settings" of app.js.
//
// With Form the whole table is one form whose controls are always visible.
// A row with a Body opens to show details and forms of any kind below it.
// With Direct rows are only removed, and at once instead of through the
// draft: for lists outside the settings.
type EditTable struct {
	ID      string // unique on the page
	Action  string // path of the forms
	Columns []EditColumn
	Rows    []EditRow
	New     *EditRow  // row to add, its Verb is the text of the button
	Form    *EditForm // the table is one form
	Effect  string    // with Form: shown with every change
	Direct  bool
	// Labeled shows the fields of a row to edit one by one with their labels
	// below the row, for rows with more fields than the columns have room for.
	Labeled bool
}

// EditColumn is a column with its share of the width: 15, 20, 25, 30 or 40.
type EditColumn struct {
	Label string
	Width int
}

// EditRow is one row. Edit and Remove have the same key: a row is in the
// draft once.
type EditRow struct {
	Cells      []EditCell
	Edit       *EditForm // nil: the row cannot be edited
	Verb       string    // button for Edit, "" for "Edit"
	Remove     *EditForm // nil: the row cannot be removed
	RemoveVerb string
	Fresh      bool     // Edit sets up something new: the review lists all values
	Muted      bool     // not in use
	Notes      []string // shown while the row is edited
	Do         *EditAction
	Body       *EditBody // instead of Edit
	ID         string    // of a row with a Body, for links to it
}

// EditBody is what a row opens to: a template of the page with its data.
type EditBody struct {
	Template string
	Data     any
	Open     bool // from the start, for a row that needs attention
}

// EditAction is a button that acts at once after the password, not through
// the draft.
type EditAction struct {
	Path, Verb string
	Question   string // of the dialog that asks for the password
	Hidden     []EditValue
}

// EditForm is what a form sends beside its visible fields.
type EditForm struct {
	Key    string // names the entry of the draft
	Title  string // its heading in the review
	Hidden []EditValue
	// With Direct: the path instead of that of the table, and the question
	// before the form is sent.
	Path, Confirm string
}

// EditValue is a value without a control.
type EditValue struct{ Name, Value string }

// RemoveEntry marks a form that removes its entry. Its other fields begin
// with old_: the review names them in the title instead of listing them as
// new values.
var RemoveEntry = EditValue{Name: "kind", Value: "remove"}

// Removes reports whether the form carries RemoveEntry.
func Removes(r *http.Request) bool { return r.PostFormValue(RemoveEntry.Name) == RemoveEntry.Value }

// EntryValue reads a field that names the entry to add, change or remove.
func EntryValue(r *http.Request, name string) string {
	if Removes(r) {
		name = "old_" + name
	}
	return r.PostFormValue(name)
}

// EditCell is one cell: a text, or fields that show their values and turn
// into controls while the row is edited.
type EditCell struct {
	Text   string
	Mono   bool
	Link   string // page the text leads to
	Detail string // second line
	Mark   string // "on", "off" or "bad": a dot before the text
	Title  string // meaning of the dot
	Badge  string // before the text
	Empty  string // shown as a warning when there is no value
	None   string // shown instead of a dash when there is no value
	Level  string // "17%": a bar with the text
	Fields []EditField
	// Show returns the text for the values of the row, those of the draft
	// included, for cells that follow from other ones.
	Show func(url.Values) string
}

// EditField is a control.
type EditField struct {
	Name, Label, Value string
	Placeholder        string
	MaxLength          int
	Required           bool
	Pattern, Hint      string       // the HTML attributes pattern and title
	Options            []EditOption // a selection instead of a text
	Multiple           bool         // any number of the options, those in Values
	Values             []string
	When               string // "name=value" or "name!=value": condition on another field
	Else               string // text shown when the condition is not met
	Together           *EditTogether
}

// EditOption is a choice. Silent leaves its label out of the shown row, for
// a kind whose value says enough. Effect tells what follows from the choice.
type EditOption struct {
	Value, Label string
	Disabled     bool
	Silent       bool
	Effect       string
}

// EditTogether couples two fields at one value: they take and leave it only
// together, Enter and Leave tell so.
type EditTogether struct{ Field, Value, Enter, Leave string }

var editTable = template.Must(template.ParseFS(templateFiles, "templates/edittable.html"))

// editTableView is what the template shows.
type editTableView struct {
	EditTable
	Page    Page
	Rows    []editRowView
	Add     *editRowView
	Draft   *draftView // with Form
	FormID  string
	Columns int
	Heads   []EditColumn
	Actions bool // a row has buttons
}

type editRowView struct {
	EditRow
	Table   *editTableView
	FormID  string
	Draft   *draftView
	Removed bool
	New     bool
	Cells   []editCellView
	Content template.HTML // of the Body
}

type editCellView struct {
	EditCell
	Label  string // heading of the column, for narrow screens
	FormID string
	Shown  string
}

// editControlView is a field with the form it belongs to.
type editControlView struct {
	EditField
	FormID string
}

// ControlID connects the control with its label.
func (v editControlView) ControlID() string { return v.FormID + "-" + v.Name }

// Control prepares a field for its template.
func (v editCellView) Control(f EditField) editControlView { return editControlView{f, v.FormID} }

// EditTable renders t with the state of the draft.
func (p Page) EditTable(t EditTable) (template.HTML, error) {
	v := &editTableView{EditTable: t, Page: p, FormID: "form-" + t.ID, Columns: len(t.Columns) + 1, Heads: t.Columns}
	if t.Form != nil {
		v.Draft = p.draftEntry(t.Action, t.Form.Key)
	}
	for _, row := range t.Rows {
		v.add(row)
		if row.Body != nil {
			var body bytes.Buffer
			if err := p.templates.ExecuteTemplate(&body, row.Body.Template, row.Body.Data); err != nil {
				return "", err
			}
			v.Rows[len(v.Rows)-1].Content = template.HTML(body.String()) // escaped by html/template
		}
	}
	v.Actions = t.Form == nil && (t.New != nil || slices.ContainsFunc(t.Rows, func(r EditRow) bool { return r.Edit != nil || r.Remove != nil || r.Do != nil || r.Body != nil }))
	if t.New != nil {
		prefix := "new-" + t.ID + "-"
		if p.Settings != nil {
			for _, d := range p.Settings.Draft {
				if d.Path == t.Action && strings.HasPrefix(d.Key, prefix) {
					v.add(t.New.withKey(d.Key).filled(d.Values))
				}
			}
		}
		add := v.view(t.New.withKey(prefix+rand.Text()[:12]), "new")
		add.New, v.Add = true, &add
	}
	var out bytes.Buffer
	err := editTable.ExecuteTemplate(&out, "edittable", v)
	return template.HTML(out.String()), err // escaped by html/template
}

func (p Page) draftEntry(path, key string) *draftView {
	if found := p.Settings.DraftOf(path, key); len(found) > 0 {
		return &found[0]
	}
	return nil
}

// withKey returns the row to add as an entry of its own, which can be edited
// and taken back in the draft.
func (r EditRow) withKey(key string) EditRow {
	form := *r.Edit
	form.Key = key
	r.Edit, r.Fresh, r.Verb = &form, true, ""
	return r
}

// filled returns the row with the values of its entry in the controls: an
// added row replaces nothing whose values they could show instead.
func (r EditRow) filled(values url.Values) EditRow {
	r.Cells = slices.Clone(r.Cells)
	for i := range r.Cells {
		r.Cells[i].Fields = slices.Clone(r.Cells[i].Fields)
		for k := range r.Cells[i].Fields {
			f := &r.Cells[i].Fields[k]
			f.Value, f.Values = values.Get(f.Name), values[f.Name]
		}
	}
	return r
}

func (v *editTableView) add(row EditRow) {
	v.Rows = append(v.Rows, v.view(row, fmt.Sprint(len(v.Rows))))
}

func (v *editTableView) view(row EditRow, id string) editRowView {
	r := editRowView{EditRow: row, Table: v, FormID: v.FormID + "-" + id}
	if v.Form != nil {
		r.FormID, r.Draft = v.FormID, v.Draft
	}
	values := url.Values{}
	for _, form := range []*EditForm{row.Edit, row.Remove} {
		if form == nil {
			continue
		}
		if r.Draft == nil {
			r.Draft = v.Page.draftEntry(v.Action, form.Key)
		}
		if form == row.Edit {
			for _, h := range form.Hidden {
				values.Set(h.Name, h.Value)
			}
		}
	}
	for _, c := range row.Cells {
		for _, f := range c.Fields {
			values[f.Name] = f.initial()
		}
	}
	if r.Draft != nil && row.Remove != nil {
		r.Removed = !slices.ContainsFunc(row.Remove.Hidden, func(h EditValue) bool { return r.Draft.Values.Get(h.Name) != h.Value })
	}
	if r.Draft != nil && !r.Removed {
		// A form leaves out a selection without any option.
		for _, c := range row.Cells {
			for _, f := range c.Fields {
				delete(values, f.Name)
			}
		}
		maps.Copy(values, r.Draft.Values)
	}
	for i, c := range row.Cells {
		cell := editCellView{EditCell: c, FormID: r.FormID, Shown: c.shown(values)}
		if i < len(v.Heads) {
			cell.Label = v.Heads[i].Label
		}
		r.Cells = append(r.Cells, cell)
	}
	return r
}

// initial are the values a control sends unchanged.
func (f EditField) initial() []string {
	switch {
	case f.Multiple:
		return f.Values
	case f.Value == "" && len(f.Options) > 0:
		return []string{f.Options[0].Value}
	}
	return []string{f.Value}
}

// Chosen reports whether an option of a multiple selection is selected.
func (f EditField) Chosen(value string) bool { return slices.Contains(f.Values, value) }

// Labels returns the labels of the selected options in the order of the list.
func (f EditField) Labels(selected []string) string {
	var labels []string
	for _, o := range f.Options {
		if slices.Contains(selected, o.Value) {
			labels = append(labels, o.Label)
		}
	}
	return strings.Join(labels, ", ")
}

// shown is the text of a cell for the values of its row.
func (c EditCell) shown(values url.Values) string {
	if c.Show != nil {
		return c.Show(values)
	}
	if len(c.Fields) == 0 {
		return c.Text
	}
	var parts []string
	for _, f := range c.Fields {
		text := values.Get(f.Name)
		if !met(f.When, values) {
			text = f.Else
		} else if f.Multiple {
			parts = append(parts, f.Labels(values[f.Name]))
			continue
		}
		for _, o := range f.Options {
			if o.Value == text {
				if text = o.Label; o.Silent {
					text = ""
				}
				break
			}
		}
		if text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, " ")
}

// met evaluates a condition as app.js does.
func met(when string, values url.Values) bool {
	if when == "" {
		return true
	}
	if name, value, ok := strings.Cut(when, "!="); ok {
		return values.Get(name) != value
	}
	name, value, _ := strings.Cut(when, "=")
	return values.Get(name) == value
}

// Percent is the number of Level.
func (c EditCell) Percent() int {
	n, _ := strconv.Atoi(strings.TrimSuffix(c.Level, "%"))
	return min(max(n, 0), 100)
}

// Unless is the opposite condition, for the text of Else.
func (f EditField) Unless() string {
	if strings.Contains(f.When, "!=") {
		return strings.Replace(f.When, "!=", "=", 1)
	}
	return strings.Replace(f.When, "=", "!=", 1)
}

// editFormView, editActionView and editUndoView are the hidden parts of the forms.
type editFormView struct {
	EditForm
	CSRF   string
	Direct bool
}

type editActionView struct {
	EditAction
	CSRF   string
	Fields template.HTML
}

type editUndoView struct {
	ID                int64
	CSRF, Back, Label string
}

// Values prepares the hidden fields of a form.
func (v *editTableView) Values(f *EditForm) editFormView {
	return editFormView{*f, v.Page.CSRF, v.Direct}
}

// Target is where a form is sent.
func (v *editTableView) Target(f *EditForm) string {
	if f.Path != "" {
		return f.Path
	}
	return v.Action
}

// Now prepares the form of an action.
func (v *editTableView) Now(a *EditAction) editActionView {
	return editActionView{*a, v.Page.CSRF, v.Page.ReauthFields("password")}
}

// Undo prepares the button that takes an entry out of the draft.
func (v *editTableView) Undo(d *draftView) editUndoView {
	return editUndoView{d.ID, v.Page.CSRF, d.Page, v.Page.L.T("table.undo")}
}
