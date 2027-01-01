package settings

import (
	"slices"
	"unicode"
	"unicode/utf8"

	"github.com/fromix-de/libgate/validate"
)

// DocumentationValues are details for the system documentation that only
// the operator knows.
type DocumentationValues struct {
	Operator    string `yaml:"operator"`
	Responsible string `yaml:"responsible"`
	Location    string `yaml:"location"`
	// Classification is printed on every page.
	Classification string `yaml:"classification"`
	// Protection need, one of ProtectionNeeds.
	Confidentiality string `yaml:"confidentiality"`
	Integrity       string `yaml:"integrity"`
	Availability    string `yaml:"availability"`
}

// ProtectionNeeds are the categories of the protection need; the first one
// means "not determined".
var ProtectionNeeds = []string{"", "normal", "high", "very_high"}

// maxDocumentationText limits a detail in characters; the marking stands in
// the footer and must be shorter.
const (
	maxDocumentationText = 200
	maxClassification    = 60
)

// Validate checks the details.
func (d DocumentationValues) Validate() error {
	for _, field := range []struct {
		name, value string
		limit       int
	}{
		{"operator", d.Operator, maxDocumentationText}, {"responsible", d.Responsible, maxDocumentationText},
		{"location", d.Location, maxDocumentationText}, {"classification", d.Classification, maxClassification},
	} {
		if utf8.RuneCountInString(field.value) > field.limit {
			return validate.Field("documentation."+field.name, validate.RuleText, field.limit)
		}
		for _, r := range field.value {
			if unicode.IsControl(r) {
				return validate.Field("documentation."+field.name, validate.RuleText, field.limit)
			}
		}
	}
	for name, value := range map[string]string{"confidentiality": d.Confidentiality, "integrity": d.Integrity, "availability": d.Availability} {
		if !slices.Contains(ProtectionNeeds, value) {
			return validate.Field("documentation."+name, validate.RuleOneOf, value)
		}
	}
	return nil
}
