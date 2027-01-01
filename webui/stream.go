package webui

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/fromix-de/libgate/events"
)

// Stream sends the updates of broker as server-sent events until the
// browser or the server closes the connection. render appends the events of
// one update to message, see WriteEvent.
func Stream[T any](s *Server, w http.ResponseWriter, r *http.Request, broker *events.Broker[T],
	render func(ctx context.Context, message *strings.Builder, update T) error) {
	updates, unsubscribe, err := broker.Subscribe()
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer unsubscribe()
	controller := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	// Send the headers at once, so that the browser sees the stream as open
	// before the first row or keepalive.
	if err := controller.Flush(); err != nil {
		return
	}
	heartbeat := time.NewTicker(s.conf().HTTP.EventHeartbeat)
	defer heartbeat.Stop()
	for {
		var message strings.Builder
		select {
		case <-r.Context().Done():
			return
		case <-s.closing:
			return
		case <-heartbeat.C:
			// The page then asks again and leads to the sign-in.
			if current, ok := s.Auth.current(r); !ok || current.pending {
				return
			}
			message.WriteString(": keepalive\n\n")
		case update := <-updates:
			if err := render(r.Context(), &message, update); err != nil {
				s.Logger.Error("rendering live row failed", "error", err)
				return
			}
		}
		if message.Len() == 0 {
			continue
		}
		if err := s.sendEvent(controller, w, message.String()); err != nil {
			return
		}
	}
}

// WriteEvent appends an event of the live log with a rendered table row.
func WriteEvent(message *strings.Builder, html string) {
	message.WriteString("event: log\n")
	for line := range strings.SplitSeq(strings.TrimSpace(html), "\n") {
		message.WriteString("data: ")
		message.WriteString(strings.TrimRight(line, "\r"))
		message.WriteByte('\n')
	}
	message.WriteByte('\n')
}

func (s *Server) sendEvent(controller *http.ResponseController, w http.ResponseWriter, message string) error {
	if err := controller.SetWriteDeadline(time.Now().Add(s.conf().HTTP.WriteTimeout)); err != nil {
		return err
	}
	if _, err := w.Write([]byte(message)); err != nil {
		return err
	}
	return controller.Flush()
}
