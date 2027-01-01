package webui

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fromix-de/libgate/backup"
	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/directory"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/redact"
	"github.com/fromix-de/libgate/sandbox"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/systemdoc"
)

// The system documentation is one PDF with the collected state of the
// system (see package systemdoc). It is created on request and not stored:
// the audit log keeps its identifier and checksum.

// actionDocumentation is the audit action of a created documentation.
const actionDocumentation = "documentation.create"

// documentationPath is a page of the settings. It creates the documentation
// and has the form for the details of the operator (TabDocumentation).
const documentationPath = "/documentation"

const (
	documentationShown = 50    // created documents on the page
	documentationAudit = 1_000 // entries of the audit log in a document
	documentationDays  = 90    // default period of the audit log

	documentationTimeout = 5 * time.Minute
)

var documentationPeriods = []int{30, 90, 180, 365}

type documentationPage struct {
	Periods []int
	Days    int
	Created []createdDocument
	// Values holds the details of the operator, Needs the categories of
	// the protection need, Error why details were not saved.
	Values settings.Values
	Needs  []string
	Error  string
}

type createdDocument struct {
	Time     time.Time
	Username string
	ID       string
	Gaps     int
	SHA256   string
}

func (s *Server) handleDocumentation(w http.ResponseWriter, r *http.Request) {
	s.showDocumentation(w, r, http.StatusOK, s.Settings.Common(), "")
}

func (s *Server) showDocumentation(w http.ResponseWriter, r *http.Request, status int, values settings.Values, problem string) {
	entries, err := s.Store.Q().ListAudit(r.Context(), store.AuditFilter{Action: actionDocumentation}, 0, documentationShown)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	data := documentationPage{Periods: documentationPeriods, Days: documentationDays, Values: values, Needs: settings.ProtectionNeeds, Error: problem}
	for _, entry := range entries {
		data.Created = append(data.Created, readCreated(entry))
	}
	s.Renderer.Render(w, r, status, "documentation", "nav.documentation", data)
}

// readCreated reads the details "id=… gaps=… sha256=…" of an audit entry.
func readCreated(entry store.AuditEntry) createdDocument {
	document := createdDocument{Time: entry.Time, Username: entry.Username}
	for field := range strings.FieldsSeq(entry.Details) {
		switch key, value, _ := strings.Cut(field, "="); key {
		case "id":
			document.ID = value
		case "gaps":
			document.Gaps, _ = strconv.Atoi(value)
		case "sha256":
			document.SHA256 = value
		}
	}
	return document
}

func (s *Server) handleCreateDocumentation(w http.ResponseWriter, r *http.Request) {
	days, err := FormInt(r, "days")
	if err != nil || !slices.Contains(documentationPeriods, days) {
		s.Fail(w, r, "/documentation", ErrInvalidInput)
		return
	}
	if !s.documenting.TryLock() {
		s.Fail(w, r, "/documentation", errDocumenting)
		return
	}
	defer s.documenting.Unlock()
	// Reading the operating system takes several seconds, on slow hardware
	// longer than the limit of an ordinary answer.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(documentationTimeout)); err != nil {
		s.Logger.Debug("extending the write deadline failed", "error", err)
	}
	now := s.Now()
	id, err := systemdoc.NewID(now)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	t := s.Renderer.Translator(r)
	document := systemdoc.Document{ID: id, Operator: operatorDetails(s.Settings.Common().Documentation, t)}
	core := s.documentCore(r, t, now, days)
	// The operating system comes first in every chapter, then the common
	// functions, then the product.
	document.Contributions = append(s.Modules.Documentation(r, t), core)
	if s.extension.Documentation != nil {
		product, err := s.extension.Documentation(r, t)
		if err != nil {
			product.Gaps = append(product.Gaps, s.conf().Product.Name+": "+err.Error())
		}
		document.Contributions = append(document.Contributions, product)
	}
	var buffer bytes.Buffer
	if err := systemdoc.Render(&buffer, document, s.ReportMeta(r, now), s.Product.ReportColors, t); err != nil {
		s.ServerError(w, r, err)
		return
	}
	s.sendPDF(w, r, "system-documentation", now, buffer.Bytes(), actionDocumentation, fmt.Sprintf("id=%s gaps=%d ", id, document.Gaps()))
}

func operatorDetails(v settings.DocumentationValues, t i18n.Translator) systemdoc.Operator {
	need := func(value string) string {
		if value == "" {
			return ""
		}
		return t.T("systemdoc.need." + value)
	}
	return systemdoc.Operator{Name: v.Operator, Responsible: v.Responsible, Location: v.Location, Classification: v.Classification,
		Confidentiality: need(v.Confidentiality), Integrity: need(v.Integrity), Availability: need(v.Availability)}
}

func parseDocumentation(r *http.Request, values *settings.Values) {
	field := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	values.Documentation = settings.DocumentationValues{
		Operator: field("operator"), Responsible: field("responsible"), Location: field("location"), Classification: field("classification"),
		Confidentiality: field("confidentiality"), Integrity: field("integrity"), Availability: field("availability"),
	}
}

// webAccount is a user of the web interface with the access to the
// operating system.
type webAccount struct {
	store.User
	system bool
	keys   int
}

// documentCore describes what all products share: the web interface, its
// users, the retention, the nightly backup and the audit log.
func (s *Server) documentCore(r *http.Request, t i18n.Translator, now time.Time, days int) systemdoc.Contribution {
	ctx, q := r.Context(), s.Store.Q()
	base, values := s.Settings.CommonConfig(), s.Settings.Common()
	var c systemdoc.Contribution
	gap := func(what string, err error) {
		c.Gaps = append(c.Gaps, t.T(what)+": "+err.Error())
	}
	add := func(chapter string, write func(w *systemdoc.Writer)) {
		c.Parts = append(c.Parts, systemdoc.Part{Chapter: chapter, Write: write})
	}

	var accounts []webAccount
	users, err := q.ListUsers(ctx)
	if err != nil {
		gap("nav.users", err)
	}
	for _, user := range users {
		account := webAccount{User: user}
		if account.system, err = q.SystemAccess(ctx, user.ID); err != nil {
			gap("nav.users", err)
		}
		keys, err := q.SSHKeys(ctx, user.ID)
		if err != nil {
			gap("nav.users", err)
		}
		account.keys = len(keys)
		accounts = append(accounts, account)
	}

	add(systemdoc.Overview, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.core.software"), "")
		w.Details([][2]string{
			{t.T("report.software"), base.Product.Name + " " + s.Version},
			{t.T("systemdoc.core.modules"), orNone(t, s.Modules.Names())},
			{t.T("systemdoc.core.config"), base.Path},
			{t.T("systemdoc.core.settings"), s.Settings.Path()},
			{t.T("systemdoc.core.database"), base.Database.Path},
		})
	})

	listen := strings.Join(config.ListenAddresses(values.Web.Listen), "\n")
	add(systemdoc.Access, func(w *systemdoc.Writer) {
		protocol := t.T("systemdoc.core.https")
		if !base.HTTP.TLS {
			protocol = t.T("systemdoc.core.http")
		}
		w.Topic(t.T("settings.tab.web"), "")
		w.Details([][2]string{
			{t.T("systemdoc.core.listen"), listen},
			{t.T("settings.web_protocol"), protocol},
			{t.T("systemdoc.core.login"), t.T("systemdoc.core.login_text", base.Auth.BcryptCost)},
			{t.T("systemdoc.core.session"), t.T("systemdoc.core.session_text", settings.FormatDuration(base.Auth.SessionIdle), settings.FormatDuration(base.Auth.SessionMax))},
			{t.T("systemdoc.core.throttle"), t.T("systemdoc.core.throttle_text", base.Auth.FailureDelay.String(), base.Auth.MaxConcurrentChecks)},
			{t.T("systemdoc.core.proxies"), orNone(t, base.HTTP.TrustedProxies)},
		})
		documentDirectory(w, t, values.Directory)
	})

	add(systemdoc.Users, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.core.accounts"), t.T("systemdoc.core.accounts_intro"))
		var rows [][]string
		for _, a := range accounts {
			rows = append(rows, []string{a.Username, RoleNames(t, a.Roles), w.YesNo(a.Directory), w.YesNo(a.SecondFactor()), w.DateTime(a.CreatedAt), w.YesNo(a.system), strconv.Itoa(a.keys)})
		}
		w.Grid([]systemdoc.Column{{Title: t.T("user.username"), Width: 0.19}, {Title: t.T("user.role"), Width: 0.15},
			{Title: "LDAP", Width: 0.09}, {Title: t.T("systemdoc.core.factor"), Width: 0.12}, {Title: t.T("systemdoc.core.created"), Width: 0.17},
			{Title: t.T("systemdoc.core.system_access"), Width: 0.13}, {Title: t.T("systemdoc.core.keys"), Width: 0.15}}, rows)
		w.Details([][2]string{
			{t.T("settings.min_password_length"), strconv.Itoa(values.Auth.MinPasswordLength)},
			{t.T("systemdoc.core.second_factor"), t.T("systemdoc.core.second_factor_text")},
		})
	})

	if s.WebCertificates != nil {
		status, err := s.WebCertificates.Status()
		if err != nil {
			gap("systemdoc.core.certificate", err)
		}
		add(systemdoc.Services, func(w *systemdoc.Writer) {
			w.Topic(t.T("systemdoc.core.certificate"), "")
			if status.Cert == nil {
				w.Text(t.T("systemdoc.none"))
				return
			}
			w.Details([][2]string{
				{t.T("systemdoc.core.cert_subject"), status.Cert.Subject},
				{t.T("systemdoc.core.cert_issuer"), status.Cert.Issuer},
				{t.T("systemdoc.core.cert_names"), orNone(t, status.Names)},
				{t.T("systemdoc.core.cert_valid"), w.DateTime(status.Cert.NotBefore) + " – " + w.DateTime(status.Cert.NotAfter)},
				{t.T("systemdoc.core.cert_key"), status.Cert.KeyType},
				{t.T("systemdoc.core.cert_self_signed"), w.YesNo(status.SelfSigned)},
				{t.T("systemdoc.core.cert_fingerprint"), status.Cert.Fingerprint},
				{t.T("systemdoc.core.cert_file"), status.CertFile},
			})
		})
	}

	add(systemdoc.Logging, func(w *systemdoc.Writer) {
		audit := t.T("systemdoc.core.unlimited")
		if values.Retention.AuditDays > 0 {
			audit = t.T("systemdoc.period_days", values.Retention.AuditDays)
		}
		w.Topic(t.T("systemdoc.core.retention"), t.T("systemdoc.core.retention_intro"))
		w.Details([][2]string{
			{t.T("settings.log_days"), t.T("systemdoc.period_days", values.Retention.LogDays)},
			{t.T("settings.stats_days"), t.T("systemdoc.period_days", values.Retention.StatsDays)},
			{t.T("settings.audit_days"), audit},
		})
		w.Topic(t.T("settings.group.notifications"), "")
		mail := t.T("systemdoc.no")
		if values.Notify.Enabled {
			mail = t.T("systemdoc.core.notify_text", values.Notify.Time, strings.Join(values.Notify.Recipients, ", "))
		}
		w.Details([][2]string{{t.T("systemdoc.core.notify"), mail}})
	})

	if s.Backups != nil {
		files, err := s.Backups.List()
		if err != nil {
			gap("settings.tab.backup", err)
		}
		lastError, err := s.Backups.LastError(ctx)
		if err != nil {
			gap("settings.tab.backup", err)
		}
		slices.SortFunc(files, func(a, b backup.File) int { return b.Created.Compare(a.Created) })
		add(systemdoc.Backup, func(w *systemdoc.Writer) {
			w.Topic(t.T("systemdoc.core.backup"), t.T("systemdoc.core.backup_intro"))
			state := t.T("systemdoc.no")
			if values.Backup.Enabled {
				state = t.T("systemdoc.core.backup_text", values.Backup.Time, values.Backup.Keep)
			}
			if lastError == "" {
				lastError = t.T("systemdoc.none")
			}
			w.Details([][2]string{
				{t.T("systemdoc.core.backup_schedule"), state},
				{t.T("systemdoc.core.backup_dir"), base.Database.BackupDir},
				{t.T("systemdoc.core.backup_error"), lastError},
			})
			var rows [][]string
			for _, f := range files {
				rows = append(rows, []string{f.Name, w.DateTime(f.Created), fmt.Sprintf("%d KiB", (f.Size+1023)/1024)})
			}
			w.Grid([]systemdoc.Column{{Title: t.T("systemdoc.core.file"), Width: 0.6, Mono: true}, {Title: t.T("log.time"), Width: 0.22}, {Title: t.T("systemdoc.core.size"), Width: 0.18}}, rows)
		})
	}

	filter := store.AuditFilter{From: now.AddDate(0, 0, -days)}
	summary, err := q.SummarizeAudit(ctx, filter)
	if err != nil {
		gap("nav.audit", err)
	}
	entries, err := q.ListAudit(ctx, filter, 0, documentationAudit)
	if err != nil {
		gap("nav.audit", err)
	}
	add(systemdoc.Changes, func(w *systemdoc.Writer) {
		w.Topic(t.T("nav.audit"), t.T("systemdoc.core.audit_intro", days))
		if summary.Count > len(entries) {
			w.Text(t.T("systemdoc.core.audit_limit", len(entries), summary.Count))
		}
		var rows [][]string
		for _, e := range entries {
			rows = append(rows, []string{w.DateTime(e.Time), e.Username, e.RemoteAddr, e.Action, e.Details})
		}
		w.Grid([]systemdoc.Column{{Title: t.T("log.time"), Width: 0.17}, {Title: t.T("user.username"), Width: 0.13}, {Title: t.T("audit.remote"), Width: 0.15},
			{Title: t.T("audit.action"), Width: 0.18}, {Title: t.T("audit.details"), Width: 0.37, Mono: true}}, rows)
	})

	add(systemdoc.Hardening, func(w *systemdoc.Writer) {
		w.Topic(t.T("systemdoc.core.process"), "")
		restricted := t.T("systemdoc.core.sandbox_on")
		switch {
		case !sandbox.Supported():
			restricted = t.T("systemdoc.core.sandbox_unsupported")
		case !base.Sandbox.Enabled:
			restricted = t.T("systemdoc.core.sandbox_off")
		}
		w.Details([][2]string{
			{t.T("systemdoc.core.sandbox"), restricted},
			{t.T("systemdoc.core.privileges"), t.T("systemdoc.core.privileges_text")},
			{t.T("systemdoc.core.requests"), t.T("systemdoc.core.requests_text")},
		})
	})

	for _, path := range []string{base.Path, s.Settings.Path()} {
		content, err := os.ReadFile(path)
		if err != nil {
			c.Files = append(c.Files, redact.File{Path: path, Error: err.Error()})
			c.Gaps = append(c.Gaps, err.Error())
			continue
		}
		mode := ""
		if info, err := os.Stat(path); err == nil {
			mode = fmt.Sprintf("%04o", info.Mode().Perm())
		}
		c.Files = append(c.Files, redact.NewFile(path, "", mode, content))
	}
	return c
}

func orNone(t i18n.Translator, values []string) string {
	if len(values) == 0 {
		return t.T("systemdoc.none")
	}
	return strings.Join(values, ", ")
}

var errDocumenting = errors.New("system documentation is being created")

// documentDirectory describes the login with a directory service.
func documentDirectory(w *systemdoc.Writer, t i18n.Translator, c directory.Config) {
	w.Topic(t.T("settings.tab.directory"), "")
	if !c.Enabled {
		w.Text(t.T("systemdoc.core.directory_off"))
		return
	}
	none := t.T("systemdoc.none")
	place := [2]string{t.T("directory.domain"), c.Domain}
	if c.Kind == directory.KindLDAP {
		place = [2]string{t.T("directory.user_dn"), c.UserDN}
	}
	rows := [][2]string{{t.T("directory.kind"), t.T("directory.kind." + c.Kind)}, {t.T("directory.servers"), strings.Join(c.Servers, ", ")}, place}
	for _, g := range c.Groups() {
		rows = append(rows, [2]string{t.T("directory." + g.Field()), cmp.Or(g.DN, none)})
	}
	for _, a := range c.Authorities() {
		rows = append(rows, [2]string{t.T("directory.ca"), t.T("directory.ca_until", a.Subject, a.NotAfter.Format("2006-01-02")) + ", SHA-256 " + a.Fingerprint})
	}
	w.Details(rows)
}
