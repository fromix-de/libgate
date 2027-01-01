package webui

import (
	"net/http"
	"slices"
	"strings"

	"github.com/fromix-de/libgate/settings"
)

// The notifications tab configures the daily summary e-mail. Preview and
// test e-mail use the values of the form, so they can be checked before
// saving.

// notifyEvent is a selectable event of the notifications tab.
type notifyEvent struct {
	Key   string
	Label string // i18n key
}

// notifyGroup is a heading with its events.
type notifyGroup struct {
	Heading string // i18n key
	Events  []notifyEvent
}

// notifyGroups lists the events of the product in their order. Anomaly
// indicators are named as on the overview.
func (s *Server) notifyGroups() []notifyGroup {
	groups := []notifyGroup{{Heading: "notify.group.hosts"}, {Heading: "notify.group.anomalies"}, {Heading: "notify.group.system"}}
	for _, key := range s.Product.NotifyEvents {
		switch {
		case key == settings.EventNewHosts:
			groups[0].Events = append(groups[0].Events, notifyEvent{key, "notify.event." + key})
		case slices.Contains(s.Product.Indicators, key):
			groups[1].Events = append(groups[1].Events, notifyEvent{key, "anomaly." + key + ".title"})
		default:
			groups[2].Events = append(groups[2].Events, notifyEvent{key, "notify.event." + key})
		}
	}
	return groups
}

// loadNotify fills the data of the notifications tab. Empty texts show the
// default texts of the interface language.
func (s *Server) loadNotify(data *settingsPage) {
	n := data.Values.Notify
	translator := s.Catalog.Translator(data.Values.UI.DefaultLanguage)
	data.NotifySubject, data.NotifyBody = n.Subject, n.Body
	data.DefaultSubject, data.DefaultBody = translator.T("notify.default_subject"), translator.T("notify.default_body")
	if data.NotifySubject == "" {
		data.NotifySubject = data.DefaultSubject
	}
	if data.NotifyBody == "" {
		data.NotifyBody = data.DefaultBody
	}
	data.Recipients = strings.Join(n.Recipients, ", ")
	data.NotifyGroups = s.notifyGroups()
	data.Placeholders = settings.NotifyPlaceholders
	data.SMTP = s.Settings.CommonBase().Mail.SMTP
	if s.Notifier != nil {
		data.DefaultSender = s.Notifier.DefaultSender()
	}
}

// parseNotifications reads the notifications tab. A text equal to the
// default text of the interface language is stored empty, so that it
// follows a change of the language.
func (s *Server) parseNotifications(r *http.Request, values *settings.Values) {
	n := &values.Notify
	n.Enabled = FormBool(r, "enabled")
	n.Immediate = FormBool(r, "immediate")
	n.Recipients = nil
	for part := range strings.SplitSeq(r.PostFormValue("recipients"), ",") {
		if part = strings.TrimSpace(part); part != "" {
			n.Recipients = append(n.Recipients, part)
		}
	}
	n.Sender = strings.TrimSpace(r.PostFormValue("sender"))
	n.Time = strings.TrimSpace(r.PostFormValue("time"))
	selected := r.PostForm["event"]
	n.Events = []string{}
	for _, key := range s.Product.NotifyEvents {
		if slices.Contains(selected, key) {
			n.Events = append(n.Events, key)
		}
	}
	translator := s.Catalog.Translator(values.UI.DefaultLanguage)
	n.Subject = strings.TrimSpace(r.PostFormValue("subject"))
	if n.Subject == translator.T("notify.default_subject") {
		n.Subject = ""
	}
	n.Body = strings.TrimSpace(strings.ReplaceAll(r.PostFormValue("body"), "\r\n", "\n"))
	if n.Body == strings.TrimSpace(translator.T("notify.default_body")) {
		n.Body = ""
	}
}

// handleNotification shows a preview, sends a test e-mail or restores the
// default texts.
func (s *Server) handleNotification(w http.ResponseWriter, r *http.Request) {
	back := "/settings?tab=notifications"
	if s.Notifier == nil {
		s.Fail(w, r, back, ErrInvalidInput)
		return
	}
	values := s.Settings.Common()
	s.parseNotifications(r, &values)
	action := r.PathValue("action")
	if action == "reset" {
		values.Notify.Subject, values.Notify.Body = "", ""
		s.saveNotifications(w, r, values)
		return
	}
	data := s.settingsPage(TabNotifications, values)
	if err := s.Settings.CheckCommon(values, s.Catalog.Languages()); err != nil {
		data.Error = s.saveErrorText(r, err)
		s.renderSettings(w, r, http.StatusBadRequest, data)
		return
	}
	switch action {
	case "preview":
		preview := s.Notifier.Preview(values)
		data.Preview = &preview
	case "test":
		if err := s.Notifier.SendTest(r.Context(), values); err != nil {
			s.Logger.Warn("test e-mail failed", "error", err)
			data.TestError = err.Error()
			s.renderSettings(w, r, http.StatusBadGateway, data)
			return
		}
		if err := s.Audit(r.Context(), s.Store.Q(), r, "notify.test", strings.Join(values.Notify.Recipients, ",")); err != nil {
			s.Logger.Error("audit failed", "error", err)
		}
		data.TestSent = true
	default:
		http.NotFound(w, r)
		return
	}
	s.renderSettings(w, r, http.StatusOK, data)
}

// saveNotifications stores the values of the notifications tab. Switching
// the notification on marks the most recent scheduled time as done.
func (s *Server) saveNotifications(w http.ResponseWriter, r *http.Request, values settings.Values) {
	wasEnabled := s.Settings.Common().Notify.Enabled
	if !s.saveSettings(w, r, TabNotifications, values) {
		return
	}
	if values.Notify.Enabled && !wasEnabled && s.Notifier != nil {
		if err := s.Notifier.Arm(r.Context(), values); err != nil {
			s.Fail(w, r, "/settings?tab=notifications", err)
			return
		}
	}
	Redirect(w, r, "/settings?tab=notifications", "saved")
}
