package webui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestLongAnswer writes an answer that takes longer than the server allows
// for ordinary ones.
func TestLongAnswer(t *testing.T) {
	const limit, parts = 200 * time.Millisecond, 4
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		answer := LongAnswer(w)
		for range parts {
			if _, err := answer.Write(make([]byte, 1<<16)); err != nil {
				t.Error(err)
			}
			time.Sleep(limit / 2)
		}
	}))
	server.Config.WriteTimeout = limit
	server.Start()
	defer server.Close()
	response, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if size, err := io.Copy(io.Discard, response.Body); err != nil || size != parts<<16 {
		t.Errorf("%d bytes, %v", size, err)
	}
}
