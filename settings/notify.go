package settings

import (
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/fromix-de/libgate/validate"
)

// NotifyValues configure the daily notification e-mail.
type NotifyValues struct {
	Enabled    bool     `yaml:"enabled"`
	Recipients []string `yaml:"recipients"`
	// Sender is the From address; empty uses <service>@<host name>.
	Sender string `yaml:"sender"`
	// Immediate also sends the selected events that are alarms at once.
	Immediate bool `yaml:"immediate"`
	// Time is the time of day (HH:MM) in the time zone of the interface.
	Time   string   `yaml:"time"`
	Events []string `yaml:"events"`
	// Subject and Body are templates with placeholders; empty uses the
	// default text of the interface language.
	Subject string `yaml:"subject"`
	Body    string `yaml:"body"`
}

// EventNewHosts is the notification event of hosts seen for the first time.
// Further events are the product's anomaly indicators and system events.
const EventNewHosts = "new_hosts"

// eventSystem is store.EventSystem.
const eventSystem = "system"

// NotifyPlaceholders are the placeholders of subject and body.
var NotifyPlaceholders = []string{
	"hostname", "product", "date", "period",
	"count", "count_hosts", "count_anomalies", "count_system",
	"new_hosts", "anomalies", "system_events", "events",
}

// Limits of the notification values.
const (
	maxRecipients  = 20
	maxSubjectSize = 200
	maxBodySize    = 10_000
)

// placeholderPattern matches a placeholder such as {hostname}.
var placeholderPattern = regexp.MustCompile(`\{([a-z_]+)\}`)

// DefaultNotify are the notification settings of a new installation:
// switched off, all events selected.
func DefaultNotify(events []string) NotifyValues {
	return NotifyValues{Time: "07:00", Immediate: true, Events: slices.Clone(events)}
}

// Selected reports whether event is selected.
func (n NotifyValues) Selected(event string) bool {
	return slices.Contains(n.Events, event)
}

// Validate checks the notification settings; events are the known events.
func (n NotifyValues) Validate(events []string) error {
	if _, err := time.Parse(ClockLayout, n.Time); err != nil {
		return validate.Field("notifications.time", validate.RuleClock)
	}
	if n.Enabled && len(n.Recipients) == 0 {
		return validate.Field("notifications.recipients", validate.RuleMissing)
	}
	if len(n.Recipients) > maxRecipients {
		return validate.Field("notifications.recipients", validate.RuleTooMany, maxRecipients)
	}
	for _, recipient := range n.Recipients {
		if err := ValidateAddress(recipient); err != nil {
			return validate.Field("notifications.recipients", validate.RuleEmail, recipient)
		}
	}
	if n.Sender != "" {
		if err := ValidateAddress(n.Sender); err != nil {
			return validate.Field("notifications.sender", validate.RuleEmail, n.Sender)
		}
	}
	seen := map[string]bool{}
	for _, event := range n.Events {
		if !slices.Contains(events, event) || seen[event] {
			return fmt.Errorf("notifications.events: unknown or repeated event %q", event)
		}
		seen[event] = true
	}
	if strings.ContainsAny(n.Subject, "\r\n") || len(n.Subject) > maxSubjectSize {
		return validate.Field("notifications.subject", validate.RuleText, maxSubjectSize)
	}
	if len(n.Body) > maxBodySize {
		return validate.Field("notifications.body", validate.RuleText, maxBodySize)
	}
	if name := unknownPlaceholder(n.Subject); name != "" {
		return validate.Field("notifications.subject", validate.RulePlaceholder, name)
	}
	if name := unknownPlaceholder(n.Body); name != "" {
		return validate.Field("notifications.body", validate.RulePlaceholder, name)
	}
	return nil
}

// ValidateAddress accepts a bare e-mail address (name@domain) without a
// display name.
func ValidateAddress(address string) error {
	parsed, err := mail.ParseAddress(address)
	if err != nil || parsed.Name != "" || parsed.Address != address {
		return fmt.Errorf("invalid e-mail address %q", address)
	}
	return nil
}

// unknownPlaceholder returns the first unknown placeholder in text.
func unknownPlaceholder(text string) string {
	for _, match := range placeholderPattern.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(NotifyPlaceholders, match[1]) {
			return match[1]
		}
	}
	return ""
}

// FillPlaceholders replaces the placeholders in text with values. Unknown
// placeholders stay as they are.
func FillPlaceholders(text string, values map[string]string) string {
	return placeholderPattern.ReplaceAllStringFunc(text, func(match string) string {
		if value, ok := values[match[1:len(match)-1]]; ok {
			return value
		}
		return match
	})
}
