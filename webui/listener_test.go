package webui

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/config"
)

func TestWebServerRebind(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	web := NewListener(config.HTTP{ShutdownTimeout: time.Second}, nil, logger)
	web.Handle(handler, func() {})
	if err := web.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	first := web.current[0].Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- web.Run(ctx) }()
	expectServed(t, first, true)

	if err := web.Rebind("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	second := web.current[0].Addr().String()
	expectServed(t, second, true)
	expectServed(t, first, false)

	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	if err := web.Rebind(busy.Addr().String()); err == nil {
		t.Fatal("rebind to a busy port succeeded")
	}
	expectServed(t, second, true)

	// An address of the other protocol joins; the first one stays open.
	kept, port := web.current[0], strings.TrimPrefix(second, "127.0.0.1:")
	if err := web.Rebind(second + " [::1]:" + port); err != nil {
		t.Fatal(err)
	}
	if len(web.current) != 2 || web.current[0] != kept {
		t.Fatalf("listeners %v", web.current)
	}
	expectServed(t, second, true)
	expectServed(t, "[::1]:"+port, true)
	// All addresses with the same port, and back. Left out on Windows: its
	// firewall asks for a permission at every run of a test that does this.
	if runtime.GOOS != "windows" {
		if err := web.Rebind(port); err != nil {
			t.Fatal(err)
		}
		expectServed(t, second, true)
		expectServed(t, "[::1]:"+port, true)
	}
	if err := web.Rebind(second); err != nil {
		t.Fatal(err)
	}
	expectServed(t, second, true)
	expectServed(t, "[::1]:"+port, false)

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not stop")
	}
}

// TestListenWithoutOneAddress: at the start an address the system does not
// have leaves the other one.
func TestListenWithoutOneAddress(t *testing.T) {
	web := NewListener(config.HTTP{}, nil, slog.New(slog.DiscardHandler))
	if err := web.Listen("[2001:db8::1]:0"); err == nil {
		t.Fatal("foreign address opened")
	}
	if err := web.Listen("127.0.0.1:0 [2001:db8::1]:0"); err != nil || len(web.current) != 1 {
		t.Fatalf("%v, %v", web.current, err)
	}
	web.current[0].Close()
}

func expectServed(t *testing.T, address string, served bool) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	response, err := client.Get("http://" + address + "/")
	if !served {
		if err == nil {
			response.Body.Close()
			t.Fatalf("%s still served", address)
		}
		return
	}
	if err != nil {
		t.Fatalf("%s: %v", address, err)
	}
	defer response.Body.Close()
	if body, _ := io.ReadAll(response.Body); string(body) != "ok" {
		t.Fatalf("%s: %q", address, body)
	}
}
