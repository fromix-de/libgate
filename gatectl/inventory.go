package gatectl

import (
	"time"

	"github.com/fromix-de/libgate/redact"
)

// Inventory describes the operating system for the system documentation. It
// is read only; secrets are hidden before it leaves gatectl.
type Inventory struct {
	Platform    string    `json:"platform,omitempty"` // version of gateOS
	Kernel      string    `json:"kernel"`             // kern.version
	Machine     string    `json:"machine"`
	Processor   string    `json:"processor"`
	Processors  string    `json:"processors"`
	Memory      string    `json:"memory"`
	Boot        time.Time `json:"boot"`
	SecureLevel string    `json:"secure_level"`
	Patches     []string  `json:"patches"`
	Packages    []string  `json:"packages"`
	Mounts      []Mount   `json:"mounts"`
	Listeners   []Socket  `json:"listeners"`
	// Users are the accounts that can log in; ServiceAccounts counts the
	// others.
	Users           []LocalUser `json:"users"`
	ServiceAccounts int         `json:"service_accounts"`
	// RuleUsers names the accounts the rules refer to by number.
	RuleUsers map[string]string `json:"rule_users,omitempty"`
	// RuleTables holds the addresses of the tables the rules use as
	// destinations.
	RuleTables   map[string][]string `json:"rule_tables,omitempty"`
	HostKeys     []Key               `json:"host_keys"`
	TrustAnchors []Key               `json:"trust_anchors"` // public keys of signify(1)
	Rules        string              `json:"rules"`         // loaded rules of pf(4)
	Files        []redact.File       `json:"files"`
	Errors       []Text              `json:"errors,omitempty"` // parts that could not be read
}

// Mount is a mounted file system.
type Mount struct {
	Device  string `json:"device"`
	Path    string `json:"path"`
	Type    string `json:"type"`
	Options string `json:"options"`
}

// Socket is an address a process listens on.
type Socket struct {
	Protocol string `json:"protocol"`
	Address  string `json:"address"`
	User     string `json:"user"`
	Program  string `json:"program"`
	Rdomain  int    `json:"rdomain,omitempty"`
}

// LocalUser is an account of the operating system with a login shell.
type LocalUser struct {
	Name     string   `json:"name"`
	ID       string   `json:"id"`
	Comment  string   `json:"comment"`
	Shell    string   `json:"shell"`
	Groups   []string `json:"groups"`
	Password bool     `json:"password"` // a password is set
	Keys     []Key    `json:"keys"`     // authorized SSH keys
}

// Key is a public key.
type Key struct {
	Name        string `json:"name"` // file or comment
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"` // SHA256:… as of ssh-keygen(1)
}
