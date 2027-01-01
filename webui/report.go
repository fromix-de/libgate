package webui

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"time"

	"github.com/fromix-de/libgate/report"
)

// unsafeFileChars are replaced in the host name part of a file name.
var unsafeFileChars = regexp.MustCompile(`[^A-Za-z0-9.-]`)

// ReportMeta describes this system and an export at now by the signed-in
// user.
func (s *Server) ReportMeta(r *http.Request, now time.Time) report.Meta {
	return report.Meta{
		Product:     s.conf().Product.Name,
		Version:     s.Version,
		Hostname:    s.Hostname,
		GeneratedBy: CurrentUser(r).Username,
		GeneratedAt: now,
		Location:    s.Settings.Location(),
	}
}

// SendReport sends a report as PDF named <name>-<hostname>-<time>.pdf. The
// export is recorded in the audit log with the SHA-256 checksum of the file
// before the file is sent, so that an archived report can be matched to its
// entry.
func (s *Server) SendReport(w http.ResponseWriter, r *http.Request, name string, now time.Time, content []byte) {
	s.sendPDF(w, r, name, now, content, "report.export", "")
}

// sendPDF sends a PDF like SendReport and records it as action with details
// in front of the checksum.
func (s *Server) sendPDF(w http.ResponseWriter, r *http.Request, name string, now time.Time, content []byte, action, details string) {
	sum := sha256.Sum256(content)
	if err := s.Audit(r.Context(), s.Store.Q(), r, action, details+"sha256="+hex.EncodeToString(sum[:])); err != nil {
		s.ServerError(w, r, err)
		return
	}
	file := name + "-" + unsafeFileChars.ReplaceAllString(s.Hostname, "_") + "-" + now.In(s.Settings.Location()).Format("2006-01-02-1504") + ".pdf"
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+file+`"`)
	if _, err := w.Write(content); err != nil {
		s.Logger.Debug("writing report failed", "error", err)
	}
}
