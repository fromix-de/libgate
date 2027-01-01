// Package themetest checks the colour scheme of a product: theme.css must
// define all colours app.css uses, the same for a chosen and a detected
// dark mode, with the contrast required by WCAG 2.1 AA.
package themetest

import (
	"io/fs"
	"maps"
	"math"
	"regexp"
	"strconv"
	"testing"

	"github.com/fromix-de/libgate/webui"
)

// Required contrast ratios.
const (
	textContrast    = 4.5 // WCAG 1.4.3
	graphicContrast = 3.0 // WCAG 1.4.11
)

// pairs lists the foreground colours app.css uses on each background.
var pairs = []struct {
	background string
	text       []string
	graphics   []string
}{
	{background: "bg", text: []string{"text", "muted", "accent"}, graphics: []string{"focus"}},
	{background: "surface", text: []string{"text", "muted", "accent", "accent-strong", "deny", "tls", "ok", "c1"},
		graphics: []string{"focus", "input-line", "c1", "c2", "c3", "c4", "c-other"}},
	{background: "surface-2", text: []string{"text", "muted"}},
	{background: "row-hover", text: []string{"text", "muted", "accent"}},
	{background: "accent-soft", text: []string{"text", "muted", "accent-strong"}},
	{background: "deny-soft", text: []string{"text", "muted", "deny"}},
	{background: "tls-soft", text: []string{"tls"}},
	{background: "ok-soft", text: []string{"text", "muted", "ok"}},
	{background: "primary", text: []string{"on-primary"}},
	{background: "primary-hover", text: []string{"on-primary"}},
	{background: "accent", text: []string{"on-signal"}},
	{background: "deny", text: []string{"on-signal"}},
	{background: "side-bg", text: []string{"side-text", "side-muted", "side-strong"}, graphics: []string{"side-accent"}},
	{background: "side-hover", text: []string{"side-strong"}},
	{background: "side-active", text: []string{"side-strong"}, graphics: []string{"side-accent"}},
}

// Colours returns the custom properties of theme.css for the light and the
// dark mode; the dark mode inherits what it does not define.
func Colours(t *testing.T, files fs.FS) (light, dark map[string]string) {
	t.Helper()
	content, err := fs.ReadFile(files, "static/theme.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(content)
	light = block(t, css, `(?m)^:root \{`)
	chosen := block(t, css, `:root\[data-theme="dark"\] \{`)
	detected := block(t, css, `:root:not\(\[data-theme="light"\]\) \{`)
	if !maps.Equal(chosen, detected) {
		t.Error("the chosen and the detected dark mode differ")
	}
	dark = maps.Clone(light)
	maps.Copy(dark, chosen)
	return light, dark
}

var propertyPattern = regexp.MustCompile(`--([a-z0-9-]+):\s*([^;]+);`)

func block(t *testing.T, css, start string) map[string]string {
	t.Helper()
	match := regexp.MustCompile(start + `([^}]*)\}`).FindStringSubmatch(css)
	if match == nil {
		t.Fatalf("theme.css lacks the block %s", start)
	}
	properties := map[string]string{}
	for _, property := range propertyPattern.FindAllStringSubmatch(match[1], -1) {
		properties[property[1]] = property[2]
	}
	return properties
}

// Check runs all checks.
func Check(t *testing.T, product webui.Product) {
	t.Helper()
	styles, err := webui.Stylesheet()
	if err != nil {
		t.Fatal(err)
	}
	light, dark := Colours(t, product.Files)
	own := map[string]bool{}
	for _, property := range propertyPattern.FindAllStringSubmatch(styles, -1) {
		own[property[1]] = true
	}
	for _, use := range regexp.MustCompile(`var\(--([a-z0-9-]+)`).FindAllStringSubmatch(styles, -1) {
		if _, defined := light[use[1]]; !defined && !own[use[1]] {
			t.Errorf("theme.css does not define --%s", use[1])
			own[use[1]] = true
		}
	}
	for mode, colours := range map[string]map[string]string{"light": light, "dark": dark} {
		for _, pair := range pairs {
			checkContrast(t, mode, colours, pair.background, pair.text, textContrast)
			checkContrast(t, mode, colours, pair.background, pair.graphics, graphicContrast)
		}
	}
}

func checkContrast(t *testing.T, mode string, colours map[string]string, background string, foregrounds []string, required float64) {
	t.Helper()
	for _, foreground := range foregrounds {
		if ratio := contrast(t, colours[foreground], colours[background]); ratio < required {
			t.Errorf("%s: --%s on --%s has a contrast of %.2f, required %.1f", mode, foreground, background, ratio, required)
		}
	}
}

// contrast returns the contrast ratio of two colours as defined by WCAG.
func contrast(t *testing.T, a, b string) float64 {
	t.Helper()
	first, second := luminance(t, a), luminance(t, b)
	return (max(first, second) + 0.05) / (min(first, second) + 0.05)
}

func luminance(t *testing.T, colour string) float64 {
	t.Helper()
	value, err := strconv.ParseUint(colour[min(1, len(colour)):], 16, 32)
	if err != nil || len(colour) != 7 {
		t.Fatalf("%q is not a colour of the form #RRGGBB", colour)
	}
	channel := func(shift uint) float64 {
		c := float64(value>>shift&0xff) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(16) + 0.7152*channel(8) + 0.0722*channel(0)
}
