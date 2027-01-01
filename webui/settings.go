package webui

import (
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/fromix-de/libgate/backup"
	"github.com/fromix-de/libgate/cert"
	"github.com/fromix-de/libgate/directory"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/notify"
	"github.com/fromix-de/libgate/redact"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/validate"
)

// The settings page edits the values of settings.yaml, shows the system
// values of config.yaml read-only, offers a backup download and lists the
// nightly backups. A product adds its own tabs.

// Tabs of the settings page provided by the core.
const (
	TabApprovals     = "approvals"
	TabDisplay       = "display"
	TabRetention     = "retention"
	TabWeb           = "web"
	TabNotifications = "notifications"
	TabBackup        = "backup"
	TabDirectory     = "directory"     // directory service that checks logins
	TabDocumentation = "documentation" // details of the operator, on documentationPath
	TabFile          = "file"
	// TabAnomalies has the texts of the core and the form of the product.
	TabAnomalies = "anomalies"
)

// formPasswords is the form with the rules for passwords. It is saved like a
// tab but stands on the page of the users.
const formPasswords = "passwords"

type settingsPage struct {
	Tab    string
	Tabs   []string
	Values settings.Values
	// Defaults are the values of config.yaml, the standard the advanced
	// settings are compared with.
	Defaults settings.Values
	Notice   string
	// AutoCreateHosts shows the setting Clients.AutoCreate.
	AutoCreateHosts bool
	// Extra is the data of a tab of the product.
	Extra any
	// WebTLS and WebCertFile describe how the web interface is served.
	WebTLS      bool
	WebCertFile string
	TTLText     string
	Default     string
	MaxCustom   string
	Languages   []string
	DNSHost     string // DNS.Resolver split for the form
	DNSPort     string
	// DefaultDNSHost and DefaultDNSPort are the same of Defaults,
	// DefaultMaxCustom is its longest free duration.
	DefaultDNSHost, DefaultDNSPort, DefaultMaxCustom string
	Error                                            string
	Failure                                          string // of a check, shown as it is
	Path                                             string
	Content                                          string
	System                                           []SystemValue
	KeyTypes                                         []string
	// Notifications tab.
	NotifySubject string
	NotifyBody    string
	// DefaultSubject and DefaultBody are the texts without texts of one's own.
	DefaultSubject, DefaultBody string
	Recipients                  string
	DefaultSender               string
	SMTP                        string
	NotifyGroups                []notifyGroup
	Placeholders                []string
	Preview                     *notify.Message
	TestSent                    bool
	TestError                   string
	// WebCert is the certificate of the web interface (web tab); nil when
	// the web interface is served over plain HTTP.
	WebCert *webCertView
	// Backup tab: the nightly backups, the error of the last one and an
	// error reading the directory.
	BackupDir       string
	BackupDatabase  string
	BackupFiles     []backup.File
	BackupError     string
	BackupListError string
	BackupKeepMax   int
	// Directory tab: the servers as the form shows them and whether the
	// service is active, so that a sign-in can be tried.
	DirectoryServers string
	DirectoryKinds   []string
	DirectoryActive  bool
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	tab := r.URL.Query().Get("tab")
	if tab == "" && r.URL.Path == "/settings" {
		s.handleSettingsOverview(w, r)
		return
	}
	if tab == TabDocumentation {
		http.Redirect(w, r, documentationPath, http.StatusSeeOther)
		return
	}
	if !slices.Contains(s.Product.SettingsTabs, tab) {
		http.Redirect(w, r, "/settings", http.StatusSeeOther)
		return
	}
	data := s.settingsPage(tab, s.Settings.Common())
	if extra, ok := s.extension.Tabs[tab]; ok {
		var err error
		if data.Extra, err = extra.Load(r); err != nil {
			s.ServerError(w, r, err)
			return
		}
	}
	s.renderSettings(w, r, http.StatusOK, data)
}

// settingsPath returns the page that shows a tab of the settings.
func settingsPath(tab string) string {
	switch tab {
	case TabDocumentation:
		return documentationPath
	case formPasswords:
		return usersPath
	}
	return "/settings?tab=" + tab
}

func (s *Server) settingsPage(tab string, values settings.Values) settingsPage {
	data := settingsPage{Tab: tab, Tabs: s.Product.SettingsTabs, Values: values, Languages: s.Catalog.Languages(),
		Path: s.Settings.Path(), KeyTypes: cert.KeyTypes, WebTLS: s.Config.HTTP.TLS, WebCertFile: s.Config.HTTP.CertFile,
		AutoCreateHosts: s.Product.AutoCreateHosts, BackupKeepMax: settings.MaxBackupKeep, BackupDatabase: backup.DatabaseName(s.Product.Info)}
	data.Defaults = settings.FromConfig(s.Settings.CommonBase(), s.Product.NotifyEvents)
	data.DNSHost, data.DNSPort = splitDNSServer(values.DNS.Resolver)
	data.DefaultDNSHost, data.DefaultDNSPort = splitDNSServer(data.Defaults.DNS.Resolver)
	var choices []string
	for _, choice := range values.Rules.TTLChoices {
		choices = append(choices, settings.FormatDuration(choice))
	}
	data.TTLText = strings.Join(choices, ", ")
	data.Default = settings.FormatDuration(values.Rules.DefaultTTL)
	data.MaxCustom = settings.FormatDuration(values.Rules.MaxCustomTTL)
	data.DefaultMaxCustom = settings.FormatDuration(data.Defaults.Rules.MaxCustomTTL)
	if tab == TabNotifications {
		s.loadNotify(&data)
	}
	if tab == TabDirectory {
		data.DirectoryKinds, data.DirectoryServers = directory.Kinds, strings.Join(values.Directory.Servers, ", ")
		data.DirectoryActive = s.Settings.Common().Directory.Enabled
	}
	if tab == TabFile {
		if content, err := s.Settings.Content(); err == nil {
			data.Content = redact.Text(string(content))
		} else {
			data.Error = err.Error()
		}
		data.System = s.systemValues()
	}
	return data
}

// renderSettings shows the settings page. The web tab also describes the
// certificate, the backup tab lists the stored backups.
func (s *Server) renderSettings(w http.ResponseWriter, r *http.Request, status int, data settingsPage) {
	if data.Error != "" {
		ReplayError(r, data.Error)
	}
	if data.Notice != "" {
		ReplayNotice(r, data.Notice)
	}
	switch data.Tab {
	case TabDocumentation:
		s.showDocumentation(w, r, status, data.Values, data.Error)
		return
	case formPasswords:
		s.showUsers(w, r, status, data.Values, data.Error)
		return
	case TabWeb:
		s.loadWebCertificate(r, &data)
	case TabBackup:
		s.loadBackups(r, &data)
	}
	s.Renderer.Render(w, r, status, "settings", "settings.tab."+data.Tab, data)
}

// handleSaveSettings stores the fields of one tab.
func (s *Server) handleSaveSettings(w http.ResponseWriter, r *http.Request) {
	tab := r.PathValue("tab")
	values := s.Settings.Common()
	auditDays := values.Retention.AuditDays
	switch tab {
	case TabApprovals, TabDisplay, TabRetention, TabDirectory, formPasswords:
		parse := map[string]func(*http.Request, *settings.Values) error{TabApprovals: s.parseApprovals, TabDisplay: parseDisplay,
			TabRetention: parseRetention, TabDirectory: parseDirectory, formPasswords: parsePasswords}[tab]
		if err := parse(r, &values); err != nil {
			s.settingsError(w, r, tab, values, s.saveErrorText(r, err))
			return
		}
	case TabWeb:
		values.Web.Listen = strings.Join(strings.Fields(r.PostFormValue("web_listen")), " ")
		if values.Web.Listen != s.Settings.Common().Web.Listen {
			s.moveWebInterface(w, r, values)
			return
		}
	case TabDocumentation:
		parseDocumentation(r, &values)
	case TabNotifications:
		s.parseNotifications(r, &values)
		s.saveNotifications(w, r, values)
		return
	default:
		s.saveExtensionTab(w, r, tab)
		return
	}
	if s.saveSettings(w, r, tab, values) {
		if values.Retention.AuditDays != auditDays {
			details := fmt.Sprintf("days=%d before=%d", values.Retention.AuditDays, auditDays)
			if err := s.Audit(r.Context(), s.Store.Q(), r, "audit.retention", details); err != nil {
				s.Logger.Error("audit failed", "error", err)
			}
		}
		Redirect(w, r, settingsPath(tab), "saved")
	}
}

// saveExtensionTab stores a tab of the product. On an error it shows the
// tab again with the message.
func (s *Server) saveExtensionTab(w http.ResponseWriter, r *http.Request, tab string) {
	extra, ok := s.extension.Tabs[tab]
	if !ok || extra.Save == nil {
		http.NotFound(w, r)
		return
	}
	submitted, err := extra.Save(r)
	_ = Checked(r, err) // shown below
	if err != nil {
		data := s.settingsPage(tab, s.Settings.Common())
		data.Extra, data.Error = submitted, s.saveErrorText(r, err)
		s.renderSettings(w, r, http.StatusBadRequest, data)
		return
	}
	if Checking(r) {
		return
	}
	s.auditSettings(r, tab)
	Redirect(w, r, "/settings?tab="+tab, "saved")
}

// saveErrorText returns the message for an error of saving the settings.
func (s *Server) saveErrorText(r *http.Request, err error) string {
	t := s.Renderer.Translator(r)
	if errors.Is(err, settings.ErrChangedOnDisk) {
		return t.T("settings.changed_on_disk")
	}
	if errors.Is(err, settings.ErrChangedMeanwhile) {
		return t.T("flash.settings_outdated")
	}
	if field, ok := errors.AsType[*validate.FieldError](err); ok {
		text := t.T("value."+field.Rule, field.Args...)
		if key := s.fieldLabel(field.Field); key != "" {
			return t.T(key) + ": " + text
		}
		return field.Field + ": " + text
	}
	return err.Error()
}

// fieldLabels are the labels of the fields by their key in the settings file
// or their name in the form.
var fieldLabels = map[string]string{
	"product.footer":           "settings.product_footer",
	"ui.default_language":      "settings.default_language",
	"ui.timezone":              "settings.timezone",
	"ui.page_size":             "settings.page_size",
	"page_size":                "settings.page_size",
	"ui.live_rows":             "settings.live_rows",
	"live_rows":                "settings.live_rows",
	"dns.resolver":             "settings.dns_resolver",
	"auth.min_password_length": "settings.min_password_length",
	"min_password_length":      "settings.min_password_length",
	"auth.session_idle":        "settings.session_idle",
	"session_idle":             "settings.session_idle",
	"auth.session_max":         "settings.session_max",
	"session_max":              "settings.session_max",
	"directory.kind":           "directory.kind",
	"directory.servers":        "directory.servers",
	"directory.domain":         "directory.domain",
	"directory.user_dn":        "directory.user_dn",
	"directory.admin_group":    "directory.admin_group",
	"directory.system_group":   "directory.system_group",
	"directory.rules_group":    "directory.rules_group",
	"directory.approval_group": "directory.approval_group",
	"directory.audit_group":    "directory.audit_group",
	"directory.viewer_group":   "directory.viewer_group",
	"directory.ca":             "directory.ca",
	"rules.ttl_choices":        "settings.ttl_choices",
	"ttl_choices":              "settings.ttl_choices",
	"rules.default_ttl":        "settings.default_ttl",
	"default_ttl":              "settings.default_ttl",
	"rules.max_custom_ttl":     "settings.max_custom_ttl",
	"max_custom_ttl":           "settings.max_custom_ttl",
	"logs.retention_days":      "settings.log_days",
	"log_days":                 "settings.log_days",
	"stats.retention_days":     "settings.stats_days",
	"stats_days":               "settings.stats_days",
	"audit.retention_days":     "settings.audit_days",
	"audit_days":               "settings.audit_days",
	"http.listen":              "settings.web_listen",
	"backup.time":              "backup.time",
	"backup.keep":              "backup.keep",
	"keep":                     "backup.keep",
	"notifications.recipients": "notify.recipients",
	"notifications.sender":     "notify.sender",
	"notifications.time":       "notify.time",
	"notifications.subject":    "notify.subject",
	"notifications.body":       "notify.body",
}

// fieldLabel returns the text key of a field, empty for an unknown one.
func (s *Server) fieldLabel(field string) string {
	if key := fieldLabels[field]; key != "" {
		return key
	}
	if name, ok := strings.CutPrefix(field, "documentation."); ok {
		return "systemdoc." + name
	}
	if key := s.extension.FieldLabels[field]; key != "" {
		return key
	}
	// The thresholds of the indicators: a key of the file or a form field.
	threshold := strings.TrimPrefix(field, "anomalies.")
	if strings.HasPrefix(threshold, "certificate") {
		return "settings.warn_days"
	}
	best := ""
	for _, indicator := range s.Product.Indicators {
		if strings.HasPrefix(threshold, indicator) && len(indicator) > len(best) {
			best = indicator
		}
	}
	if best == "" {
		return ""
	}
	return "anomaly." + best + ".title"
}

func (s *Server) auditSettings(r *http.Request, tab string) {
	if err := s.Audit(r.Context(), s.Store.Q(), r, "settings.save", "tab="+tab); err != nil {
		s.Logger.Error("audit failed", "error", err)
	}
}

// systemValues lists the values that can only be changed in config.yaml.
func (s *Server) systemValues() []SystemValue {
	cfg := s.Settings.CommonBase()
	values := []SystemValue{
		{"config", cfg.Path},
		{"settings_file", cfg.SettingsFile},
		{"http.tls", strconv.FormatBool(cfg.HTTP.TLS)},
		{"http.cert_file", cfg.HTTP.CertFile},
		{"http.key_file", cfg.HTTP.KeyFile},
		{"database.path", cfg.Database.Path},
		{"database.backup_dir", cfg.Database.BackupDir},
	}
	if s.extension.SystemValues != nil {
		values = append(values, s.extension.SystemValues()...)
	}
	return append(values,
		SystemValue{"mail.smtp", cfg.Mail.SMTP},
		SystemValue{"sandbox.enabled", strconv.FormatBool(cfg.Sandbox.Enabled)})
}

// settingsError shows tab with the submitted values and message.
func (s *Server) settingsError(w http.ResponseWriter, r *http.Request, tab string, values settings.Values, message string) {
	data := s.settingsPage(tab, values)
	data.Error = message
	s.renderSettings(w, r, http.StatusBadRequest, data)
}

// saveSettings stores values and records the change. On an error it shows
// the tab again with the message and reports false.
// While the form is only checked for the draft nothing is stored and it
// reports false as well.
func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request, tab string, values settings.Values) bool {
	if Checking(r) {
		if err := Checked(r, s.Settings.CheckCommon(values, s.Catalog.Languages())); err != nil {
			s.settingsError(w, r, tab, values, s.saveErrorText(r, err))
		}
		return false
	}
	if err := s.Settings.SaveCommon(values, s.Catalog.Languages()); err != nil {
		if settings.Outdated(err) {
			values = s.Settings.Common()
		}
		s.settingsError(w, r, tab, values, s.saveErrorText(r, err))
		return false
	}
	s.auditSettings(r, tab)
	return true
}

// FormInt parses an integer form value.
func FormInt(r *http.Request, name string) (int, error) {
	value, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue(name)))
	if err != nil {
		return 0, fieldInput(name, validate.RuleNumber)
	}
	return value, nil
}

// fieldInput reports a form field that cannot be read.
func fieldInput(name, rule string) error {
	err := validate.Field(name, rule)
	err.Cause = ErrInvalidInput
	return err
}

// FormFloat parses a decimal form value with a point or a comma.
func FormFloat(r *http.Request, name string) (float64, error) {
	value, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(r.PostFormValue(name)), ",", ".", 1), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, fieldInput(name, validate.RuleDecimal)
	}
	return value, nil
}

// FormBool reports whether a checkbox is set.
func FormBool(r *http.Request, name string) bool { return r.PostFormValue(name) == "1" }

func formDuration(r *http.Request, name string) (time.Duration, error) {
	value, err := time.ParseDuration(strings.TrimSpace(r.PostFormValue(name)))
	if err != nil {
		return 0, fieldInput(name, validate.RuleDuration)
	}
	return value, nil
}

func parseDisplay(r *http.Request, values *settings.Values) error {
	values.Product.Footer = strings.TrimSpace(r.PostFormValue("product_footer"))
	values.UI.DefaultLanguage = r.PostFormValue("default_language")
	values.UI.Timezone = strings.TrimSpace(r.PostFormValue("timezone"))
	var err error
	if values.UI.PageSize, err = FormInt(r, "page_size"); err != nil {
		return err
	}
	values.UI.LiveRows, err = FormInt(r, "live_rows")
	return err
}

func parsePasswords(r *http.Request, values *settings.Values) error {
	var err error
	if values.Auth.MinPasswordLength, err = FormInt(r, "min_password_length"); err != nil {
		return err
	}
	minutes, err := FormInt(r, "session_idle")
	if err != nil {
		return err
	}
	hours, err := FormInt(r, "session_max")
	if err != nil {
		return err
	}
	// Out of range either way; without this the product could overflow.
	values.Auth.SessionIdle = time.Duration(min(minutes, 1<<20)) * time.Minute
	values.Auth.SessionMax = time.Duration(min(hours, 1<<20)) * time.Hour
	return nil
}

func parseDirectory(r *http.Request, values *settings.Values) error {
	field := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	values.Directory = directory.Config{
		Enabled: r.PostFormValue("enabled") == "1",
		Kind:    field("kind"),
		Servers: strings.FieldsFunc(strings.ToLower(field("servers")), func(c rune) bool { return c == ',' || c == ';' || unicode.IsSpace(c) }),
		Domain:  strings.ToLower(field("domain")), UserDN: field("user_dn"),
		AdminGroup: field("admin_group"), SystemGroup: field("system_group"), RulesGroup: field("rules_group"),
		ApprovalGroup: field("approval_group"), AuditGroup: field("audit_group"), ViewerGroup: field("viewer_group"),
		CA: strings.ReplaceAll(field("ca"), "\r\n", "\n"),
	}
	return nil
}

// handleDirectoryTest signs in to the active directory service without
// opening a session and shows the answer with its reason.
func (s *Server) handleDirectoryTest(w http.ResponseWriter, r *http.Request) {
	name := r.PostFormValue("username")
	roles, err := s.Auth.testDirectory(r.Context(), name, r.PostFormValue("password"))
	data := s.settingsPage(TabDirectory, s.Settings.Common())
	t, status := s.Renderer.Translator(r), http.StatusOK
	result := "refused"
	if err == nil {
		result = string(roles)
		data.Notice = t.T("directory.test_ok", name, RoleNames(t, roles))
	} else {
		status = http.StatusBadGateway
		data.Failure = directoryFailure(t, err)
	}
	if auditErr := s.Audit(r.Context(), s.Store.Q(), r, "settings.directory_test", result); auditErr != nil {
		s.Logger.Error("audit failed", "error", auditErr)
	}
	s.renderSettings(w, r, status, data)
}

// directoryFailure explains to an administrator why a sign-in with the
// directory service does not work.
func directoryFailure(t i18n.Translator, err error) string {
	switch {
	case errors.Is(err, errThrottled):
		return t.T("flash.throttled")
	case errors.Is(err, directory.ErrNoGroup):
		return t.T("directory.test_no_group")
	case errors.Is(err, directory.ErrRefused):
		return t.T("directory.test_refused")
	}
	return t.T("directory.test_failed", err)
}

// dnsServer joins the address and the port of the form; without a port
// field the address may carry its port, without any port it is 53.
func dnsServer(value, port string) string {
	value, port = strings.TrimSpace(value), strings.TrimSpace(port)
	address, err := netip.ParseAddr(value)
	if err != nil {
		return value
	}
	number := uint16(53)
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return value + ":" + port
		}
		number = uint16(n)
	}
	return netip.AddrPortFrom(address, number).String()
}

// splitDNSServer shows a stored server as address and port.
func splitDNSServer(value string) (string, string) {
	if ap, err := netip.ParseAddrPort(value); err == nil {
		return ap.Addr().String(), strconv.Itoa(int(ap.Port()))
	}
	return value, "53"
}

func (s *Server) parseApprovals(r *http.Request, values *settings.Values) error {
	if s.Product.AutoCreateHosts {
		values.Clients.AutoCreate = FormBool(r, "auto_create")
	}
	values.DNS.Resolver = dnsServer(r.PostFormValue("dns_resolver"), r.PostFormValue("dns_port"))
	var choices []time.Duration
	for part := range strings.SplitSeq(r.PostFormValue("ttl_choices"), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		choice, err := time.ParseDuration(part)
		if err != nil {
			return fieldInput("ttl_choices", validate.RuleDuration)
		}
		choices = append(choices, choice)
	}
	values.Rules.TTLChoices = choices
	var err error
	if values.Rules.DefaultTTL, err = formDuration(r, "default_ttl"); err != nil {
		return err
	}
	values.Rules.MaxCustomTTL, err = formDuration(r, "max_custom_ttl")
	return err
}

func parseRetention(r *http.Request, values *settings.Values) error {
	var err error
	if values.Retention.LogDays, err = FormInt(r, "log_days"); err != nil {
		return err
	}
	if values.Retention.StatsDays, err = FormInt(r, "stats_days"); err != nil {
		return err
	}
	values.Retention.AuditDays, err = FormInt(r, "audit_days")
	return err
}

// ReadCertificateUpload returns the uploaded file or the pasted text.
func ReadCertificateUpload(r *http.Request) ([]byte, error) {
	if file, _, err := r.FormFile("certificate"); err == nil {
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, 256<<10))
		if err != nil || len(data) == 0 {
			return nil, ErrInvalidInput
		}
		return data, nil
	}
	text := strings.TrimSpace(r.PostFormValue("certificate_text"))
	if text == "" {
		return nil, ErrInvalidInput
	}
	return []byte(text + "\n"), nil
}
