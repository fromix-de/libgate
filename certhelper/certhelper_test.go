package certhelper

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/fromix-de/libgate/cert"
)

type status struct{ Count int }

var errKnown = errors.New("known")

func TestCall(t *testing.T) {
	var failure error
	var stdin string
	count := 0
	client := NewClient[status](func(_ context.Context, args []string, in []byte) ([]byte, error) {
		if strings.Join(args, " ") != "-config /etc/x.yaml tls csr" {
			t.Errorf("arguments = %q", args)
		}
		stdin = string(in)
		count++
		var out bytes.Buffer
		err := Answer(&out, status{count}, failure, errKnown)
		return out.Bytes(), err
	}, "/etc/x.yaml", errKnown)
	if _, loaded := client.Cached(); loaded {
		t.Error("a status before the first call")
	}
	if s, err := client.Call(t.Context(), "csr", map[string]int{"a": 1}); err != nil || s.Count != 1 || stdin != `{"a":1}` {
		t.Errorf("%+v, %v, stdin %q", s, err, stdin)
	}
	// An error keeps its text and, if it is known, its identity.
	failure = errors.Join(errors.New("first"), errKnown)
	if _, err := client.Call(t.Context(), "csr", nil); !errors.Is(err, errKnown) || err.Error() != failure.Error() || stdin != "" {
		t.Errorf("error = %v, stdin %q", err, stdin)
	}
	failure = errors.New("disk full")
	if _, err := client.Call(t.Context(), "csr", nil); err == nil || errors.Is(err, errKnown) || err.Error() != "disk full" {
		t.Errorf("error = %v", err)
	}
	if s, loaded := client.Cached(); !loaded || s.Count != 3 {
		t.Errorf("cached %+v, %v", s, loaded)
	}
	if _, err := client.Call(t.Context(), "csr", strings.Repeat("x", maxRequest)); !errors.Is(err, cert.ErrTooLarge) || count != 3 {
		t.Errorf("large request: %v, calls %d", err, count)
	}
}

func TestDecode(t *testing.T) {
	var request struct {
		Name string `json:"name"`
	}
	if err := Decode(strings.NewReader(`{"name":"x"}`), &request); err != nil || request.Name != "x" {
		t.Errorf("%+v, %v", request, err)
	}
	for _, text := range []string{"", `{"other":1}`, `{"name":"` + strings.Repeat("x", maxRequest) + `"}`} {
		if Decode(strings.NewReader(text), &request) == nil {
			t.Errorf("accepted %.20q", text)
		}
	}
}
