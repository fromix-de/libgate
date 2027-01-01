package webui

import (
	"bytes"
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/pdf"
	"github.com/fromix-de/libgate/report"
	"github.com/fromix-de/libgate/store"
)

// maxAuditExport limits the entries of one PDF.
const maxAuditExport = 10_000

// auditQuery is the filter of the audit log as submitted: days in the
// configured time zone and a user name, each optional.
type auditQuery struct {
	From, To string
	Username string
}

// Encode returns the filter as URL query string (without "?").
func (q auditQuery) Encode() string { return q.values().Encode() }

func (q auditQuery) values() url.Values {
	values := url.Values{}
	for name, value := range map[string]string{"from": q.From, "to": q.To, "user": q.Username} {
		if value != "" {
			values.Set(name, value)
		}
	}
	return values
}

// filter returns the filter for the database; the last day is included. It
// reports false for an invalid period.
func (q auditQuery) filter(location *time.Location) (store.AuditFilter, bool) {
	filter := store.AuditFilter{Username: q.Username}
	var err error
	if q.From != "" {
		if filter.From, err = time.ParseInLocation(dateLayout, q.From, location); err != nil {
			return store.AuditFilter{}, false
		}
	}
	if q.To != "" {
		last, err := time.ParseInLocation(dateLayout, q.To, location)
		if err != nil || last.Before(filter.From) {
			return store.AuditFilter{}, false
		}
		filter.To = last.AddDate(0, 0, 1)
	}
	return filter, true
}

// period describes the selected days.
func (q auditQuery) period(t i18n.Translator) string {
	switch {
	case q.From != "" && q.To != "":
		return t.T("audit.report.period_both", q.From, q.To)
	case q.From != "":
		return t.T("audit.report.period_from", q.From)
	case q.To != "":
		return t.T("audit.report.period_to", q.To)
	}
	return t.T("audit.report.all")
}

type auditPage struct {
	Query   auditQuery
	Invalid bool
	Users   []string
	store.AuditSummary
	Entries []store.AuditEntry
	// Number is the page shown, from 1 to Pages.
	Number, Pages int
	RetentionDays int
	MaxExport     int
}

// ExportURL returns the address of the report with the same filter.
func (p auditPage) ExportURL() string { return WithQuery("/audit/export.pdf", p.Query.values()) }

// PageURL returns the address of another page with the same filter.
func (p auditPage) PageURL(offset int) string {
	values := p.Query.values()
	values.Set("page", strconv.Itoa(p.Number+offset))
	return WithQuery("/audit", values)
}

func readAuditQuery(r *http.Request) auditQuery {
	values := r.URL.Query()
	return auditQuery{From: values.Get("from"), To: values.Get("to"), Username: values.Get("user")}
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	data, err := s.loadAudit(r)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	s.Renderer.Render(w, r, http.StatusOK, "audit", "nav.audit", data)
}

func (s *Server) loadAudit(r *http.Request) (auditPage, error) {
	ctx, q := r.Context(), s.Store.Q()
	data := auditPage{Query: readAuditQuery(r), RetentionDays: s.conf().Audit.RetentionDays, MaxExport: maxAuditExport}
	filter, valid := data.Query.filter(s.Renderer.Location())
	if data.Invalid = !valid; data.Invalid {
		data.Query = auditQuery{}
	}
	var err error
	if data.Users, err = q.ListAuditUsers(ctx); err != nil {
		return data, err
	}
	if data.AuditSummary, err = q.SummarizeAudit(ctx, filter); err != nil {
		return data, err
	}
	size := s.conf().UI.PageSize
	data.Pages = max(1, (data.Count+size-1)/size)
	data.Number = int(min(max(1, QueryID(r, "page")), int64(data.Pages)))
	data.Entries, err = q.ListAudit(ctx, filter, (data.Number-1)*size, size)
	return data, err
}

// handleAuditExport sends the selected entries as PDF. The export is
// recorded like a report, with the filter.
func (s *Server) handleAuditExport(w http.ResponseWriter, r *http.Request) {
	ctx, q, now := r.Context(), s.Store.Q(), s.Now()
	query := readAuditQuery(r)
	filter, valid := query.filter(s.Renderer.Location())
	if !valid {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	entries, err := q.ListAudit(ctx, filter, 0, maxAuditExport+1)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	translator := s.Renderer.Translator(r)
	if len(entries) > maxAuditExport {
		http.Error(w, translator.T("audit.export_limit", strconv.Itoa(maxAuditExport)), http.StatusBadRequest)
		return
	}
	var buffer bytes.Buffer
	if err := s.renderAudit(&buffer, query, entries, s.ReportMeta(r, now), translator); err != nil {
		s.ServerError(w, r, err)
		return
	}
	details := fmt.Sprintf("entries=%d from=%s to=%s user=%q ", len(entries), cmp.Or(query.From, "-"), cmp.Or(query.To, "-"), query.Username)
	s.sendPDF(w, r, "audit-log", now, buffer.Bytes(), "audit.export", details)
}

func (s *Server) renderAudit(buffer *bytes.Buffer, query auditQuery, entries []store.AuditEntry, meta report.Meta, t i18n.Translator) error {
	b := report.New(t.T("nav.audit"), meta, s.Product.ReportColors, t)
	b.Cover(report.Cover{
		Figures: []report.Figure{{Value: len(entries), Label: t.T("audit.report.entries")}},
		Details: [][2]string{
			{t.T("audit.report.period"), query.period(t)},
			{t.T("user.username"), cmp.Or(query.Username, t.T("audit.report.all"))},
			{t.T("audit.report.timezone"), meta.Location.String()},
		},
		Intro: t.T("audit.report.intro"),
	})
	b.Space(14)
	if len(entries) == 0 {
		b.Text(t.T("audit.empty"))
		return b.Write(buffer, t.T("audit.report.footer", meta.Hostname, b.DateTime(meta.GeneratedAt)))
	}
	rows := make([][]pdf.Cell, len(entries))
	for i, entry := range entries {
		rows[i] = []pdf.Cell{
			{Text: entry.Time.In(meta.Location).Format("2006-01-02 15:04:05")},
			{Text: entry.Username},
			{Text: entry.RemoteAddr},
			{Text: entry.Action},
			{Text: entry.Details, Font: pdf.Mono},
		}
	}
	b.Table(pdf.Table{Size: report.TableSize - 0.5, Rows: rows, Columns: []pdf.Column{
		{Title: t.T("log.time"), Width: 0.18}, {Title: t.T("user.username"), Width: 0.14}, {Title: t.T("audit.remote"), Width: 0.15},
		{Title: t.T("audit.action"), Width: 0.17}, {Title: t.T("audit.details"), Width: 0.36},
	}})
	return b.Write(buffer, t.T("audit.report.footer", meta.Hostname, b.DateTime(meta.GeneratedAt)))
}
