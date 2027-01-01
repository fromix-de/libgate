package validate

import "fmt"

// MaxPasswordBytes is the longest password bcrypt accepts.
const MaxPasswordBytes = 72

// Rules of FieldError. The web interface has a text "value.<rule>" for each.
const (
	RuleNumber      = "number"       // a whole number
	RuleDecimal     = "decimal"      // a number
	RuleDuration    = "duration"     // a duration such as 24h
	RulePositive    = "positive"     // greater than zero
	RuleRange       = "range"        // from, to
	RuleZeroOrRange = "zero_range"   // 0 (unlimited), or from, to
	RuleTTLChoices  = "ttl_choices"  // the offered lifetimes
	RuleTTLDefault  = "ttl_default"  // the default lifetime
	RuleOneOf       = "one_of"       // an offered value
	RuleZone        = "zone"         // a time zone
	RuleAddressPort = "address_port" // ip:port
	RuleListen      = "listen"       // a port or ip:port
	RuleLoopback    = "loopback"     // without TLS only a loopback address
	RuleClock       = "clock"        // HH:MM
	RuleMissing     = "missing"      // must not be empty
	RuleTooMany     = "too_many"     // at most n entries
	RuleEmail       = "email"        // the refused address
	RulePlaceholder = "placeholder"  // the unknown placeholder
	RuleText        = "text"         // at most n characters, no control characters
	RuleServer      = "server"       // name or IP address, optional port; the refused server
	RuleDomain      = "domain"       // the refused DNS domain
	RuleDN          = "dn"           // the refused distinguished name
	RuleUserDN      = "user_dn"      // a distinguished name with {user}
	RuleCA          = "ca"           // CA certificates in PEM
)

// ruleTexts are the English texts for the console and the log.
var ruleTexts = map[string]string{
	RuleNumber:      "must be a whole number",
	RuleDecimal:     "must be a number",
	RuleDuration:    "must be a duration, for example 24h",
	RulePositive:    "must be positive",
	RuleRange:       "must be between %d and %d",
	RuleZeroOrRange: "must be 0 (unlimited) or between %d and %d",
	RuleTTLChoices:  "must be whole seconds, positive and not exceed rules.max_custom_ttl",
	RuleTTLDefault:  "must be 0 (permanent) or one of rules.ttl_choices",
	RuleOneOf:       "%q is not available",
	RuleZone:        "unknown time zone %q",
	RuleAddressPort: "must be ip:port",
	RuleListen:      "must be a port or ip:port, one for each protocol with the same port",
	RuleLoopback:    "without TLS only a loopback address (127.0.0.1:port) is allowed",
	RuleClock:       "must be HH:MM",
	RuleMissing:     "must not be empty",
	RuleTooMany:     "at most %d entries",
	RuleEmail:       "invalid e-mail address %q",
	RulePlaceholder: "unknown placeholder {%s}",
	RuleText:        "at most %d characters without control characters",
	RuleServer:      "%q must be a host name or IP address (IPv6 in brackets) with an optional port",
	RuleDomain:      "%q is not a DNS domain",
	RuleDN:          "%q is not a distinguished name (DN)",
	RuleUserDN:      "must be a distinguished name (DN) with {user} once",
	RuleCA:          "must be CA certificates in PEM format and nothing else",
}

// FieldError reports a value that breaks a rule. Field is the key in the
// configuration file, or the name of the form field when the value could not
// even be read. Error is English; the web interface translates the rule and
// names the field as on the page.
type FieldError struct {
	Field string
	Rule  string
	Args  []any
	Cause error
}

// Field returns a FieldError.
func Field(field, rule string, args ...any) *FieldError {
	return &FieldError{Field: field, Rule: rule, Args: args}
}

func (e *FieldError) Error() string {
	return e.Field + ": " + fmt.Sprintf(ruleTexts[e.Rule], e.Args...)
}

func (e *FieldError) Unwrap() error { return e.Cause }

// Rules returns the names of all rules, for the test of the texts.
func Rules() []string {
	var names []string
	for name := range ruleTexts {
		names = append(names, name)
	}
	return names
}
