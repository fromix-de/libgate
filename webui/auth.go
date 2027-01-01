package webui

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/fromix-de/libgate/directory"
	"github.com/fromix-de/libgate/pairstate"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/totp"
)

var (
	// errUnauthorized: name, password or one-time code is wrong.
	errUnauthorized = errors.New("unauthorized")
	// errThrottled: too many failures, the next attempt has to wait.
	errThrottled = errors.New("too many failed attempts")
	// errFirstSignIn: a user of the directory service is new or has other
	// roles, which only the active node of a pair can store.
	errFirstSignIn = errors.New("first sign-in on the passive node")
	// errRecoveryPassive: a recovery code can only be used up on the active node.
	errRecoveryPassive = errors.New("recovery code on the passive node")
)

// codeField is the form field with the one-time code beside a password that
// is asked again. Fields with a leading underscore never reach the draft.
const codeField = "_code"

// directoryAuditor is the name in the audit log for changes the directory
// service causes.
const directoryAuditor = "directory"

// Authenticator signs users in and checks their password and one-time code
// again before a system change.
//
// The number of bcrypt checks at the same time is limited, failures are
// delayed and repeated ones have to wait. Requests to the directory service
// have a limit of their own, so that a server that does not answer never
// keeps a local administrator out.
type Authenticator struct {
	store     *store.Store
	settings  settings.Store
	pair      func() *pairstate.Status
	logger    *slog.Logger
	now       func() time.Time
	dummyHash []byte

	local, remote    chan struct{}
	passwords, codes *throttle
	sessions         sessions
}

// NewAuthenticator creates an Authenticator. pair returns the state of the
// pair the node belongs to; nil for a product that cannot be paired.
func NewAuthenticator(db *store.Store, live settings.Store, pair func() *pairstate.Status, logger *slog.Logger) (*Authenticator, error) {
	key := make([]byte, 32)
	_, _ = rand.Read(key) // never fails, see crypto/rand
	cfg := live.CommonConfig().Auth
	dummy, err := bcrypt.GenerateFromPassword(key, cfg.BcryptCost)
	if err != nil {
		return nil, fmt.Errorf("generate dummy hash: %w", err)
	}
	return &Authenticator{
		store: db, settings: live, pair: pair, logger: logger, now: time.Now, dummyHash: dummy,
		local: make(chan struct{}, cfg.MaxConcurrentChecks), remote: make(chan struct{}, cfg.MaxConcurrentChecks),
		passwords: newThrottle(5, 30*time.Second, 5*time.Minute),
		codes:     newThrottle(5, time.Minute, 15*time.Minute),
		sessions:  sessions{list: map[[sha256.Size]byte]*session{}},
	}, nil
}

func (a *Authenticator) passive() bool { return a.pair != nil && a.pair().ReadOnly() }

// maxLoginName is longer than any name of a local or directory user.
const maxLoginName = 256

// attemptSource names where attempts come from: the address of the client, of
// IPv6 its /64, in which a single host can use any address.
func attemptSource(address string) string {
	if ip, err := netip.ParseAddr(address); err == nil && ip.Is6() {
		if network, err := ip.WithZone("").Prefix(64); err == nil {
			return network.String()
		}
	}
	return address
}

// checkPassword returns the user for a valid name and password. source
// separates the attempts for one name, so that a guesser elsewhere does not
// keep the user out. remote asks the directory service instead of the local
// accounts; neither stands in for the other.
func (a *Authenticator) checkPassword(ctx context.Context, username, password, source string, remote bool) (store.User, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if len(username) > maxLoginName {
		return store.User{}, errUnauthorized
	}
	key := username + "\x00" + source
	if a.passwords.begin(key, a.now()) > 0 {
		return store.User{}, errThrottled
	}
	verify := a.verifyLocal
	if remote {
		verify = a.verifyDirectory
	}
	user, err := verify(ctx, username, password)
	a.settle(ctx, key, err)
	if err != nil {
		a.delay(ctx)
		return store.User{}, err
	}
	return user, nil
}

// settle ends an attempt with a password. Without an answer of the directory
// service it was no failure of the user. An attempt the client has broken off
// stays counted.
func (a *Authenticator) settle(ctx context.Context, key string, err error) {
	switch {
	case err == nil:
		a.passwords.clear(key)
	case errors.Is(err, directory.ErrUnavailable) && ctx.Err() == nil:
		a.passwords.undo(key)
	}
}

// acquire takes a slot; release gives it back.
func acquire(ctx context.Context, slots chan struct{}) (release func(), err error) {
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// verifyLocal checks the password of a local user with bcrypt. All other names
// are compared against a dummy hash so that response times do not reveal
// valid ones.
func (a *Authenticator) verifyLocal(ctx context.Context, username, password string) (store.User, error) {
	user, err := a.store.Q().UserByName(ctx, username)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return store.User{}, err
	}
	isLocal := err == nil && !user.Directory
	release, err := acquire(ctx, a.local)
	if err != nil {
		return store.User{}, err
	}
	defer release()
	hash := a.dummyHash
	if isLocal {
		hash = []byte(user.PasswordHash)
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil || !isLocal {
		return store.User{}, errUnauthorized
	}
	return user, nil
}

// verifyDirectory asks the directory service and keeps the user and the roles
// in step with its answer.
func (a *Authenticator) verifyDirectory(ctx context.Context, username, password string) (store.User, error) {
	service := a.settings.Common().Directory
	if !service.Enabled {
		return store.User{}, errUnauthorized
	}
	release, err := acquire(ctx, a.remote)
	if err != nil {
		return store.User{}, err
	}
	defer release()
	identity, err := service.Login(ctx, a.resolver(), username, password)
	if errors.Is(err, directory.ErrRefused) {
		a.logger.Warn("login refused by the directory service", "reason", err)
		return store.User{}, errUnauthorized
	}
	if err != nil {
		return store.User{}, err
	}
	user, err := a.store.Q().UserByName(ctx, identity.Name)
	switch {
	case err == nil && !user.Directory:
		// The name the directory knows the user by belongs to a local user.
		a.logger.Warn("login refused: the name of the directory user belongs to a local user", "username", identity.Name)
		return store.User{}, errUnauthorized
	case err == nil && user.Roles == identity.Roles:
		return user, nil
	case err != nil && !errors.Is(err, store.ErrNotFound):
		return store.User{}, err
	case a.passive():
		return store.User{}, errFirstSignIn
	}
	known := err == nil
	err = a.store.InTx(ctx, func(q store.Queries) error {
		action := "user.update"
		if known {
			if err := q.SetUserRoles(ctx, user.ID, identity.Roles); err != nil {
				return err
			}
		} else {
			action = "user.create"
			if _, err := q.CreateDirectoryUser(ctx, identity.Name, identity.Roles, a.now()); err != nil {
				return err
			}
		}
		if user, err = q.UserByName(ctx, identity.Name); err != nil {
			return err
		}
		return q.AddAudit(ctx, store.AuditEntry{Time: a.now(), Username: directoryAuditor, Action: action,
			Details: fmt.Sprintf("%s role=%s", identity.Name, identity.Roles)})
	})
	return user, err
}

// testDirectory checks a login with the directory service only and returns
// the roles it gives.
func (a *Authenticator) testDirectory(ctx context.Context, username, password string) (store.Roles, error) {
	key := strings.ToLower(username) + "\x00test"
	if a.passwords.begin(key, a.now()) > 0 {
		return "", errThrottled
	}
	release, err := acquire(ctx, a.remote)
	if err != nil {
		return "", err
	}
	defer release()
	identity, err := a.settings.Common().Directory.Login(ctx, a.resolver(), username, password)
	a.settle(ctx, key, err)
	if err != nil {
		return "", err
	}
	return identity.Roles, nil
}

// resolver looks up the servers of the directory service with the DNS server
// of the settings: the sandbox hides the configuration of the system.
func (a *Authenticator) resolver() *net.Resolver {
	server := a.settings.CommonConfig().DNS.Resolver
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, network, server)
	}}
}

// checkCode checks the one-time or recovery code of a user and uses it up.
func (a *Authenticator) checkCode(ctx context.Context, user store.User, code string) error {
	code = codeDigits(code)
	if len(code) == recoveryLength {
		// Too long to be guessed, so it works while the one-time codes have
		// to wait.
		if a.passive() {
			return errRecoveryPassive
		}
		err := a.store.InTx(ctx, func(q store.Queries) error {
			if err := q.UseRecoveryCode(ctx, user.ID, hashRecovery(code)); err != nil {
				return err
			}
			return q.AddAudit(ctx, store.AuditEntry{Time: a.now(), Username: user.Username, Action: "account.recovery_code"})
		})
		return a.codeResult(ctx, user, err)
	}
	if a.codes.begin(user.Username, a.now()) > 0 {
		return errThrottled
	}
	factor, err := a.store.Q().SecondFactor(ctx, user.ID)
	if err != nil {
		return err
	}
	step, ok := totp.Match(factor.Secret, code, a.now())
	err = store.ErrNotFound
	if ok {
		err = a.store.Q().UseCodeStep(ctx, user.ID, step)
	}
	return a.codeResult(ctx, user, err)
}

// codeDigits removes what people type to structure a code.
func codeDigits(code string) string {
	return strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(code))
}

func (a *Authenticator) codeResult(ctx context.Context, user store.User, err error) error {
	if errors.Is(err, store.ErrNotFound) {
		a.delay(ctx)
		return errUnauthorized
	}
	if err == nil {
		a.codes.clear(user.Username)
	}
	return err
}

func (a *Authenticator) delay(ctx context.Context) {
	timer := time.NewTimer(a.settings.CommonConfig().Auth.FailureDelay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

// Reauthenticate checks the password of the signed-in user again and, with a
// second factor, a one-time code. A request replayed by an activation that
// asked for them passes.
func (a *Authenticator) Reauthenticate(r *http.Request, password string) error {
	if state := replayOf(r); state != nil && state.reauthenticated {
		return nil
	}
	user := CurrentUser(r)
	if password == "" || user.Username == "" {
		return errBadPassword
	}
	// A failure here must not keep the user from signing in.
	checked, err := a.checkPassword(r.Context(), user.Username, password, "confirm", user.Directory)
	if err == nil && checked.ID != user.ID {
		err = errUnauthorized
	}
	if err == nil && checked.SecondFactor() {
		err = a.checkCode(r.Context(), checked, r.PostFormValue(codeField))
	}
	if errors.Is(err, errUnauthorized) {
		return errBadPassword
	}
	return err
}

// ReauthKey returns the text key for an error of Reauthenticate.
func ReauthKey(err error) string {
	for _, entry := range signInErrors {
		if errors.Is(err, entry.Err) {
			return "flash." + entry.Key
		}
	}
	return "flash.internal"
}

// signInErrors are the messages for errors of the sign-in.
var signInErrors = []ErrorKey{
	{errBadPassword, "bad_password"},
	{errThrottled, "throttled"},
	{errFirstSignIn, "first_sign_in"},
	{errRecoveryPassive, "recovery_passive"},
	{directory.ErrUnavailable, "directory_unavailable"},
}

// current returns the session of a request; a request of the user keeps it
// alive.
func (a *Authenticator) current(r *http.Request) (signedIn, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return signedIn{}, false
	}
	conf := a.settings.CommonConfig().Auth
	found, ok := a.sessions.get(cookie.Value, conf.SessionIdle, conf.SessionMax, a.now())
	if !ok {
		return signedIn{}, false
	}
	user, err := a.store.Q().UserByID(r.Context(), found.userID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.sessions.end(cookie.Value)
		} else if !errors.Is(err, context.Canceled) {
			a.logger.Error("reading the user of a session failed", "error", err)
		}
		return signedIn{}, false
	}
	if stampOf(user) != found.stamp || user.Directory && !a.settings.Common().Directory.Enabled {
		a.sessions.end(cookie.Value)
		return signedIn{}, false
	}
	if !background(r) {
		a.sessions.change(cookie.Value, func(s *session) { s.used = a.now() })
	}
	return signedIn{session: found, id: cookie.Value, user: user}, true
}

// sessionCookie has the prefix that ties the cookie to this host and HTTPS.
const sessionCookie = "__Host-session"

// start opens a session and sends its cookie, in place of the one before.
func (a *Authenticator) start(w http.ResponseWriter, r *http.Request, user store.User, pending bool) {
	if old, err := r.Cookie(sessionCookie); err == nil {
		a.sessions.end(old.Value)
	}
	conf := a.settings.CommonConfig().Auth
	a.sessions.prune(conf.SessionIdle, conf.SessionMax, a.now())
	a.setCookie(w, a.sessions.open(user, pending, a.now()), 0)
}

// finish ends the session of a request.
func (a *Authenticator) finish(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		a.sessions.end(cookie.Value)
	}
	a.setCookie(w, "", -1)
}

func (a *Authenticator) setCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: value, Path: "/", MaxAge: maxAge, Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode})
}

// renew keeps the session of a request after the user has changed the own
// password or second factor; all other sessions of the user end.
func (a *Authenticator) renew(r *http.Request) error {
	own, _ := r.Context().Value(sessionKey).(signedIn)
	user, err := a.store.Q().UserByID(r.Context(), own.user.ID)
	if err != nil {
		return err
	}
	a.sessions.change(own.id, func(s *session) { s.stamp, s.enrolment = stampOf(user), "" })
	return nil
}

// Recovery codes have 80 random bits, so a plain hash is enough.
const (
	recoveryCodes  = 10
	recoveryBytes  = 10
	recoveryLength = 16
)

// newRecoveryCodes returns new recovery codes for display and their hashes.
func newRecoveryCodes() (codes, hashes []string) {
	for range recoveryCodes {
		value := make([]byte, recoveryBytes)
		_, _ = rand.Read(value) // never fails, see crypto/rand
		code := base32.StdEncoding.EncodeToString(value)
		codes = append(codes, code[:4]+"-"+code[4:8]+"-"+code[8:12]+"-"+code[12:])
		hashes = append(hashes, hashRecovery(code))
	}
	return codes, hashes
}

func hashRecovery(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// HashPassword returns a bcrypt hash of password.
func HashPassword(password string, cost int) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), cost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hash), nil
}
