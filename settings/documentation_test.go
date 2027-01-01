package settings

import (
	"strings"
	"testing"
)

func TestDocumentationValidate(t *testing.T) {
	if err := (DocumentationValues{Operator: "Behörde", Integrity: "very_high"}).Validate(); err != nil {
		t.Error(err)
	}
	for _, bad := range []DocumentationValues{{Availability: "extreme"}, {Classification: strings.Repeat("x", 61)}, {Location: "a\nb"}} {
		if bad.Validate() == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
