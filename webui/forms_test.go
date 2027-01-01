package webui

import (
	"testing"
)

func TestRedirectTargetsStayLocal(t *testing.T) {
	cases := map[string]string{
		"/rules?client=1":       "/rules?client=1",
		"//evil.example.com/":   "/log",
		"https://evil.example/": "/log",
		"/\\evil":               "/log",
		"":                      "/log",
	}
	for input, want := range cases {
		if got := SafeReturn(input, "/log"); got != want {
			t.Errorf("safeReturn(%q) = %q, want %q", input, got, want)
		}
	}
}
