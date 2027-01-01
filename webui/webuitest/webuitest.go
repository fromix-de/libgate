// Package webuitest checks in the tests of all products that a settings
// form of a rendered page really takes effect: it fills in the form like a
// browser, saves it in the draft, activates the draft and reads the page
// again.
package webuitest

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// Form is a form of a page with the values a browser would send unchanged.
type Form struct {
	Action string
	Values url.Values
}

// Forms reads all forms of a page.
func Forms(t *testing.T, page string) []Form {
	t.Helper()
	root, err := html.Parse(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	var forms []Form
	// A control may name its form by id instead of standing in it.
	owner := map[string]int{}
	for n := range root.Descendants() {
		if n.Type == html.ElementNode && n.Data == "form" {
			if id := attr(n, "id"); id != "" {
				owner[id] = len(forms)
			}
			forms = append(forms, Form{attr(n, "action"), url.Values{}})
		}
	}
	count := 0
	var walk func(n *html.Node, form int)
	walk = func(n *html.Node, form int) {
		if n.Type == html.ElementNode {
			if n.Data == "form" {
				form = count
				count++
			}
			form := form
			if named, ok := owner[attr(n, "form")]; ok {
				form = named
			}
			if name := attr(n, "name"); form >= 0 && name != "" && !has(n, "disabled") {
				if value, ok := control(n); ok {
					forms[form].Values.Add(name, value)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, form)
		}
	}
	walk(root, -1)
	return forms
}

// control returns the value a control sends.
func control(n *html.Node) (string, bool) {
	switch n.Data {
	case "input":
		switch attr(n, "type") {
		case "checkbox", "radio":
			return attr(n, "value"), has(n, "checked")
		case "submit", "button", "file":
			return "", false
		}
		return attr(n, "value"), true
	case "textarea":
		// The first line break of a text area is not part of the value.
		return strings.TrimPrefix(text(n), "\n"), true
	case "select":
		value, found := "", false
		for option := range n.Descendants() {
			if option.Type == html.ElementNode && option.Data == "option" && (!found || has(option, "selected")) {
				value, found = attr(option, "value"), true
				if !has(option, "value") {
					value = text(option)
				}
			}
		}
		return value, found
	}
	return "", false
}

func has(n *html.Node, name string) bool {
	for _, a := range n.Attr {
		if a.Key == name {
			return true
		}
	}
	return false
}

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

func text(n *html.Node) string {
	var b strings.Builder
	for c := range n.Descendants() {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
		}
	}
	return b.String()
}

// Site is the web interface under test for a signed-in administrator. Post
// adds the CSRF token.
type Site struct {
	Get      func(path string) *httptest.ResponseRecorder
	Post     func(path string, form url.Values) *httptest.ResponseRecorder
	Password string
}

// Change is one change of a form: Match selects the form among those with
// the same action, Set are the new values; an empty value of a checkbox
// ("-") switches it off.
type Change struct {
	Page, Action string
	Match        map[string]string
	Set          map[string]string
}

// Form returns the form of the page a change applies to, with its values.
func (s Site) Form(t *testing.T, c Change) url.Values {
	t.Helper()
	page := s.Get(c.Page)
	if page.Code != http.StatusOK {
		t.Fatalf("%s: %d", c.Page, page.Code)
	}
next:
	for _, form := range Forms(t, page.Body.String()) {
		if form.Action != c.Action {
			continue
		}
		for name, value := range c.Match {
			if form.Values.Get(name) != value {
				continue next
			}
		}
		return form.Values
	}
	t.Fatalf("%s has no form for %s %v", c.Page, c.Action, c.Match)
	return nil
}

// Draft saves the changed form in the draft.
func (s Site) Draft(t *testing.T, c Change) {
	t.Helper()
	form := s.Form(t, c)
	if form.Get("_draft") == "" {
		t.Fatalf("%s %s is not saved in the draft", c.Page, c.Action)
	}
	for name, value := range c.Set {
		if value == "-" {
			form.Del(name)
		} else {
			form.Set(name, value)
		}
	}
	form.Set("_back", c.Page)
	r := s.Post(c.Action, form)
	if location := r.Header().Get("Location"); !strings.Contains(location, "ok=drafted") {
		t.Fatalf("%s: draft not saved: %d %s", c.Action, r.Code, location)
	}
}

// Activate activates the draft and returns the page with the result.
func (s Site) Activate(t *testing.T) string {
	t.Helper()
	r := s.Post("/settings/activate", url.Values{"password": {s.Password}})
	if r.Code != http.StatusOK {
		t.Fatalf("activate: %d %s", r.Code, r.Header().Get("Location"))
	}
	return r.Body.String()
}

// Applied saves and activates each change alone and checks that the page
// then shows the new values as current ones.
func (s Site) Applied(t *testing.T, changes []Change) {
	t.Helper()
	for _, c := range changes {
		t.Run(strings.TrimPrefix(c.Action, "/"), func(t *testing.T) {
			s.Draft(t, c)
			result := s.Activate(t)
			if review := s.Get("/settings/review").Body.String(); strings.Contains(review, `action="/settings/activate"`) {
				t.Fatalf("not activated:\n%s", alerts(t, result))
			}
			match := map[string]string{}
			for name, value := range c.Match {
				match[name] = value
				if set, ok := c.Set[name]; ok {
					match[name] = set
				}
			}
			now := s.Form(t, Change{Page: c.Page, Action: c.Action, Match: match})
			for name, want := range c.Set {
				if strings.HasSuffix(name, "_password") {
					continue // never shown
				}
				if want == "-" {
					want = ""
				}
				if got := now.Get(name); got != want {
					t.Errorf("%s = %q after activation, want %q", name, got, want)
				}
			}
		})
	}
}

// alerts returns the messages of a page.
func alerts(t *testing.T, page string) string {
	root, err := html.Parse(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for n := range root.Descendants() {
		if n.Type == html.ElementNode && attr(n, "role") == "alert" {
			out = append(out, strings.Join(strings.Fields(text(n)), " "))
		}
	}
	return strings.Join(out, "\n")
}
