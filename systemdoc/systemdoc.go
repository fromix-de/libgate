// Package systemdoc writes the documentation of a whole system as one PDF:
// the state collected by the core, the modules and the product in a fixed
// order of chapters, with a table of contents, the configuration files and
// the assignment to IT-Grundschutz.
//
// The document describes what was collected at one point in time. It claims
// no conformity. Whatever could not be collected is named in the document.
package systemdoc

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/pdf"
	"github.com/fromix-de/libgate/redact"
	"github.com/fromix-de/libgate/report"
)

// Chapters in the order of the document. Their titles are the translation
// keys "systemdoc.chapter.<name>".
const (
	Overview  = "overview"
	Network   = "network"
	Access    = "access"
	Users     = "users"
	Services  = "services"
	Function  = "function"
	Logging   = "logging"
	Backup    = "backup"
	Changes   = "changes"
	Hardening = "hardening"
	Baseline  = "baseline" // written from Contribution.Baseline
	Files     = "files"    // written from Contribution.Files
)

// Chapters lists the chapters in order.
var Chapters = []string{Overview, Network, Access, Users, Services, Function, Logging, Backup, Changes, Hardening, Baseline, Files}

// platformChapters depend on gateOS; without it they name the gap.
var platformChapters = map[string]bool{Overview: true, Network: true, Access: true, Users: true, Services: true,
	Logging: true, Backup: true, Changes: true, Hardening: true, Files: true}

// Contribution is what the core, a module or the product adds.
type Contribution struct {
	Parts []Part
	Files []redact.File
	// Baseline assigns requirements of IT-Grundschutz to the system.
	Baseline *Table
	// Platform marks the contribution that describes the operating system.
	Platform bool
	// Gaps name what could not be collected.
	Gaps []string
}

// Part is a block of one chapter. Write runs more than once per document
// and must produce the same output each time.
type Part struct {
	Chapter string
	Write   func(w *Writer)
}

// Operator holds the details the system cannot know. They are marked as
// provided by the operator.
type Operator struct {
	Name, Responsible, Location              string
	Confidentiality, Integrity, Availability string // protection need, already translated
	Classification                           string // marking on every page
}

// Document is the content of one documentation.
type Document struct {
	ID            string
	Operator      Operator
	Contributions []Contribution
}

// NewID returns the identifier of a document created at now.
func NewID(now time.Time) (string, error) {
	random := make([]byte, 4)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("document id: %w", err)
	}
	return "DOK-" + now.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(random), nil
}

func (d Document) platform() bool {
	for _, c := range d.Contributions {
		if c.Platform {
			return true
		}
	}
	return false
}

func (d Document) gaps() []string {
	var gaps []string
	for _, c := range d.Contributions {
		gaps = append(gaps, c.Gaps...)
	}
	return gaps
}

// Gaps reports how many parts could not be collected.
func (d Document) Gaps() int { return len(d.gaps()) }

// entry is a line of the table of contents. page counts from the first
// page of the first chapter.
type entry struct {
	number, title string
	level, page   int
}

// Render writes the document. The layout runs twice: the first run finds
// the headings and their pages, the second one writes them into the table
// of contents.
func Render(out io.Writer, d Document, meta report.Meta, palette report.Palette, t i18n.Translator) error {
	first := d.layout(nil, meta, palette, t)
	second := d.layout(first.entries, meta, palette, t)
	footer := t.T("systemdoc.footer", meta.Hostname, d.ID)
	if mark := d.Operator.Classification; mark != "" {
		footer = mark + "  |  " + footer
	}
	return second.Write(out, footer)
}

func (d Document) layout(contents []entry, meta report.Meta, palette report.Palette, t i18n.Translator) *Writer {
	w := &Writer{Builder: report.New(t.T("systemdoc.title"), meta, palette, t), Platform: d.platform()}
	d.cover(w)
	w.NewPage()
	fill := w.contents(contents)
	w.offset = w.Doc().PageCount()
	for i, chapter := range Chapters {
		w.NewPage()
		w.number, w.sub = i+1, 0
		w.Section(strconv.Itoa(i+1)+"  "+t.T("systemdoc.chapter."+chapter), t.T("systemdoc.intro."+chapter))
		w.mark(strconv.Itoa(i+1), t.T("systemdoc.chapter."+chapter), 0)
		if !w.Platform && platformChapters[chapter] {
			w.Text(t.T("systemdoc.no_platform"))
			w.Space(4)
		}
		written := w.sub
		for _, c := range d.Contributions {
			for _, part := range c.Parts {
				if part.Chapter == chapter {
					part.Write(w)
					written++
				}
			}
			switch {
			case chapter == Baseline && c.Baseline != nil:
				c.Baseline.write(w)
				written++
			case chapter == Files:
				for _, f := range c.Files {
					w.file(f)
					written++
				}
			}
		}
		if written == 0 {
			w.Text(t.T("systemdoc.empty_chapter"))
		}
	}
	fill(w.offset)
	return w
}

func (d Document) cover(w *Writer) {
	t, o := w.T, d.Operator
	details := [][2]string{{t.T("systemdoc.id"), d.ID}, {t.T("audit.report.timezone"), w.Meta.Location.String()}}
	if o.Classification != "" {
		details = append(details, [2]string{t.T("systemdoc.classification"), o.Classification})
	}
	w.Cover(report.Cover{Details: details, Intro: t.T("systemdoc.intro")})
	w.Space(14)
	w.Subheading(t.T("systemdoc.operator_heading"))
	unset := func(value string) string {
		if value == "" {
			return t.T("systemdoc.not_given")
		}
		return value
	}
	w.Details([][2]string{
		{t.T("systemdoc.operator"), unset(o.Name)},
		{t.T("systemdoc.responsible"), unset(o.Responsible)},
		{t.T("systemdoc.location"), unset(o.Location)},
		{t.T("systemdoc.confidentiality"), unset(o.Confidentiality)},
		{t.T("systemdoc.integrity"), unset(o.Integrity)},
		{t.T("systemdoc.availability"), unset(o.Availability)},
	})
	w.Hint(t.T("systemdoc.operator_hint"))
	w.Space(14)
	w.Subheading(t.T("systemdoc.completeness"))
	gaps := d.gaps()
	if len(gaps) == 0 {
		w.Text(t.T("systemdoc.complete"))
	}
	for _, gap := range gaps {
		w.Text(t.T("systemdoc.gap", gap))
	}
	if !w.Platform {
		w.Text(t.T("systemdoc.no_platform"))
	}
	w.Space(10)
	w.Hint(t.T("systemdoc.redaction"))
	w.Hint(t.T("systemdoc.checksum"))
}

// Writer writes the parts of a document with numbered headings.
type Writer struct {
	*report.Builder
	// Platform reports whether the operating system is described.
	Platform    bool
	number, sub int
	offset      int // pages before the first chapter
	entries     []entry
}

func (w *Writer) mark(number, title string, level int) {
	w.entries = append(w.entries, entry{number, title, level, w.Doc().PageCount() - w.offset})
}

// Topic starts a numbered section of the chapter that is listed in the
// table of contents.
func (w *Writer) Topic(title, intro string) {
	w.sub++
	number := fmt.Sprintf("%d.%d", w.number, w.sub)
	w.Space(10)
	w.Heading(number+"  "+title, 11, w.Palette().AccentStrong, 60)
	w.mark(number, title, 1)
	if intro != "" {
		w.Hint(intro)
	}
	w.Space(4)
}

// Column is a column of a Grid; Width is its share of the width.
type Column struct {
	Title string
	Width float64
	Mono  bool
}

// Grid writes a table of texts, or a note when it has no rows.
func (w *Writer) Grid(columns []Column, rows [][]string) {
	if len(rows) == 0 {
		w.Text(w.T.T("systemdoc.none"))
		return
	}
	table := pdf.Table{Size: report.TableSize}
	for _, c := range columns {
		table.Columns = append(table.Columns, pdf.Column{Title: c.Title, Width: c.Width})
	}
	for _, row := range rows {
		cells := make([]pdf.Cell, len(row))
		for i, text := range row {
			cells[i].Text = text
			if i < len(columns) && columns[i].Mono {
				cells[i].Font = pdf.Mono
			}
		}
		table.Rows = append(table.Rows, cells)
	}
	w.Table(table)
	w.Space(6)
}

// YesNo translates a state.
func (w *Writer) YesNo(value bool) string {
	if value {
		return w.T.T("systemdoc.yes")
	}
	return w.T.T("systemdoc.no")
}

// Contents of the table of contents.
const (
	contentsLine  = 15.0
	contentsSize  = 9.5
	contentsLevel = 24.0 // indentation of the second level
)

// contents reserves the lines of the table of contents and returns a
// function that writes the page numbers once the offset is known.
func (w *Writer) contents(entries []entry) func(offset int) {
	w.Heading(w.T.T("systemdoc.contents"), 14, w.Palette().AccentStrong, 40)
	w.Space(6)
	type place struct {
		page int
		y    float64
	}
	places := make([]place, len(entries))
	doc := w.Doc()
	for i, e := range entries {
		font, x := pdf.Regular, w.Left()+contentsLevel
		if e.level == 0 {
			w.Space(4)
			font, x = pdf.Bold, w.Left()
		}
		y := w.Reserve(contentsLine, 0) + contentsLine - 4
		places[i] = place{doc.PageCount() - 1, y}
		numberWidth := contentsLevel
		if e.level > 0 {
			numberWidth = 32
		}
		title := pdf.Wrap(font, contentsSize, e.title, w.Left()+w.Width()-x-numberWidth-40)[0]
		doc.Text(x, y, font, contentsSize, w.Palette().Text, e.number)
		doc.Text(x+numberWidth, y, font, contentsSize, w.Palette().Text, title)
	}
	return func(offset int) {
		for i, e := range entries {
			page := strconv.Itoa(offset + e.page)
			doc.SetPage(places[i].page)
			doc.Text(w.Left()+w.Width()-pdf.TextWidth(pdf.Regular, contentsSize, page), places[i].y, pdf.Regular, contentsSize, w.Palette().Text, page)
		}
		doc.SetPage(doc.PageCount() - 1)
	}
}

// fileSize is the font size of the configuration files.
const fileSize = 7.0

func (w *Writer) file(f redact.File) {
	w.Topic(f.Path, "")
	pairs := [][2]string{}
	if f.Owner != "" {
		pairs = append(pairs, [2]string{w.T.T("systemdoc.file_owner"), f.Owner + "  " + f.Mode})
	}
	switch {
	case f.Error != "":
		pairs = append(pairs, [2]string{w.T.T("systemdoc.file_error"), f.Error})
	case f.Redacted:
		pairs = append(pairs, [2]string{"SHA-256", w.T.T("systemdoc.file_redacted")})
	default:
		pairs = append(pairs, [2]string{"SHA-256", f.SHA256})
	}
	w.Details(pairs)
	if f.Error == "" {
		// The content was hidden where it was read; hiding it again costs
		// nothing and covers a contribution that did not.
		w.Preformatted(redact.Text(f.Content), fileSize, w.Palette().Text)
	}
	w.Space(8)
}
