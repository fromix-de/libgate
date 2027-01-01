// Package sbom writes software bills of materials in the format CycloneDX
// 1.6, with the data fields and property names of the technical guideline
// BSI TR-03183-2. What a program contains is read from the program itself,
// not from the files it was built from.
package sbom

import (
	"bytes"
	"crypto/rand"
	"crypto/sha512"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Creator is the maker of the bills and of the FROMIX programs.
const Creator = "https://github.com/fromix-de"

// Types of a component.
const (
	Application     = "application"
	Library         = "library"
	OperatingSystem = "operating-system"
	Firmware        = "firmware" // an installation medium
	File            = "file"
)

// Component is a part of the software.
type Component struct {
	Type    string
	Name    string
	Version string
	Creator string // URL
	License string // SPDX expression, empty: not known
	PURL    string // package URL, empty: none

	// Filename, SHA512 and the three properties describe the component as a
	// file. A library linked into a program has none of its own.
	Filename   string
	SHA512     string
	Executable bool
	Archive    bool

	// Properties are further facts, for example the checksum of a Go module.
	Properties [][2]string

	Parts []Component // what it contains
	// Complete says that Parts is known to be complete.
	Complete bool
}

// ref identifies the component in the document.
func (c Component) ref(parent string) string {
	id := c.PURL
	if id == "" {
		id = c.Type + ":" + c.Name + "@" + c.Version
	}
	if parent == "" {
		return id
	}
	// The same library can be part of several programs.
	return parent + "|" + id
}

type document struct {
	Schema       string        `json:"$schema"`
	Format       string        `json:"bomFormat"`
	Spec         string        `json:"specVersion"`
	Serial       string        `json:"serialNumber"`
	Version      int           `json:"version"`
	Metadata     metadata      `json:"metadata"`
	Components   []component   `json:"components"`
	Dependencies []dependency  `json:"dependencies"`
	Compositions []composition `json:"compositions"`
}

type metadata struct {
	Timestamp    string    `json:"timestamp"`
	Manufacturer *entity   `json:"manufacturer"`
	Component    component `json:"component"`
}

type entity struct {
	URL []string `json:"url"`
}

type component struct {
	Type         string      `json:"type"`
	Ref          string      `json:"bom-ref"`
	Manufacturer *entity     `json:"manufacturer,omitempty"`
	Name         string      `json:"name"`
	Version      string      `json:"version"`
	Licenses     []license   `json:"licenses,omitempty"`
	PURL         string      `json:"purl,omitempty"`
	References   []reference `json:"externalReferences,omitempty"`
	Properties   []property  `json:"properties,omitempty"`
}

type license struct {
	Expression      string `json:"expression"`
	Acknowledgement string `json:"acknowledgement"`
}

type reference struct {
	URL    string `json:"url"`
	Type   string `json:"type"`
	Hashes []hash `json:"hashes"`
}

type hash struct {
	Alg     string `json:"alg"`
	Content string `json:"content"`
}

type property struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type dependency struct {
	Ref       string   `json:"ref"`
	DependsOn []string `json:"dependsOn"`
}

type composition struct {
	Aggregate    string   `json:"aggregate"`
	Dependencies []string `json:"dependencies"`
}

func (c Component) encode(ref string) component {
	out := component{Type: c.Type, Ref: ref, Name: c.Name, Version: c.Version, PURL: c.PURL}
	if c.Creator != "" {
		out.Manufacturer = &entity{URL: []string{c.Creator}}
	}
	if c.License != "" {
		out.Licenses = []license{{Expression: c.License, Acknowledgement: "concluded"}}
	}
	yes := func(v bool, yes, no string) string {
		if v {
			return yes
		}
		return no
	}
	if c.Filename != "" {
		structured := c.Archive || len(c.Parts) > 0
		out.Properties = append(out.Properties,
			property{"bsi:component:filename", c.Filename},
			property{"bsi:component:executable", yes(c.Executable, "executable", "non-executable")},
			property{"bsi:component:archive", yes(c.Archive, "archive", "no archive")},
			property{"bsi:component:structured", yes(structured, "structured", "unstructured")})
	}
	if c.SHA512 != "" {
		out.References = []reference{{URL: c.Filename, Type: "distribution", Hashes: []hash{{"SHA-512", c.SHA512}}}}
	}
	for _, p := range c.Properties {
		out.Properties = append(out.Properties, property{p[0], p[1]})
	}
	return out
}

// Write writes the bill of the component and everything it contains.
func Write(w io.Writer, primary Component, now time.Time) error {
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return err
	}
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80 // random UUID
	doc := document{
		Schema: "http://cyclonedx.org/schema/bom-1.6.schema.json", Format: "CycloneDX", Spec: "1.6",
		Serial:  fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]),
		Version: 1,
		Metadata: metadata{Timestamp: now.UTC().Format(time.RFC3339), Manufacturer: &entity{URL: []string{Creator}},
			Component: primary.encode(primary.ref(""))},
		Components: []component{},
	}
	known := map[string][]string{}
	seen := map[string]bool{}
	var add func(c Component, ref string) error
	add = func(c Component, ref string) error {
		if c.Name == "" || c.Version == "" {
			return fmt.Errorf("sbom: component %q %q without name or version", c.Name, c.Version)
		}
		if seen[ref] {
			return fmt.Errorf("sbom: component %s appears twice", ref)
		}
		seen[ref] = true
		if ref != doc.Metadata.Component.Ref {
			doc.Components = append(doc.Components, c.encode(ref))
		}
		d := dependency{Ref: ref, DependsOn: []string{}}
		aggregate := "unknown"
		if c.Complete {
			aggregate = "complete"
		}
		known[aggregate] = append(known[aggregate], ref)
		parent := ref
		if ref == doc.Metadata.Component.Ref {
			parent = ""
		}
		for _, part := range c.Parts {
			d.DependsOn = append(d.DependsOn, part.ref(parent))
		}
		doc.Dependencies = append(doc.Dependencies, d)
		for _, part := range c.Parts {
			if err := add(part, part.ref(parent)); err != nil {
				return err
			}
		}
		return nil
	}
	if err := add(primary, primary.ref("")); err != nil {
		return err
	}
	for _, aggregate := range []string{"complete", "unknown"} {
		if refs := known[aggregate]; len(refs) > 0 {
			doc.Compositions = append(doc.Compositions, composition{aggregate, refs})
		}
	}
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", " ")
	return encoder.Encode(doc)
}

// Program describes a Go program of FROMIX with the modules linked into it.
func Program(file, name, version string) (Component, error) {
	c := Component{Type: Application, Name: name, Version: version, Creator: Creator, License: "MIT",
		Executable: true, Complete: true}
	data, err := os.ReadFile(file)
	if err != nil {
		return c, err
	}
	info, err := buildinfo.Read(bytes.NewReader(data))
	if err != nil {
		return c, fmt.Errorf("sbom: %s: %w", file, err)
	}
	c.hashed(filepath.Base(file), data)
	c.Parts = append(c.Parts, Component{Type: Library, Name: "std", Version: strings.TrimPrefix(info.GoVersion, "go"),
		Creator: "https://go.dev", License: "BSD-3-Clause", PURL: "pkg:golang/std@" + strings.TrimPrefix(info.GoVersion, "go"), Complete: true})
	for _, m := range info.Deps {
		if m.Replace != nil {
			m = m.Replace
		}
		part, err := goModule(m.Path, m.Version, m.Sum, version)
		if err != nil {
			return c, err
		}
		c.Parts = append(c.Parts, part)
	}
	return c, nil
}

func goModule(module, version, sum, own string) (Component, error) {
	known, ok := goModules[module]
	if !ok {
		return Component{}, fmt.Errorf("sbom: license of the Go module %s is not recorded, add it to licenses.go", module)
	}
	if version == "" || version == "(devel)" {
		// Built from the working directory together with the program.
		version = own
	}
	c := Component{Type: Library, Name: module, Version: version, Creator: known.creator, License: known.license,
		PURL: "pkg:golang/" + module + "@" + version}
	if sum != "" {
		c.Properties = [][2]string{{"fromix:go:sum", sum}}
	}
	return c, nil
}

// hashed records the file of the component.
func (c *Component) hashed(name string, data []byte) {
	sum := sha512.Sum512(data)
	c.Filename, c.SHA512 = name, hex.EncodeToString(sum[:])
}

// FileComponent describes a file. Its content is hashed, not interpreted.
func FileComponent(c Component, file string) (Component, error) {
	f, err := os.Open(file)
	if err != nil {
		return c, err
	}
	defer f.Close()
	h := sha512.New()
	if _, err = io.Copy(h, f); err != nil {
		return c, err
	}
	c.Filename, c.SHA512 = filepath.Base(file), hex.EncodeToString(h.Sum(nil))
	return c, nil
}

// ErrLicense is returned for a package whose license is not recorded.
var ErrLicense = errors.New("license not recorded")

// Package describes an OpenBSD package by its full name, for example
// squid-7.8p0v0-ldap. A package whose license is not recorded is described
// without one, together with ErrLicense.
func Package(name, release string) (Component, error) {
	stem, version := SplitPackage(name)
	if version == "" {
		return Component{}, fmt.Errorf("sbom: %q is not the name of a package", name)
	}
	c := Component{Type: Library, Name: stem, Version: version, Creator: "https://www.openbsd.org",
		PURL: "pkg:openbsd/" + stem + "@" + version + "?distro=openbsd-" + release}
	known, ok := packages[stem]
	if !ok {
		return c, fmt.Errorf("sbom: package %s: %w, add it to licenses.go", stem, ErrLicense)
	}
	c.Type, c.Creator, c.License = known.kind, known.creator, known.license
	return c, nil
}

// SplitPackage separates the name of an OpenBSD package from its version
// and flavors; the version begins at the first hyphen before a digit, see
// packages-specs(7).
func SplitPackage(name string) (stem, version string) {
	name = strings.TrimSuffix(path.Base(name), ".tgz")
	for i := 1; i+1 < len(name); i++ {
		if name[i] == '-' && name[i+1] >= '0' && name[i+1] <= '9' {
			return name[:i], name[i+1:]
		}
	}
	return name, ""
}

// Base describes the base system of OpenBSD. patches are the names of
// the installed binary patches.
func Base(release string, patches []string) Component {
	c := Component{Type: OperatingSystem, Name: "OpenBSD", Version: release, Creator: "https://www.openbsd.org",
		License: "LicenseRef-fromix-openbsd-base", PURL: "pkg:generic/openbsd@" + release}
	patches = slices.Clone(patches)
	slices.Sort(patches)
	for _, p := range patches {
		c.Properties = append(c.Properties, [2]string{"fromix:openbsd:syspatch", p})
	}
	return c
}
