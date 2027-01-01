package webui

import (
	"net/http"
	"time"
)

// partTimeout limits how long a client may take for a part of a long answer.
const partTimeout = time.Minute

// LongAnswer returns w for a download of any size. The time limit of the
// server holds for an answer as a whole; here it holds for every part, so
// that a slow client gets a large file and a dead one is still dropped.
func LongAnswer(w http.ResponseWriter) http.ResponseWriter {
	return &longAnswer{ResponseWriter: w, controller: http.NewResponseController(w)}
}

type longAnswer struct {
	http.ResponseWriter
	controller *http.ResponseController
}

func (w *longAnswer) Write(part []byte) (int, error) {
	// Without support for deadlines there is none to extend.
	_ = w.controller.SetWriteDeadline(time.Now().Add(partTimeout))
	return w.ResponseWriter.Write(part)
}

// Unwrap gives http.ResponseController access to the connection.
func (w *longAnswer) Unwrap() http.ResponseWriter { return w.ResponseWriter }
