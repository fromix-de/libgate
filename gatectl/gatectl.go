// Package gatectl is the protocol between a product web interface and the
// gateOS system command gatectl. The product service runs exactly one fixed
// command through doas(1), "gatectl web", and exchanges one JSON message on
// standard input and output. gatectl validates every request itself; the
// product only authenticates the administrator beforehand.
package gatectl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fromix-de/libgate/alarm"
	"github.com/fromix-de/libgate/doas"
)

// Path is where gateOS installs gatectl.
const Path = "/usr/local/sbin/gatectl"

// ConfirmWindow is the time to confirm a change of the management network
// from a new connection before gateOS takes it back.
const ConfirmWindow = 120 * time.Second

// MaxMessage limits a request and a response.
const MaxMessage = 64 << 10

// MaxUpdate limits the response to an operation of the updates, which holds
// the descriptions of patches and packages.
const MaxUpdate = 512 << 10

// MaxInventory limits the response to OpInventory, which holds the
// configuration files of the system, and to OpBill.
const MaxInventory = 4 << 20

// Operations of a request.
const (
	OpState         = "state"          // read interfaces, gateways, routes and DNS
	OpNet           = "net"            // change the network: all changes of Net together
	OpConfirm       = "confirm"        // confirm a pending change of the management network
	OpRollback      = "rollback"       // restore the state before the last network change
	OpAccount       = "account"        // create, update or remove a personal system account
	OpSystem        = "system"         // read the system state
	OpSetting       = "setting"        // change host name, time or remote log target
	OpCheck         = "check"          // only validate Setting, Source or Clients, before they are saved in the draft
	OpService       = "service"        // restart one service
	OpPower         = "power"          // reboot or power off
	OpDiagnose      = "diagnose"       // ping, traceroute or name lookup
	OpBackup        = "backup"         // create the encrypted full backup for download
	OpOffsiteTest   = "offsite-test"   // log in to the server of the nightly backup and write a file
	OpOffsiteSend   = "offsite-send"   // make and transfer the nightly backup now
	OpBackupDelete  = "backup-delete"  // delete the backup file for download
	OpSource        = "source"         // replace the allowed sources of the management access
	OpSourceConfirm = "source-confirm" // keep the new source
	OpClients       = "clients"        // replace the client sources of the product (Clients: Old and New list)
	OpOutbound      = "outbound"       // set the outgoing destinations of the product (Outbound), sent by the product itself
	OpUpdateCheck   = "update-check"   // examine the uploaded files
	OpUpdateSearch  = "update-search"  // start the search for updates (Update.Product, Update.URL)
	OpUpdateFetch   = "update-fetch"   // start the download and check of updates of one kind (Update)
	OpUpdateTest    = "update-test"    // test the way to the mirror and the releases (Update.URL)
	OpUpdateStart   = "update-start"   // install what the last check found
	OpUpdateState   = "update-state"   // checked update, progress and result
	OpUpdateRestore = "update-restore" // restore the product as it was before its last update
	OpUpdateDiscard = "update-discard" // remove uploaded and checked files
	OpInventory     = "inventory"      // read the state for the system documentation, changes nothing
	OpBill          = "bill"           // bill of materials of the installed software (CycloneDX) in Output
	OpAlarms        = "alarms"         // states of the system that need attention
	OpUpdateLatest  = "update-latest"  // search and wait for the result, for the regular search (Update)
)

// ExportDir holds the backup file for download, readable by the group of the
// product service.
const ExportDir = "/var/db/gatectl-export"

// ImportDir takes the files of an update uploaded through the web
// interface: written by the product service, moved away by gatectl before
// it examines them.
const ImportDir = "/var/db/gatectl-import"

// MaxImport limits all files of one upload together.
const MaxImport = 2 << 30

// Kinds of an update.
const (
	UpdateProduct  = "product"  // signed release archive of a FROMIX product
	UpdatePackages = "packages" // OpenBSD packages (pkg_add)
	UpdateSystem   = "system"   // OpenBSD binary patches (syspatch)
)

// Sources of an update.
const (
	SourceUpload = "upload" // files in ImportDir
	SourceOnline = "online" // product: release directory at URL; OpenBSD: /etc/installurl
)

// UpdateRequest selects what an operation searches, downloads or tests.
type UpdateRequest struct {
	Kind    string `json:"kind,omitempty"`    // OpUpdateFetch
	Product string `json:"product,omitempty"` // product of an online release
	URL     string `json:"url,omitempty"`     // release directory of the product
}

// UpdatePlan is the result of a check: what an installation would change.
// Everything shown here has been verified with signify, release notes
// included; nothing comes from an unverified source.
type UpdatePlan struct {
	Source   string       `json:"source"`
	Kind     string       `json:"kind"`
	Product  string       `json:"product,omitempty"`
	From     string       `json:"from,omitempty"` // installed product version
	To       string       `json:"to,omitempty"`   // product version of the release
	Notes    string       `json:"notes,omitempty"`
	Items    []UpdateItem `json:"items,omitempty"` // patches or packages
	Key      string       `json:"key,omitempty"`   // signify key of the check
	Reboot   bool         `json:"reboot,omitempty"`
	Warnings []Text       `json:"warnings,omitempty"`
	Checked  time.Time    `json:"checked"`
}

// Classes of a patch, as named on the errata page of OpenBSD.
const (
	ClassSecurity    = "security"
	ClassReliability = "reliability"
)

// UpdateItem is one patch or package.
type UpdateItem struct {
	Kind     string `json:"kind,omitempty"` // UpdateSystem or UpdatePackages
	Name     string `json:"name"`
	Summary  string `json:"summary,omitempty"` // patch: what it replaces; package: its comment
	Date     string `json:"date,omitempty"`    // patch: date of the errata; package: date of the signature (YYYY-MM-DD)
	Class    string `json:"class,omitempty"`   // patch: class on the errata page, which is not signed
	Kernel   bool   `json:"kernel,omitempty"`  // patch: new kernel, needs a reboot
	Service  string `json:"service,omitempty"` // package: service restarted after the update
	Homepage string `json:"homepage,omitempty"`
	Size     int64  `json:"size,omitempty"` // bytes of the checked file
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Notes    string `json:"notes,omitempty"`     // verified errata text, description of the package
	NotesURL string `json:"notes_url,omitempty"` // public description without verified text
}

// DefaultMirror is the OpenBSD mirror of a new installation.
const DefaultMirror = "https://cdn.openbsd.org/pub/OpenBSD"

// UpdateState is the state of updates: the checked plan, the running or
// failed search or download, the running or last installation and the
// product version that can be restored.
type UpdateState struct {
	Plan     *UpdatePlan    `json:"plan,omitempty"`
	Job      *UpdateRun     `json:"job,omitempty"` // Kind JobSearch or the kind of the download
	Run      *UpdateRun     `json:"run,omitempty"`
	Restore  *UpdateRestore `json:"restore,omitempty"`
	Mirror   string         `json:"mirror,omitempty"` // OpenBSD mirror of /etc/installurl
	Proxy    *UpdateProxy   `json:"proxy,omitempty"`  // HTTP proxy on the way to the updates, without the password
	Uploaded []string       `json:"uploaded,omitempty"`
	Latest   *UpdateLatest  `json:"latest,omitempty"`
}

// JobSearch is the kind of a search for updates; a download has the kind of
// the update.
const JobSearch = "search"

// UpdateRun is an installation, a restore, a search or a download.
type UpdateRun struct {
	State    string    `json:"state"` // running, done or failed
	Kind     string    `json:"kind"`  // an update kind or "restore"
	Summary  Text      `json:"summary"`
	Step     Text      `json:"step,omitzero"`
	Log      string    `json:"log,omitempty"` // last lines of the output
	Error    Text      `json:"error,omitzero"`
	Reboot   bool      `json:"reboot,omitempty"`   // a new kernel needs a reboot
	Rebooted bool      `json:"rebooted,omitempty"` // the system was started again since; Reboot is false then
	Restored bool      `json:"restored,omitempty"` // failed product update restored
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
}

// UpdateRestore is the product installation saved before the last update.
type UpdateRestore struct {
	Product string    `json:"product"`
	Version string    `json:"version"`
	Backup  string    `json:"backup"`
	Saved   time.Time `json:"saved"`
	Updated string    `json:"updated,omitempty"` // version installed by that update; offered only while it is installed
}

// UpdateLatest is the result of a search for updates.
type UpdateLatest struct {
	Product   string       `json:"product,omitempty"`
	Version   string       `json:"version,omitempty"` // verified version of the release
	Installed string       `json:"installed,omitempty"`
	Newer     bool         `json:"newer,omitempty"` // Version may replace Installed
	Patches   int          `json:"patches"`
	Packages  int          `json:"packages"`
	Release   string       `json:"release,omitempty"` // OpenBSD release of the patches in Items
	Items     []UpdateItem `json:"items,omitempty"`
	Areas     []UpdateArea `json:"areas,omitempty"` // one for each kind the search covered
	Checked   time.Time    `json:"checked"`
}

// UpdateArea is the result of a search for one kind of updates.
type UpdateArea struct {
	Kind      string `json:"kind"`
	Installed Text   `json:"installed,omitzero"`
	Note      Text   `json:"note,omitzero"`  // no failure, such as no published release
	Error     Text   `json:"error,omitzero"` // the search failed
}

// Area returns the result for one kind, nil if the search did not cover it.
func (l *UpdateLatest) Area(kind string) *UpdateArea {
	for i := range l.Areas {
		if l.Areas[i].Kind == kind {
			return &l.Areas[i]
		}
	}
	return nil
}

// Failed reports whether the search failed for one kind at least.
func (l *UpdateLatest) Failed() bool {
	for _, a := range l.Areas {
		if !a.Error.IsZero() {
			return true
		}
	}
	return false
}

// Kinds of a setting.
const (
	SettingHostname = "hostname" // Hostname, Domain
	SettingTime     = "time"     // Zone, Servers
	SettingSyslog   = "syslog"   // LogHost ("" removes), LogPort, LogProto (udp|tcp|tls), LogCA
	SettingSNMP     = "snmp"     // SNMP
	SettingSSH      = "ssh"      // SSH
	SettingOffsite  = "offsite"  // Offsite
	SettingSource   = "source"   // Mirror: OpenBSD mirror of /etc/installurl, Proxy: HTTP proxy for updates; nil or "" keeps
)

// Kinds of a network change.
const (
	KindAddress     = "address"      // Interface, Mode (static|dhcp), Address (a.b.c.d/p)
	KindAddress6    = "address6"     // Interface, Address (IPv6 address/prefix, "" removes it): beside the IPv4 address
	KindGateway     = "gateway"      // Rdomain, Gateway ("" removes it; that of IPv6 with Destination DefaultRoute6)
	KindRouteAdd    = "route-add"    // Rdomain, Destination (DefaultRoute for the default gateway), Gateway
	KindRouteSet    = "route-set"    // Rdomain, Destination, Gateway: another gateway for a route
	KindRouteDelete = "route-delete" // Rdomain, Destination
	KindAdd         = "add"          // Interface, Rdomain, Mode (static|dhcp), Address: sets up an unused network card
	KindRoles       = "roles"        // Interface, Roles, Gateway, Servers: moves INT and EXT to a card that is set up
	KindRemove      = "remove"       // Interface: takes a network card without a role out of use, deletes a link aggregation or VLAN
	KindBundle      = "aggr"         // Interface (aggr0 to aggr9), Ports: creates a link aggregation or changes its network cards
	KindVLAN        = "vlan"         // Interface (vlan and its ID), Parent: creates a VLAN on a network card or link aggregation
	KindDomain      = "domain"       // Interface, Rdomain: moves a card without a role to another routing domain
	KindDNS         = "dns"          // Rdomain (0 system, 1 services), Servers: replaces the DNS servers
)

// DefaultRoute and DefaultRoute6 are the destinations of the default gateways
// in the changes of the routes.
const (
	DefaultRoute  = "0.0.0.0/0"
	DefaultRoute6 = "::/0"
)

// Request is one call of gatectl web.
type Request struct {
	Op         string         `json:"op"`
	Actor      string         `json:"actor"`  // signed-in administrator, for the system log
	Remote     string         `json:"remote"` // client address of the web request
	Revision   string         `json:"revision,omitempty"`
	Net        []NetChange    `json:"net,omitempty"`      // activated, confirmed and taken back together
	Source     *Replacement   `json:"source,omitempty"`   // replaced management source
	Outbound   *Outbound      `json:"outbound,omitempty"` // destinations the product needs
	Clients    *Replacement   `json:"clients,omitempty"`  // current and new client sources of the product, "a, b"
	Token      string         `json:"token,omitempty"`
	Account    *Account       `json:"account,omitempty"`
	Setting    *Setting       `json:"setting,omitempty"`
	Service    string         `json:"service,omitempty"`
	Action     string         `json:"action,omitempty"` // power: reboot or halt
	Diagnose   *Diagnose      `json:"diagnose,omitempty"`
	Passphrase string         `json:"passphrase,omitempty"` // backup
	File       string         `json:"file,omitempty"`       // backup-delete
	Detail     string         `json:"detail,omitempty"`     // system: DetailStatus, DetailServices or DetailLog
	Update     *UpdateRequest `json:"update,omitempty"`
}

// Parts of the system state. Without a detail OpSystem returns the
// settings only; the status runs several programs and the list of services
// asks the rc.d script of every enabled service.
const (
	DetailStatus   = "status"   // uptime, load, memory, disks, time synchronisation
	DetailServices = "services" // enabled services and whether they run
	DetailLog      = "log"      // connection to the log host
)

// Backup is the state of the backup for download.
type Backup struct {
	State    string    `json:"state"`          // "", running, done or failed
	File     string    `json:"file,omitempty"` // name in ExportDir
	Size     int64     `json:"size,omitempty"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
	Error    Text      `json:"error,omitzero"`
}

// SSHPort is the usual port of SSH and SFTP.
const SSHPort = 22

// Offsite is the nightly full backup that gateOS encrypts and stores on
// another system with SFTP.
type Offsite struct {
	Enabled   bool   `json:"enabled"`
	Host      string `json:"host,omitempty"` // name or address
	Port      int    `json:"port"`
	User      string `json:"user,omitempty"`
	Directory string `json:"directory,omitempty"` // empty: where the login ends
	HostKey   string `json:"host_key,omitempty"`  // "type key" of the server; none: refused with the one the server shows
	Hour      int    `json:"hour"`                // from this hour of the local time
	Keep      int    `json:"keep"`                // backups of this system on the server, 0: all

	// Passphrase opens the backups. The system keeps a public key made from
	// it and never the passphrase; in a setting an empty one keeps the key.
	Passphrase string `json:"passphrase,omitempty"`

	// State only.
	HasPassphrase bool        `json:"has_passphrase,omitempty"`
	Fingerprint   string      `json:"fingerprint,omitempty"` // of the host key
	PublicKey     string      `json:"public_key,omitempty"`  // with which this system logs in
	Last          *OffsiteRun `json:"last,omitempty"`
}

// States of a run.
const (
	RunRunning = "running"
	RunDone    = "done"
	RunFailed  = "failed"
)

// OffsiteRun is the last nightly backup.
type OffsiteRun struct {
	State    string    `json:"state"` // "" before the first one
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
	Error    Text      `json:"error,omitzero"`
	Success  time.Time `json:"success"` // last stored backup, with File and Size
	File     string    `json:"file,omitempty"`
	Size     int64     `json:"size,omitempty"`
}

// Setting changes one group of system settings.
type Setting struct {
	Kind     string   `json:"kind"`
	Hostname string   `json:"hostname,omitempty"`
	Domain   string   `json:"domain,omitempty"`
	Zone     string   `json:"zone,omitempty"`
	Servers  []string `json:"servers,omitempty"`
	Trusted  bool     `json:"trusted,omitempty"` // the time servers may set the clock at boot
	LogHost  string   `json:"log_host,omitempty"`
	LogPort  int      `json:"log_port,omitempty"`
	LogProto string   `json:"log_proto,omitempty"`
	LogCA    string   `json:"log_ca,omitempty"` // PEM, with tls; empty: CAs of the system
	Mirror   string   `json:"mirror,omitempty"`

	Proxy *UpdateProxy `json:"proxy,omitempty"`
	SNMP  *SNMP        `json:"snmp,omitempty"`
	SSH   *SSH         `json:"ssh,omitempty"`

	Offsite *Offsite `json:"offsite,omitempty"`
}

// SSH is the setting of the login over SSH.
type SSH struct {
	KeyOnly bool `json:"key_only"` // no login with a password
}

// SNMPHashes are the methods for the login of SNMPv3, the default first.
var SNMPHashes = []string{"sha256", "sha384", "sha512"}

// SNMPPort is the usual port of SNMP.
const SNMPPort = 161

// MIBDir holds the descriptions of the values snmpd(8) offers.
const MIBDir = "/usr/share/snmp/mibs"

// SNMP is the setup of snmpd(8) for monitoring systems, which may only read.
// The passwords and the community are never part of the state. In a setting
// an empty one keeps the stored one.
type SNMP struct {
	Enabled      bool     `json:"enabled"`
	Sources      []string `json:"sources"` // monitoring systems that may ask
	Port         int      `json:"port"`
	User         string   `json:"user,omitempty"` // SNMPv3 with login and encryption; empty: none
	Hash         string   `json:"hash"`           // of SNMPHashes
	AuthPassword string   `json:"auth_password,omitempty"`
	EncPassword  string   `json:"enc_password,omitempty"`
	V2c          bool     `json:"v2c,omitempty"` // SNMPv2c, without encryption
	Community    string   `json:"community,omitempty"`
	Contact      string   `json:"contact,omitempty"`
	Location     string   `json:"location,omitempty"`
	ARP          bool     `json:"arp,omitempty"` // the ARP table may be read
	// Foreign: the configuration is not from gatectl. Only Enabled is known.
	Foreign bool `json:"foreign,omitempty"`
	// Revision of the state. A setting with one is refused if the state has
	// changed since.
	Revision string `json:"revision,omitempty"`
}

// UpdateProxy is the HTTP proxy on the way to the updates; an empty Host
// means none.
type UpdateProxy struct {
	Host        string `json:"host,omitempty"` // name or IPv4 address
	Port        int    `json:"port,omitempty"`
	User        string `json:"user,omitempty"` // empty without a login
	Password    string `json:"password,omitempty"`
	HasPassword bool   `json:"has_password,omitempty"` // state: a password is stored; setting: keep it
}

// Address returns host:port, "" without a proxy.
func (p *UpdateProxy) Address() string {
	if p == nil || p.Host == "" {
		return ""
	}
	return net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
}

// Diagnose runs one read-only network test in a routing domain.
type Diagnose struct {
	Tool    string `json:"tool"` // ping, traceroute or lookup
	Target  string `json:"target"`
	Rdomain int    `json:"rdomain"`
}

// Values of SystemInfo.NTPTrust: whether ntpd(8) trusts the time servers to
// set a slow clock at boot.
const (
	TrustYes = "yes"
	TrustNo  = "no"
)

// SystemInfo is the state of the system shown on the overview.
type SystemInfo struct {
	Hostname   string    `json:"hostname"`
	Domain     string    `json:"domain"`
	Version    string    `json:"version"`
	Time       time.Time `json:"time"`
	Booted     time.Time `json:"booted"`               // with the status
	Load       string    `json:"load"`                 // averages of 1, 5 and 15 minutes
	RAM        *Memory   `json:"ram,omitempty"`        // with the status
	Paging     *Disk     `json:"swap_space,omitempty"` // nil: no swap space
	Disks      []Disk    `json:"disks"`
	Links      []Link    `json:"links,omitempty"` // with the status
	Services   []Service `json:"services"`
	Filter     *Filter   `json:"filter,omitempty"`   // with the services
	Switches   []string  `json:"switches,omitempty"` // settings of rc.conf(8) without a process, with the services
	Zone       string    `json:"zone"`
	NTPServers []string  `json:"ntp_servers"`
	NTPTrust   string    `json:"ntp_trust,omitempty"` // TrustYes, TrustNo, empty: gatectl does not know the setting
	NTPStatus  string    `json:"ntp_status"`
	LogHost    string    `json:"log_host,omitempty"`
	LogPort    int       `json:"log_port,omitempty"`
	LogProto   string    `json:"log_proto,omitempty"`
	LogCA      string    `json:"log_ca,omitempty"`   // PEM of the CAs that may sign the certificate of the log host
	LogLink    *LogLink  `json:"log_link,omitempty"` // with DetailLog, nil without a log host
	SNMP       *SNMP     `json:"snmp,omitempty"`     // nil: gatectl does not know the setting
	SSH        *SSH      `json:"ssh,omitempty"`      // nil: gatectl does not know the setting
	Backup     Backup    `json:"backup"`
	Offsite    *Offsite  `json:"offsite,omitempty"` // nil: gatectl does not know the setting
	Errors     []Text    `json:"errors,omitempty"`  // parts that could not be read
}

// States of the connection to the log host.
const (
	LogConnected = "connected"
	LogWaiting   = "waiting" // syslogd has just been started
	LogFailed    = "failed"
	LogUnchecked = "unchecked" // UDP has no connection
)

// LogLink is the state of the connection of syslogd(8) to the log host.
type LogLink struct {
	State  string `json:"state"`
	Detail Text   `json:"detail,omitzero"` // reason of a failure, usually as syslogd reports it
}

// Link is a network interface as the kernel reports it, also one without a
// configuration such as lo0.
type Link struct {
	Name      string   `json:"name"`
	MTU       int      `json:"mtu"`
	Addresses []string `json:"addresses,omitempty"` // with prefix
}

// Memory is the main memory as top(1) reports it. Active are the pages in
// use; Cache can be released when programs need it.
type Memory struct {
	Size     string `json:"size"`
	Active   string `json:"active"`
	Free     string `json:"free"`
	Cache    string `json:"cache"`
	Capacity string `json:"capacity"` // active share, "17%"
}

// Disk is one mounted file system.
type Disk struct {
	Mount    string `json:"mount"`
	Size     string `json:"size"`
	Used     string `json:"used"`
	Capacity string `json:"capacity"`
}

// Service is one enabled service.
type Service struct {
	Name    string `json:"name"`
	Running bool   `json:"running"`
	Restart bool   `json:"restart"` // may be restarted from the web
}

// Filter is the state of the packet filter pf(4), read from the kernel: pf
// has no process and therefore no state as a service.
type Filter struct {
	Enabled bool `json:"enabled"`
	Rules   int  `json:"rules"` // loaded rules
}

// Active reports whether traffic is filtered: without rules pf passes
// everything.
func (f Filter) Active() bool { return f.Enabled && f.Rules > 0 }

// Access is the management access: SSH and HTTPS are allowed from the
// sources on the management interface (PF).
type Access struct {
	Interface string   `json:"interface,omitempty"`
	Sources   []string `json:"sources,omitempty"`
	Revision  string   `json:"revision,omitempty"`
	Pending   *Pending `json:"pending,omitempty"` // replacement waiting for confirmation
	Error     Text     `json:"error,omitzero"`    // why the sources cannot be changed here
	// Clients are the sources that may use the service of the product, on the
	// address and port of ClientsAddress; empty without such a service.
	Clients        []string `json:"clients,omitempty"`
	ClientsAddress string   `json:"clients_address,omitempty"`
	ClientsPort    string   `json:"clients_port,omitempty"`
}

// Target is where a service may connect to: every address or the listed
// ones; without either, nowhere.
type Target struct {
	Any   bool     `json:"any,omitempty"`
	Hosts []string `json:"hosts,omitempty"` // addresses
	Ports string   `json:"ports,omitempty"` // "80, 443"; 1024:65535 for FTP data
}

// AddrTarget returns the target of a server "ip:port". A local server needs
// no permission: the loopback interface is not filtered.
func AddrTarget(server string) Target {
	addr, err := netip.ParseAddrPort(server)
	if err != nil {
		return Target{}
	}
	t := Target{Ports: strconv.Itoa(int(addr.Port()))}
	if !addr.Addr().IsLoopback() {
		t.Hosts = []string{addr.Addr().String()}
	}
	return t
}

// Outbound are the connections a product needs beside those of the system
// services.
type Outbound struct {
	Proxy Target `json:"proxy"` // forwarding service of the product: Squid, syslog-ng
	DNS   Target `json:"dns"`   // names looked up by the product
	Mail  Target `json:"mail"`  // mail relay of the product
	// Directory are the servers that check the logins of the web interface.
	Directory Target `json:"directory,omitzero"`
	// Listen are the ports for the clients that the settings of the product
	// decide on; fixed ones are in the rules of the profile.
	Listen Listen `json:"listen,omitzero"`
}

// Listen are ports of at least 1024 ("5514, 6514"), "" for none.
type Listen struct {
	TCP string `json:"tcp,omitempty"`
	UDP string `json:"udp,omitempty"`
}

// Outgoing lists the destinations the packet filter allows.
type Outgoing struct {
	Services []OutboundService `json:"services,omitempty"`
	Error    Text              `json:"error,omitzero"` // why gatectl does not keep them
}

// OutboundService is a service of Outgoing: dns, ntp, syslog, mail, proxy,
// product_dns, product_mail or product_directory.
type OutboundService struct {
	Name string `json:"name"`
	Target
}

// Account is the wanted state of a personal system account of an
// administrator: an OpenBSD account in the groups wheel and gateadmin with
// the bcrypt hash of the web password and the given SSH public keys. A
// request with Present false removes the account and ends its processes.
type Account struct {
	Name    string   `json:"name"`
	Present bool     `json:"present"`
	Hash    string   `json:"hash,omitempty"`
	Keys    []string `json:"keys,omitempty"`
}

// NetChange describes one change of the native network configuration.
type NetChange struct {
	Kind        string `json:"kind"`
	Interface   string `json:"interface,omitempty"`
	Mode        string `json:"mode,omitempty"`
	Address     string `json:"address,omitempty"`
	Rdomain     int    `json:"rdomain"`
	Gateway     string `json:"gateway,omitempty"`
	Destination string `json:"destination,omitempty"`
	// Roles are the roles INT and EXT the card takes over, also with
	// KindAdd and KindAddress. Servers are the DNS servers of the services
	// when they get their own routing domain.
	Roles   []string `json:"roles,omitempty"`
	Servers []string `json:"servers,omitempty"`
	// Ports are the network cards of a link aggregation, Parent is what a
	// VLAN is on.
	Ports  []string `json:"ports,omitempty"`
	Parent string   `json:"parent,omitempty"`
}

// ListenMark stands before the proxy port in the generated Squid file of a
// product when gatectl moved it to the address of the internal card. The
// product takes the address over into its settings.
const ListenMark = "# Address set by gatectl"

// Replacement replaces a list of sources. Old is the list the form showed.
type Replacement struct {
	Old string `json:"old"`
	New string `json:"new"`
}

// Response is the answer of gatectl web. gatectl web exits successfully
// whenever it answers; Error is set when the request was refused or failed,
// the native files are then unchanged or restored.
type Response struct {
	Error   Text         `json:"error,omitzero"`
	Message Text         `json:"message,omitzero"`
	State   *State       `json:"state,omitempty"`
	Pending *Pending     `json:"pending,omitempty"`
	System  *SystemInfo  `json:"system,omitempty"`
	Output  string       `json:"output,omitempty"` // text of a network test or the bill of materials
	Update  *UpdateState `json:"update,omitempty"`

	Inventory *Inventory `json:"inventory,omitempty"`
	// Alarms are the present alarms of the system. Their detail is a Text
	// in JSON.
	Alarms []alarm.Item `json:"alarms,omitempty"`
}

// State is the network configuration read from the native files.
type State struct {
	Revision   string      `json:"revision"`
	Interfaces []Interface `json:"interfaces"`
	Gateways   []Gateway   `json:"gateways"`
	Routes     []Route     `json:"routes"`
	DNS        DNS         `json:"dns"`        // services (routing domain 1)
	SystemDNS  DNS         `json:"system_dns"` // system (routing domain 0)
	Pending    *Pending    `json:"pending,omitempty"`
	Previous   Text        `json:"previous,omitzero"` // summary of the change rollback restores
	// PreviousToken names that change in the request to take it back.
	PreviousToken string    `json:"previous_token,omitempty"`
	Accounts      []Account `json:"accounts"` // managed system accounts, without hashes
	Access        Access    `json:"access"`   // management access
	Outbound      Outgoing  `json:"outbound"` // allowed outgoing destinations
}

// HasRdomain reports whether an interface is in routing domain n; without
// one the pages do not offer that routing domain.
func (s State) HasRdomain(n int) bool {
	for _, i := range s.Interfaces {
		if i.Rdomain == n {
			return true
		}
	}
	return false
}

// ServiceRdomain is the routing domain of the services: that of the card
// with the role INT.
func (s State) ServiceRdomain() int {
	for _, i := range s.Interfaces {
		if slices.Contains(i.Roles, "INT") {
			return i.Rdomain
		}
	}
	return 0
}

// Interface is one /etc/hostname.<name>, or a network card without one
// (Mode "unused").
type Interface struct {
	Name    string   `json:"name"`
	Rdomain int      `json:"rdomain"`
	Roles   []string `json:"roles"`
	Mode    string   `json:"mode"`    // static, dhcp, manual, none or unused
	Address string   `json:"address"` // configured prefix of a static interface
	// Address6 is the configured IPv6 address with its prefix, beside Address.
	Address6 string   `json:"address6,omitempty"`
	Live     []string `json:"live"` // addresses currently assigned
	// Shared is the address both nodes of a pair serve on this card;
	// SharedActive: this node does at the moment.
	Shared       string `json:"shared,omitempty"`
	Shared6      string `json:"shared6,omitempty"` // IPv6 address on the same carp(4) interface
	SharedActive bool   `json:"shared_active,omitempty"`

	Editable bool   `json:"editable"`
	Note     Text   `json:"note,omitzero"` // why it is not editable
	MAC      string `json:"mac,omitempty"`
	Link     string `json:"link,omitempty"` // status of a running interface

	// Ports are the network cards of a link aggregation, PortsDown those
	// of them that do not work in it. Bundle is the link aggregation a
	// network card belongs to, Parent is what a VLAN is on.
	Ports     []string `json:"ports,omitempty"`
	PortsDown []string `json:"ports_down,omitempty"`
	Bundle    string   `json:"bundle,omitempty"`
	Parent    string   `json:"parent,omitempty"`
}

// ModeUnused marks a network card found by the system without a file.
const ModeUnused = "unused"

// Removable reports whether the card can be taken out of use: the cards
// with a role belong to the installation.
func (i Interface) Removable() bool { return i.Editable && len(i.Roles) == 0 }

// Gateway is the default route of a routing domain.
type Gateway struct {
	Rdomain int    `json:"rdomain"`
	IPv6    bool   `json:"ipv6,omitempty"`
	Address string `json:"address"`
	File    string `json:"file"`
}

// Route is a static route written as a route command in hostname.if.
type Route struct {
	Rdomain     int    `json:"rdomain"`
	Destination string `json:"destination"`
	Gateway     string `json:"gateway"`
	Interface   string `json:"interface"`
}

// DNS lists the forwarders of a local resolver.
type DNS struct {
	Servers []string `json:"servers,omitempty"`
	Error   Text     `json:"error,omitzero"`
}

// Pending is a change of the management network awaiting confirmation.
type Pending struct {
	Token    string    `json:"token"`
	Deadline time.Time `json:"deadline"`
	Summary  Text      `json:"summary"`
	// Active is when the change took effect. On the command line only a
	// session that began later may confirm it.
	Active time.Time `json:"active,omitzero"`
}

// Client calls gatectl web through doas.
type Client struct {
	Doas    string // path of doas(1)
	Timeout time.Duration
}

// Call sends a request and decodes the response. A refused request is
// returned as error with the message of gatectl (Localize).
func (c Client) Call(ctx context.Context, request Request) (Response, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return Response{}, err
	}
	if len(body) > MaxMessage {
		return Response{}, errors.New("gatectl: request too large")
	}
	out, err := doas.Run(ctx, doas.Command{Doas: c.Doas, Args: []string{"-n", Path, "web"},
		Stdin: body, Timeout: c.Timeout, Label: "gatectl web"})
	if err != nil {
		return Response{}, err
	}
	limit := MaxMessage
	switch {
	case request.Op == OpInventory || request.Op == OpBill:
		limit = MaxInventory
	case strings.HasPrefix(request.Op, "update-"):
		limit = MaxUpdate
	}
	if len(out) > limit {
		return Response{}, errors.New("gatectl: response too large")
	}
	var response Response
	if err = json.Unmarshal(out, &response); err != nil {
		return Response{}, fmt.Errorf("gatectl: invalid response: %w", err)
	}
	if err = response.Error.Err(); err != nil {
		return response, err
	}
	return response, nil
}
