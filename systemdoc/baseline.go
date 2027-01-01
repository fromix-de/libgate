package systemdoc

import (
	"cmp"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// common is the part of the assignment that all products have in common.
//
//go:embed grundschutz.yaml
var common []byte

// Table assigns requirements of IT-Grundschutz to what the system does. It
// is data, separate from the code. It names the numbers of
// the requirements and never quotes their text.
type Table struct {
	Edition string   `yaml:"edition"` // edition of the IT-Grundschutz-Kompendium
	Version string   `yaml:"version"` // version of the assignment
	Modules []Module `yaml:"modules"`
}

// Module is a module ("Baustein") of the Kompendium.
type Module struct {
	ID           string        `yaml:"id"`
	Title        string        `yaml:"title"`
	Requirements []Requirement `yaml:"requirements"`
}

// Requirement is one requirement of a module.
type Requirement struct {
	ID       string            `yaml:"id"`    // "A3"
	Level    string            `yaml:"level"` // B, S or H
	Chapters []string          `yaml:"chapters"`
	System   map[string]string `yaml:"system"`   // contribution of the system by language
	Operator map[string]string `yaml:"operator"` // what the operator adds, by language
	// Platform marks a contribution of gateOS that a product on another
	// OpenBSD system does not make.
	Platform bool `yaml:"platform"`
}

// ProductTable returns the common assignment together with that of a product.
// A product lists only what it does itself; the requirements of a module are
// ordered by level and number.
func ProductTable(product []byte, languages ...string) (*Table, error) {
	table, err := ParseTable(common, languages...)
	if err != nil {
		return nil, err
	}
	own, err := ParseTable(product, languages...)
	if err != nil {
		return nil, err
	}
	if own.Edition != table.Edition {
		return nil, fmt.Errorf("IT-Grundschutz table: the product refers to %q, the common part to %q", own.Edition, table.Edition)
	}
	table.Version = max(table.Version, own.Version)
	for _, m := range own.Modules {
		i := slices.IndexFunc(table.Modules, func(c Module) bool { return c.ID == m.ID })
		if i < 0 {
			table.Modules = append(table.Modules, m)
			continue
		}
		table.Modules[i].Requirements = append(table.Modules[i].Requirements, m.Requirements...)
		slices.SortFunc(table.Modules[i].Requirements, func(a, b Requirement) int {
			return cmp.Or(cmp.Compare(levels[a.Level], levels[b.Level]), cmp.Compare(a.number(), b.number()))
		})
	}
	return table, table.check(languages)
}

// levels are the levels of the requirements in their order.
var levels = map[string]int{"B": 1, "S": 2, "H": 3}

// number returns 3 for "A3".
func (r Requirement) number() int {
	n, _ := strconv.Atoi(strings.TrimPrefix(r.ID, "A"))
	return n
}

// ParseTable reads a table and checks it completely.
func ParseTable(data []byte, languages ...string) (*Table, error) {
	var table Table
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&table); err != nil {
		return nil, fmt.Errorf("IT-Grundschutz table: %w", err)
	}
	return &table, table.check(languages)
}

func (t *Table) check(languages []string) error {
	if t.Edition == "" || t.Version == "" || len(t.Modules) == 0 {
		return errors.New("IT-Grundschutz table: edition, version and modules are required")
	}
	seen := map[string]bool{}
	for _, m := range t.Modules {
		for _, r := range m.Requirements {
			name := m.ID + "." + r.ID
			switch {
			case seen[name]:
				return fmt.Errorf("IT-Grundschutz table: %s is listed twice", name)
			case levels[r.Level] == 0:
				return fmt.Errorf("IT-Grundschutz table: %s has no level", name)
			case len(r.Chapters) == 0:
				return fmt.Errorf("IT-Grundschutz table: %s names no chapter", name)
			}
			seen[name] = true
			for _, chapter := range r.Chapters {
				if !slices.Contains(Chapters, chapter) {
					return fmt.Errorf("IT-Grundschutz table: %s names unknown chapter %q", name, chapter)
				}
			}
			for _, language := range languages {
				if r.System[language] == "" || r.Operator[language] == "" {
					return fmt.Errorf("IT-Grundschutz table: %s has no text in %q", name, language)
				}
			}
		}
	}
	return nil
}

func (t *Table) write(w *Writer) {
	w.Text(w.T.T("systemdoc.baseline_note"))
	w.Space(4)
	w.Details([][2]string{
		{w.T.T("systemdoc.baseline_edition"), t.Edition},
		{w.T.T("systemdoc.baseline_version"), t.Version},
		{w.T.T("systemdoc.baseline_levels"), w.T.T("systemdoc.baseline_levels_text")},
	})
	language := w.T.T("systemdoc.baseline_language")
	for _, m := range t.Modules {
		var rows [][]string
		for _, r := range m.Requirements {
			if r.Platform && !w.Platform {
				continue
			}
			var chapters []string
			for _, chapter := range r.Chapters {
				chapters = append(chapters, strconv.Itoa(slices.Index(Chapters, chapter)+1))
			}
			rows = append(rows, []string{m.ID + "." + r.ID, r.Level, r.System[language], strings.Join(chapters, ", "), r.Operator[language]})
		}
		if len(rows) == 0 {
			continue
		}
		w.Topic(m.ID+" "+m.Title, "")
		w.Grid([]Column{
			{Title: w.T.T("systemdoc.col.requirement"), Width: 0.15}, {Title: w.T.T("systemdoc.col.level"), Width: 0.07},
			{Title: w.T.T("systemdoc.col.contribution"), Width: 0.38}, {Title: w.T.T("systemdoc.col.chapter"), Width: 0.10},
			{Title: w.T.T("systemdoc.col.operator"), Width: 0.30},
		}, rows)
	}
}
