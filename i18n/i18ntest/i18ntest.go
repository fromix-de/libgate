// Package i18ntest checks the texts of a product.
package i18ntest

import (
	"encoding/json"
	"io/fs"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/fromix-de/libgate/i18n"
)

// Check verifies that the texts in files are complete in every language and
// that none has the key of a common text: it would replace that text on the
// common pages as well.
func Check(t *testing.T, files fs.ReadFileFS) {
	t.Helper()
	core, err := i18n.Load(fstest.MapFS{}, "", "de")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := i18n.Load(files, "", "de")
	if err != nil {
		t.Fatal(err)
	}
	german := catalog.Keys("de")
	for _, key := range i18n.ProductTexts {
		if !slices.Contains(german, key) {
			t.Errorf("text %s is missing", key)
		}
	}
	for _, language := range core.Languages() {
		if !slices.Equal(german, catalog.Keys(language)) {
			t.Errorf("the texts in de and %s differ", language)
		}
		data, err := files.ReadFile(language + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var own map[string]string
		if err := json.Unmarshal(data, &own); err != nil {
			t.Fatal(err)
		}
		for _, key := range core.Keys(language) {
			if _, ok := own[key]; ok {
				t.Errorf("%s: %s replaces the text of the core", language, key)
			}
		}
	}
}
