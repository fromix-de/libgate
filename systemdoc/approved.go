package systemdoc

import (
	"strconv"
	"time"

	"github.com/fromix-de/libgate/pdf"
	"github.com/fromix-de/libgate/report"
)

// Approved starts the approved state of the product in the chapter on its
// function: when it changed last and its figures, by the names of the texts
// report.figure.<name>.
func (w *Writer) Approved(lastChange time.Time, figures ...Figure) {
	asOf := w.T.T("report.as_of_none")
	if !lastChange.IsZero() {
		asOf = w.DateTime(lastChange)
	}
	w.Topic(w.T.T("report.title"), w.T.T("report.intro"))
	pairs := [][2]string{{w.T.T("report.as_of"), asOf}}
	for _, figure := range figures {
		pairs = append(pairs, [2]string{w.T.T("report.figure." + figure.Name), strconv.Itoa(figure.Value)})
	}
	w.Details(pairs)
}

// Figure is a number of the approved state.
type Figure struct {
	Name  string
	Value int
}

// Share is a column of the approved state with its share of the width. Its
// title is the text report.col.<name>.
type Share struct {
	Name  string
	Width float64
}

// Columns returns a table without rows.
func (w *Writer) Columns(shares ...Share) pdf.Table {
	table := pdf.Table{Size: report.TableSize}
	for _, share := range shares {
		table.Columns = append(table.Columns, pdf.Column{Title: w.T.T("report.col." + share.Name), Width: share.Width})
	}
	return table
}

// Muted returns a cell with a remark.
func (w *Writer) Muted(text string) pdf.Cell {
	return pdf.Cell{Text: text, Color: w.Palette().Muted}
}

// Mono returns a cell with a technical value.
func Mono(text string) pdf.Cell { return pdf.Cell{Text: text, Font: pdf.Mono} }

// Valid returns a cell with the end of an approval, zero for none.
func (w *Writer) Valid(until time.Time) pdf.Cell {
	if until.IsZero() {
		return w.Muted(w.T.T("ttl.permanent"))
	}
	return pdf.Cell{Text: w.DateTime(until)}
}
