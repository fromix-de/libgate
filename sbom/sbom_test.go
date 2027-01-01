package sbom

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"
)

func TestSplitPackage(t *testing.T) {
	for name, want := range map[string][2]string{
		"squid-7.8p0v0-ldap":            {"squid", "7.8p0v0-ldap"},
		"py3-packaging-26.3.tgz":        {"py3-packaging", "26.3"},
		"dbip-country-lite-2026.09":     {"dbip-country-lite", "2026.09"},
		"updatedb-0p0":                  {"updatedb", "0p0"},
		"dir/gettext-runtime-1.0p1.tgz": {"gettext-runtime", "1.0p1"},
		"noversion":                     {"noversion", ""},
	} {
		if stem, version := SplitPackage(name); stem != want[0] || version != want[1] {
			t.Errorf("%s: %s %s", name, stem, version)
		}
	}
	if _, err := Package("noversion", "8.0"); err == nil {
		t.Error("package without version accepted")
	}
	c, err := Package("unknown-1.0", "8.0")
	if !errors.Is(err, ErrLicense) || c.Version != "1.0" || c.License != "" {
		t.Errorf("unknown package: %+v %v", c, err)
	}
}

// The bill of the test program itself, inside a system: every reference is
// defined exactly once and every component has the required fields.
func TestWrite(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := Program(self, "test", "1.0")
	if err != nil {
		t.Fatal(err)
	}
	squid, err := Package("squid-7.8p0v0", "8.0")
	if err != nil {
		t.Fatal(err)
	}
	second := program
	second.Name = "second"
	system := Component{Type: Firmware, Name: "system", Version: "1", License: "MIT", Creator: Creator, Complete: true,
		Parts: []Component{Base("8.0", []string{"002_b", "001_a"}), squid, program, second}}
	var out bytes.Buffer
	if err = Write(&out, system, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	var doc document
	if err = json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	refs := map[string]bool{doc.Metadata.Component.Ref: true}
	for _, c := range doc.Components {
		if refs[c.Ref] || c.Name == "" || c.Version == "" || c.Manufacturer == nil || len(c.Licenses) != 1 {
			t.Errorf("component %+v", c)
		}
		refs[c.Ref] = true
	}
	if len(doc.Dependencies) != len(refs) {
		t.Errorf("%d dependencies for %d components", len(doc.Dependencies), len(refs))
	}
	for _, d := range doc.Dependencies {
		for _, to := range d.DependsOn {
			if !refs[to] {
				t.Errorf("%s depends on undefined %s", d.Ref, to)
			}
		}
	}
	count := 0
	for _, c := range doc.Compositions {
		count += len(c.Dependencies)
	}
	if count != len(refs) || doc.Metadata.Timestamp != "1970-01-01T00:00:00Z" {
		t.Errorf("compositions %d of %d, time %s", count, len(refs), doc.Metadata.Timestamp)
	}
	system.Parts = append(system.Parts, squid)
	if err = Write(&out, system, time.Now()); err == nil {
		t.Error("the same component twice accepted")
	}
}
