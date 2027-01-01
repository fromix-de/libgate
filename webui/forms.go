package webui

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fromix-de/libgate/cert"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/validate"
)

var (
	// ErrInvalidTTL: the lifetime is not one of the offered ones.
	ErrInvalidTTL = errors.New("invalid ttl")
	// ErrNoSelection: a bulk action without a selected entry.
	ErrNoSelection = errors.New("nothing selected")
	// ErrInvalidInput: a form field is missing or malformed.
	ErrInvalidInput = errors.New("invalid input")
	errLastAdmin    = errors.New("last administrator")
	errNoRole       = errors.New("no role selected")
	errRoleBeyond   = errors.New("roles beyond the own rights")
	errWeakPassword = errors.New("password too short")
	errBadPassword  = errors.New("current password wrong")
)

// PathID parses a positive integer path parameter.
func PathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

// FormID parses a positive integer form value.
func FormID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PostFormValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, ErrInvalidInput
	}
	return id, nil
}

// FormIDs parses all values of a multi-value form field.
func FormIDs(r *http.Request, name string) ([]int64, error) {
	if err := r.ParseForm(); err != nil {
		return nil, ErrInvalidInput
	}
	values := r.PostForm[name]
	ids := make([]int64, 0, len(values))
	for _, value := range values {
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil || id <= 0 {
			return nil, ErrInvalidInput
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// QueryID parses an optional positive integer query parameter.
func QueryID(r *http.Request, name string) int64 {
	id, err := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	if err != nil || id < 0 {
		return 0
	}
	return id
}

// Redirect sends the browser to a local target, optionally with a
// success message key.
func Redirect(w http.ResponseWriter, r *http.Request, target, okKey string) {
	http.Redirect(w, r, WithParam(target, "ok", okKey), http.StatusSeeOther)
}

// Fail redirects back with an error message key, or answers with a plain
// error for unexpected failures.
func (s *Server) Fail(w http.ResponseWriter, r *http.Request, target string, err error) {
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	key := s.errorKey(err)
	if key == "internal" {
		s.Logger.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	}
	http.Redirect(w, r, WithParam(target, "err", key), http.StatusSeeOther)
}

// ServerError answers a failed read-only request.
func (s *Server) ServerError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	s.Logger.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}

// WithParam appends a query parameter to a local target.
func WithParam(target, name, value string) string {
	if value == "" {
		return target
	}
	separator := "?"
	if strings.Contains(target, "?") {
		separator = "&"
	}
	return target + separator + name + "=" + url.QueryEscape(value)
}

// WithQuery appends the parameters to a local path, if there are any.
func WithQuery(path string, parameters url.Values) string {
	if len(parameters) == 0 {
		return path
	}
	return path + "?" + parameters.Encode()
}

// errorKey maps errors to message keys of the "flash" namespace.
func (s *Server) errorKey(err error) string {
	mapping := []ErrorKey{
		{validate.ErrInvalidHostname, "invalid_hostname"},
		{validate.ErrInvalidWildcard, "invalid_wildcard"},
		{validate.ErrInvalidURL, "invalid_url"},
		{validate.ErrInvalidIP, "invalid_ip"},
		{validate.ErrInvalidHostAddress, "invalid_host_address"},
		{validate.ErrInvalidNetwork, "invalid_network"},
		{validate.ErrInvalidHostAddress6, "invalid_host_address6"},
		{validate.ErrInvalidGateway, "invalid_gateway"},
		{validate.ErrInvalidHostNetwork, "invalid_host_network"},
		{errExcluded, "invalid_excluded"},
		{errNoGroup, "no_group"},
		{validate.ErrInvalidName, "invalid_name"},
		{validate.ErrInvalidUsername, "invalid_username"},
		{validate.ErrInvalidText, "invalid_text"},
		{store.ErrConflict, "exists"},
		{ErrInvalidTTL, "invalid_ttl"},
		{ErrNoSelection, "no_selection"},
		{validate.ErrNoServer, "no_server"},
		{validate.ErrInvalidPorts, "invalid_ports"},
		{validate.ErrInvalidVLAN, "invalid_vlan"},
		{ErrInvalidInput, "invalid_input"},
		{errDocumenting, "documenting"},
		{errLastAdmin, "last_admin"},
		{errNoRole, "no_role"},
		{errRoleBeyond, "role_beyond"},
		{errWeakPassword, "weak_password"},
		{cert.ErrNoCertificate, "certificate_content"},
		{cert.ErrOtherKey, "certificate_other_key"},
		{cert.ErrIsCA, "certificate_is_ca"},
		{cert.ErrNotCA, "certificate_not_ca"},
		{cert.ErrTooLarge, "certificate_too_large"},
		{cert.ErrNoPendingKey, "certificate_no_key"},
		{cert.ErrWrongPurpose, "certificate_purpose"},
		{cert.ErrNotValidNow, "certificate_not_valid"},
		{errPTRLookup, "ptr_failed"},
		{settings.ErrChangedOnDisk, "settings_changed"},
		{settings.ErrChangedMeanwhile, "settings_outdated"},
	}
	for _, entry := range slices.Concat(mapping, signInErrors, s.Product.ErrorKeys) {
		if errors.Is(err, entry.Err) {
			return entry.Key
		}
	}
	return "internal"
}

// BackTo returns the form's return_to if it is a local path, otherwise
// fallback. Detail pages send it so that a save returns to the open tab.
func BackTo(r *http.Request, fallback string) string {
	return SafeReturn(r.PostFormValue("return_to"), fallback)
}

// SafeReturn accepts only local absolute paths as redirect targets.
func SafeReturn(value, fallback string) string {
	if value == "" || !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") || strings.ContainsAny(value, "\\\r\n") {
		return fallback
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" {
		return fallback
	}
	return value
}

// ParseExpiry reads the TTL fields of a form and returns the expiry time;
// the zero time means permanent. Only configured choices or a custom value
// up to the configured maximum are accepted.
func (s *Server) ParseExpiry(r *http.Request, now time.Time) (time.Time, error) {
	return s.ParseExpiryFields(r, now, "")
}

// ParseExpiryFields reads the fields ttl, custom_amount and custom_unit,
// each with suffix appended to its name.
func (s *Server) ParseExpiryFields(r *http.Request, now time.Time, suffix string) (time.Time, error) {
	choice := r.PostFormValue("ttl" + suffix)
	if choice == "0" {
		return time.Time{}, nil
	}
	if choice == "custom" {
		return s.parseCustomExpiry(r, now, suffix)
	}
	seconds, err := strconv.ParseInt(choice, 10, 64)
	if err != nil {
		return time.Time{}, ErrInvalidTTL
	}
	ttl := time.Duration(seconds) * time.Second
	if slices.Contains(s.conf().Rules.TTLChoices, ttl) {
		return now.Add(ttl), nil
	}
	return time.Time{}, ErrInvalidTTL
}

func (s *Server) parseCustomExpiry(r *http.Request, now time.Time, suffix string) (time.Time, error) {
	amount, err := strconv.ParseInt(r.PostFormValue("custom_amount"+suffix), 10, 64)
	if err != nil || amount <= 0 {
		return time.Time{}, ErrInvalidTTL
	}
	units := map[string]time.Duration{"m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}
	unit, ok := units[r.PostFormValue("custom_unit"+suffix)]
	if !ok || amount > int64(s.conf().Rules.MaxCustomTTL/unit) {
		return time.Time{}, ErrInvalidTTL
	}
	return now.Add(time.Duration(amount) * unit), nil
}

// AuditWriter stores audit entries: the queries of the core or a product.
type AuditWriter interface {
	AddAudit(ctx context.Context, entry store.AuditEntry) error
}

// Audit records a change in the same transaction as the change itself.
func (s *Server) Audit(ctx context.Context, q AuditWriter, r *http.Request, action, details string) error {
	return q.AddAudit(ctx, store.AuditEntry{
		Time:       s.Now(),
		Username:   CurrentUser(r).Username,
		RemoteAddr: s.remoteAddr(r),
		Action:     action,
		Details:    details,
	})
}

// TTLChoice is a selectable lifetime in forms.
type TTLChoice struct {
	Value    string
	Duration time.Duration
	Selected bool
}

// TTLChoices returns the configured lifetimes with the default selected.
func (s *Server) TTLChoices() []TTLChoice {
	choices := []TTLChoice{{Value: "0", Selected: s.conf().Rules.DefaultTTL == 0}}
	for _, choice := range s.conf().Rules.TTLChoices {
		choices = append(choices, TTLChoice{
			Value:    strconv.FormatInt(int64(choice/time.Second), 10),
			Duration: choice,
			Selected: choice == s.conf().Rules.DefaultTTL,
		})
	}
	return choices
}

// DefaultTTLValue is the form value of the default lifetime.
func (s *Server) DefaultTTLValue() string {
	if s.conf().Rules.DefaultTTL == 0 {
		return "0"
	}
	for _, choice := range s.TTLChoices() {
		if choice.Selected {
			return choice.Value
		}
	}
	return "0"
}
