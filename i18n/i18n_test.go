package i18n

import (
	"reflect"
	"testing"
	"testing/fstest"
)

func TestBuiltinCatalogsHaveSameKeys(t *testing.T) {
	catalog, err := Load(fstest.MapFS{}, "", "de")
	if err != nil {
		t.Fatal(err)
	}
	german, english := catalog.Keys("de"), catalog.Keys("en")
	if !reflect.DeepEqual(german, english) {
		t.Fatalf("de and en catalogs differ:\nde=%v\nen=%v", german, english)
	}
}

func TestTranslatorFallbacks(t *testing.T) {
	catalog, err := Load(fstest.MapFS{}, "", "en")
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Merge(fstest.MapFS{"fr.json": {Data: []byte(`{"nav.log": "Journal"}`)}}); err != nil {
		t.Fatal(err)
	}
	french := catalog.Translator("fr")
	if got := french.T("nav.log"); got != "Journal" {
		t.Errorf("fr nav.log = %q", got)
	}
	if got := french.T("nav.audit"); got != "Audit log" {
		t.Errorf("fallback = %q", got)
	}
	if got := french.T("missing.key"); got != "missing.key" {
		t.Errorf("missing key = %q", got)
	}
	if got := catalog.Translator("xx").Language; got != "en" {
		t.Errorf("unknown language mapped to %q", got)
	}
	if got := catalog.Translator("en").T("duration.days", 7); got != "7 days" {
		t.Errorf("formatted = %q", got)
	}
	if got := catalog.Translator("en").T("duration.days", 1); got != "1 day" {
		t.Errorf("one = %q", got)
	}
}

func TestMergeRejectsBadNames(t *testing.T) {
	catalog, err := Load(fstest.MapFS{}, "", "en")
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Merge(fstest.MapFS{"../evil.json": {Data: []byte(`{}`)}, "EVIL.json": {Data: []byte(`{}`)}}); err == nil {
		t.Fatal("invalid catalog name accepted")
	}
}
