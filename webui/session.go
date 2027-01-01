package webui

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fromix-de/libgate/store"
)

const (
	// CSRFField is the form field with the token of the session.
	CSRFField  = "csrf_token"
	csrfHeader = "X-CSRF-Token"
	// backgroundHeader marks a request a page sends by itself, for example to
	// follow a running update. It does not keep a session alive.
	backgroundHeader = "X-Background"

	// maxSessions limits the sessions of one user; the oldest one ends.
	maxSessions = 20
	// codeWindow is the time to enter the one-time code after the password.
	codeWindow = 5 * time.Minute
)

// session is a sign-in of a browser. Sessions are kept in memory only: a
// restart of the service ends all of them.
type session struct {
	userID int64
	// stamp identifies the state of the account at the sign-in; a changed
	// password, role or second factor ends the session.
	stamp         [sha256.Size]byte
	csrf          string
	created, used time.Time
	// pending: the password was right, the one-time code is missing.
	pending bool
	// enrolment is the secret of a second factor that is being set up.
	enrolment string
}

// sessions finds a session by the SHA-256 of the identifier in the cookie.
type sessions struct {
	mu   sync.Mutex
	list map[[sha256.Size]byte]*session
}

func randomText() string {
	value := make([]byte, 32)
	_, _ = rand.Read(value) // never fails, see crypto/rand
	return base64.RawURLEncoding.EncodeToString(value)
}

// stampOf covers everything that must end the sessions of a user when it
// changes. A user deleted and created again gets another one as well.
func stampOf(u store.User) [sha256.Size]byte {
	return sha256.Sum256(fmt.Appendf(nil, "%d\x00%s\x00%s\x00%s\x00%t\x00%d\x00%d", u.ID, u.Username, u.PasswordHash, u.Roles, u.Directory,
		u.SecondFactorSince.Unix(), u.CreatedAt.Unix()))
}

// open starts a session and returns the identifier for the cookie.
func (s *sessions) open(user store.User, pending bool, now time.Time) string {
	id := randomText()
	s.mu.Lock()
	defer s.mu.Unlock()
	var own [][sha256.Size]byte
	for key, other := range s.list {
		if other.userID == user.ID {
			own = append(own, key)
		}
	}
	if len(own) >= maxSessions {
		slices.SortFunc(own, func(a, b [sha256.Size]byte) int { return s.list[a].used.Compare(s.list[b].used) })
		for _, key := range own[:len(own)-maxSessions+1] {
			delete(s.list, key)
		}
	}
	s.list[sha256.Sum256([]byte(id))] = &session{userID: user.ID, stamp: stampOf(user), csrf: randomText(), created: now, used: now, pending: pending}
	return id
}

// get returns a copy of a session that has not run out.
func (s *sessions) get(id string, idle, max time.Duration, now time.Time) (session, bool) {
	key := sha256.Sum256([]byte(id))
	s.mu.Lock()
	defer s.mu.Unlock()
	found, ok := s.list[key]
	if !ok {
		return session{}, false
	}
	if found.pending {
		max = codeWindow
	}
	if now.Sub(found.used) > idle || now.Sub(found.created) > max {
		delete(s.list, key)
		return session{}, false
	}
	return *found, true
}

// change changes a session, if it still exists.
func (s *sessions) change(id string, fn func(*session)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if found, ok := s.list[sha256.Sum256([]byte(id))]; ok {
		fn(found)
	}
}

func (s *sessions) end(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.list, sha256.Sum256([]byte(id)))
}

// prune removes the sessions that have run out.
func (s *sessions) prune(idle, max time.Duration, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, found := range s.list {
		if now.Sub(found.used) > idle || now.Sub(found.created) > max {
			delete(s.list, key)
		}
	}
}

// signedIn is the session of a request, in its context.
type signedIn struct {
	session
	id   string
	user store.User
}

// background reports whether a page sent the request without the user.
func background(r *http.Request) bool {
	return r.Header.Get(backgroundHeader) != "" || strings.HasPrefix(r.Header.Get("Accept"), "text/event-stream")
}

// csrfValid reports whether token belongs to the session.
func (s session) csrfValid(token string) bool {
	return s.csrf != "" && subtle.ConstantTimeCompare([]byte(s.csrf), []byte(token)) == 1
}
