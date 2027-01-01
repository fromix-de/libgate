// Package report builds PDF reports in the look of the web interface: a
// cover with key figures, numbered sections, blocks with tables and a
// footer on every page. A product writes the content with the methods of
// Builder and the embedded pdf.Flow.
package report

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/pdf"
)

// Meta describes the system and the export.
type Meta struct {
	Product     string // product name from the configuration
	Version     string
	Hostname    string
	GeneratedBy string
	GeneratedAt time.Time
	Location    *time.Location
}

// Palette holds the colours of a report, usually those of the light theme
// of the web interface.
type Palette struct {
	Text         pdf.Color
	Muted        pdf.Color
	Line         pdf.Color
	LineStrong   pdf.Color
	TableHead    pdf.Color
	Accent       pdf.Color
	AccentStrong pdf.Color
	AccentSoft   pdf.Color
}

// Sizes of text and tables in points.
const (
	TextSize  = 9.0
	TableSize = 8.0
)

// Layout in points.
const (
	margin      = 50.0
	footerSpace = 48.0
	labelWidth  = 110.0
	// keepAfterHeading is the space a heading needs below it on its page.
	keepAfterHeading = 70.0
	// keepAfterItem keeps the band of an item on the page of its details and
	// the first table rows.
	keepAfterItem = 140.0
)

// Figure is a key figure on the cover.
type Figure struct {
	Value int
	Label string
}

// Cover is the content of the first page. Details follow the rows every
// report has (system, software, creation).
type Cover struct {
	Figures []Figure
	Details [][2]string
	Intro   string
}

// Builder writes a report in the language of T.
type Builder struct {
	*pdf.Flow
	T       i18n.Translator
	Meta    Meta
	palette Palette
	title   string
}

// New starts a report.
func New(title string, meta Meta, palette Palette, translator i18n.Translator) *Builder {
	doc := pdf.New(pdf.Info{
		Title:    title + " " + meta.Hostname,
		Author:   meta.GeneratedBy,
		Producer: software(meta),
		Created:  meta.GeneratedAt,
	})
	theme := pdf.Theme{Text: palette.Text, Muted: palette.Muted, Line: palette.Line, LineStrong: palette.LineStrong, TableHead: palette.TableHead}
	return &Builder{Flow: pdf.NewFlow(doc, theme, margin, footerSpace), T: translator, Meta: meta, palette: palette, title: title}
}

// Palette returns the colours of the report.
func (b *Builder) Palette() Palette { return b.palette }

func software(meta Meta) string { return strings.TrimSpace(meta.Product + " " + meta.Version) }

// DateTime formats t in the time zone of the report.
func (b *Builder) DateTime(t time.Time) string {
	return t.In(b.Meta.Location).Format("2006-01-02 15:04")
}

// Cover writes the title, the key figures and the details of the export.
func (b *Builder) Cover(cover Cover) {
	doc := b.Doc()
	top := b.Reserve(58, 0)
	doc.Text(b.Left(), top+22, pdf.Bold, 22, b.palette.Text, b.title)
	doc.Text(b.Left(), top+42, pdf.Regular, 12, b.palette.AccentStrong, b.Meta.Hostname)
	doc.Line(b.Left(), top+54, b.Left()+b.Width(), top+54, 1.2, b.palette.Accent)
	b.Space(14)
	b.figures(cover.Figures)
	b.Space(16)
	b.Details(append([][2]string{
		{b.T.T("report.system"), b.Meta.Hostname},
		{b.T.T("report.software"), software(b.Meta)},
		{b.T.T("report.created"), b.T.T("report.created_value", b.DateTime(b.Meta.GeneratedAt), b.Meta.GeneratedBy)},
	}, cover.Details...))
	b.Space(10)
	b.Hint(cover.Intro)
}

// figures draws the key figures as boxes, like those of the overview page.
func (b *Builder) figures(figures []Figure) {
	if len(figures) == 0 {
		return
	}
	const gap, height = 8.0, 48.0
	width := (b.Width() - gap*float64(len(figures)-1)) / float64(len(figures))
	top := b.Reserve(height, 0)
	doc := b.Doc()
	for i, figure := range figures {
		x := b.Left() + float64(i)*(width+gap)
		doc.RoundRect(x, top, width, height, 4, b.palette.AccentSoft, nil)
		doc.Text(x+10, top+24, pdf.Bold, 18, b.palette.AccentStrong, strconv.Itoa(figure.Value))
		doc.Text(x+10, top+38, pdf.Regular, 8, b.palette.Muted, figure.Label)
	}
}

// Section starts a section with a rule in the accent colour.
func (b *Builder) Section(title, intro string) {
	b.Heading(title, 14, b.palette.AccentStrong, keepAfterHeading)
	top := b.Reserve(6, 0)
	b.Doc().Line(b.Left(), top+1, b.Left()+b.Width(), top+1, 1.2, b.palette.Accent)
	b.Hint(intro)
	b.Space(4)
}

// Item starts a block: a tinted band with a bar in the accent colour, the
// title and an optional detail in monospace.
func (b *Builder) Item(title, detail string) {
	b.Space(14)
	const height = 22.0
	top := b.Reserve(height, keepAfterItem)
	doc := b.Doc()
	doc.FillRect(b.Left(), top, b.Width(), height, b.palette.AccentSoft)
	doc.FillRect(b.Left(), top, 3, height, b.palette.Accent)
	doc.Text(b.Left()+11, top+14.5, pdf.Bold, 10.5, b.palette.AccentStrong, title)
	if detail != "" {
		x := b.Left() + 11 + pdf.TextWidth(pdf.Bold, 10.5, title) + 10
		doc.Text(x, top+14.5, pdf.Mono, 9, b.palette.Muted, detail)
	}
	b.Space(4)
}

// Subheading names the table that follows it.
func (b *Builder) Subheading(text string) {
	b.Space(4)
	b.Heading(text, 8.5, b.palette.AccentStrong, keepAfterHeading)
}

// Details writes labels with their values.
func (b *Builder) Details(pairs [][2]string) { b.Pairs(pairs, labelWidth, TextSize) }

// Text writes a paragraph.
func (b *Builder) Text(text string) { b.Paragraph(text, pdf.Regular, TextSize, b.palette.Text) }

// Hint writes a paragraph in the muted colour.
func (b *Builder) Hint(text string) {
	b.Paragraph(text, pdf.Regular, TextSize-0.5, b.palette.Muted)
}

// Write adds the footers and writes the PDF. The footer names the report
// and the system on the left and the page number on the right.
func (b *Builder) Write(w io.Writer, footer string) error {
	doc := b.Doc()
	total := doc.PageCount()
	y := pdf.PageHeight - margin/2
	for i := range total {
		doc.SetPage(i)
		doc.Line(margin, y-12, pdf.PageWidth-margin, y-12, 0.5, b.palette.Line)
		doc.Text(margin, y, pdf.Regular, 7.5, b.palette.Muted, footer)
		page := b.T.T("report.page", i+1, total)
		doc.Text(pdf.PageWidth-margin-pdf.TextWidth(pdf.Regular, 7.5, page), y, pdf.Regular, 7.5, b.palette.Muted, page)
	}
	if _, err := doc.WriteTo(w); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	return nil
}
