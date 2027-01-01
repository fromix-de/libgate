package webui

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestWithIDNeedsANumber(t *testing.T) {
	var got int64
	mux := http.NewServeMux()
	mux.HandleFunc("GET /things/{id}", WithID(func(_ http.ResponseWriter, _ *http.Request, id int64) { got = id }))
	for path, want := range map[string]struct {
		status int
		id     int64
	}{"/things/7": {200, 7}, "/things/x": {404, 0}, "/things/0": {404, 0}, "/things/-3": {404, 0}} {
		got = 0
		answer := httptest.NewRecorder()
		mux.ServeHTTP(answer, httptest.NewRequest(http.MethodGet, path, nil))
		if answer.Code != want.status || got != want.id {
			t.Errorf("%s = %d with id %d, want %d with %d", path, answer.Code, got, want.status, want.id)
		}
	}
}

func TestListParametersAreChecked(t *testing.T) {
	query := url.Values{"q": {"  web01 "}, "client": {"2001:db8:0::1"}}
	if got := SearchText(query); got != "web01" {
		t.Errorf("search = %q", got)
	}
	if got := QueryAddress(query); got != "2001:db8::1" {
		t.Errorf("address = %q", got)
	}
	query = url.Values{"q": {strings.Repeat("x", maxSearchLength+1)}, "client": {"web01"}}
	if search, address := SearchText(query), QueryAddress(query); search != "" || address != "" {
		t.Errorf("invalid parameters = %q, %q", search, address)
	}
}

func TestDescribeExpiry(t *testing.T) {
	if got := DescribeExpiry(time.Time{}); got != "permanent" {
		t.Errorf("no end = %q", got)
	}
	if got := DescribeExpiry(time.Date(2027, 1, 2, 3, 4, 5, 0, time.FixedZone("", 3600))); got != "until=2027-01-02T02:04:05Z" {
		t.Errorf("end = %q", got)
	}
}
