// Package sharedstate holds what the products have in common when the nodes of
// a pair exchange their state (package pairstate): users, reactions to
// anomalies, checks, the fixed order of the entries and the adoption of a
// state together with the settings file.
package sharedstate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/totp"
	"github.com/fromix-de/libgate/validate"
)

// User is a user of the web interface. System accounts and SSH keys are not
// part of the state: gatectl manages them on each node.
type User struct {
	Name         string `json:"name"`
	PasswordHash string `json:"password_hash"`
	Role         string `json:"role"`
	Language     string `json:"language,omitempty"`
	// Directory marks a user of the directory service, without a password.
	Directory bool          `json:"directory,omitempty"`
	Factor    *SecondFactor `json:"second_factor,omitempty"`
}

// SecondFactor are the one-time codes of a user. The code used last is not
// part of the state: it would change with every sign-in.
type SecondFactor struct {
	Secret   string   `json:"secret"`
	Created  int64    `json:"created_at"`
	Recovery []string `json:"recovery,omitempty"` // hashes
}

// Origin records who created an entry and when. Times are Unix seconds, 0
// means none.
type Origin struct {
	CreatedBy string `json:"created_by"`
	CreatedAt int64  `json:"created_at"`
}

// NewOrigin returns the origin of an entry.
func NewOrigin(by string, at time.Time) Origin {
	return Origin{CreatedBy: by, CreatedAt: store.UnixTime(at)}
}

// Time returns when the entry was created.
func (o Origin) Time() time.Time { return store.FromUnix(o.CreatedAt) }

// Reaction silences an anomaly indicator for a host.
type Reaction struct {
	Indicator string `json:"indicator"`
	Address   string `json:"address"`
	Kind      string `json:"kind"`
	Note      string `json:"note,omitempty"`
	ExpiresAt int64  `json:"expires_at,omitempty"`
	Origin
}

// ReadUsers returns the users.
func ReadUsers(ctx context.Context, q store.Queries) ([]User, error) {
	users, err := q.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	var out []User
	for _, u := range users {
		user := User{Name: u.Username, PasswordHash: u.PasswordHash, Role: string(u.Roles), Language: u.Language, Directory: u.Directory}
		if u.SecondFactor() {
			factor, err := q.SecondFactor(ctx, u.ID)
			if err != nil {
				return nil, err
			}
			user.Factor = &SecondFactor{Secret: factor.Secret, Created: store.UnixTime(factor.Created), Recovery: factor.Recovery}
		}
		out = append(out, user)
	}
	return out, nil
}

// WriteUsers replaces the users.
func WriteUsers(ctx context.Context, q store.Queries, users []User, now time.Time) error {
	present, err := q.ListUsers(ctx)
	if err != nil {
		return err
	}
	ids := map[string]int64{}
	for _, u := range present {
		// A user that changes between the system and the directory service is
		// another person as far as sessions and system accounts go.
		if !slices.ContainsFunc(users, func(wanted User) bool { return wanted.Name == u.Username && wanted.Directory == u.Directory }) {
			if err := q.DeleteUser(ctx, u.ID); err != nil {
				return err
			}
			continue
		}
		ids[u.Username] = u.ID
	}
	for _, u := range users {
		id, exists := ids[u.Name]
		if !exists {
			create := func() (int64, error) { return q.CreateUser(ctx, u.Name, u.PasswordHash, store.Roles(u.Role), now) }
			if u.Directory {
				create = func() (int64, error) { return q.CreateDirectoryUser(ctx, u.Name, store.Roles(u.Role), now) }
			}
			if id, err = create(); err != nil {
				return err
			}
		}
		if err := writeFactor(ctx, q, id, u.Factor); err != nil {
			return err
		}
		if err := errors.Join(q.SetUserPassword(ctx, id, u.PasswordHash), q.SetUserRoles(ctx, id, store.Roles(u.Role)),
			q.SetUserLanguage(ctx, id, u.Language)); err != nil {
			return err
		}
		// As in the web interface.
		if !(store.User{Roles: store.Roles(u.Role), Directory: u.Directory}).MayHaveSystemAccount() {
			if err := q.SetSystemAccess(ctx, id, false, now); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeFactor(ctx context.Context, q store.Queries, id int64, factor *SecondFactor) error {
	if factor == nil {
		if err := q.DeleteSecondFactor(ctx, id); !errors.Is(err, store.ErrNotFound) {
			return err
		}
		return nil
	}
	return q.SetSecondFactor(ctx, id, store.SecondFactor{Secret: factor.Secret, Created: store.FromUnix(factor.Created), Recovery: factor.Recovery})
}

// ReadReactions returns the reactions of the pair. Acknowledged anomalies are
// not part of the state: they depend on what this node has seen.
func ReadReactions(ctx context.Context, q store.Queries, now time.Time) ([]Reaction, error) {
	reactions, err := q.ListAnomalyReactions(ctx, now)
	var out []Reaction
	for _, r := range reactions {
		if r.Kind == store.ReactionAck {
			continue
		}
		entry := Reaction{Indicator: r.Indicator, Address: r.Address, Kind: r.Kind, Note: r.Note, ExpiresAt: store.UnixTime(r.ExpiresAt),
			Origin: NewOrigin(r.CreatedBy, r.CreatedAt)}
		out = append(out, entry)
	}
	return out, err
}

// ClearReactions is the SQL statement that removes the reactions of the pair.
const ClearReactions = "DELETE FROM anomaly_reactions WHERE kind <> '" + store.ReactionAck + "'"

// WriteReactions stores the reactions after ClearReactions.
func WriteReactions(ctx context.Context, q store.Queries, reactions []Reaction) error {
	for _, r := range reactions {
		if err := q.PutAnomalyReaction(ctx, store.AnomalyReaction{Indicator: r.Indicator, Address: r.Address, Kind: r.Kind,
			Note: r.Note, ExpiresAt: store.FromUnix(r.ExpiresAt), CreatedBy: r.CreatedBy, CreatedAt: r.Time()}); err != nil {
			return err
		}
	}
	return nil
}

// Expired reports whether a time of the state has passed.
func Expired(at int64, now time.Time) bool { return at != 0 && at <= store.UnixTime(now) }

// SettleReactions removes the expired reactions.
func SettleReactions(reactions []Reaction, now time.Time) []Reaction {
	return slices.DeleteFunc(reactions, func(r Reaction) bool { return Expired(r.ExpiresAt, now) })
}

// Order sorts plain entries by all their fields.
func Order[E any](entries []E) error {
	type keyed struct {
		key   []byte
		entry E
	}
	sorted := make([]keyed, len(entries))
	for i, entry := range entries {
		key, err := json.Marshal(entry)
		if err != nil {
			return err
		}
		sorted[i] = keyed{key, entry}
	}
	slices.SortFunc(sorted, func(a, b keyed) int { return bytes.Compare(a.key, b.key) })
	for i := range sorted {
		entries[i] = sorted[i].entry
	}
	return nil
}

// ErrNotCanonical is reported for a value the web interface would have
// stored differently.
var ErrNotCanonical = errors.New("not in canonical form")

// Canonical checks the result of a normalisation: value must not change.
func Canonical(got, value string, err error) error {
	if err == nil && got != value {
		return ErrNotCanonical
	}
	return err
}

// maxText limits descriptions, notes and user names of the origin.
const maxText = 500

// Checker collects the errors of a state.
type Checker struct{ errs []error }

// Report adds an error of the entry what.
func (c *Checker) Report(what string, err error) {
	if err != nil {
		c.errs = append(c.errs, fmt.Errorf("shared state: %s: %w", what, err))
	}
}

// Err returns all errors.
func (c *Checker) Err() error { return errors.Join(c.errs...) }

// Text checks a free text.
func (c *Checker) Text(what, value string) {
	got, err := validate.Text(value, maxText)
	c.Report(what, Canonical(got, value, err))
}

// Name checks a required name.
func (c *Checker) Name(what, value string) {
	got, err := validate.Name(value)
	c.Report(fmt.Sprintf("%s %q", what, value), Canonical(got, value, err))
}

// Host checks the address and the alias of a host.
func (c *Checker) Host(address, alias string) {
	c.Address("host", address)
	got, err := validate.OptionalName(alias)
	c.Report("alias", Canonical(got, alias, err))
}

// Address checks an IP address.
func (c *Checker) Address(what, value string) {
	address, err := validate.IPAddress(value)
	if err == nil {
		err = Canonical(address.String(), value, nil)
	}
	c.Report(fmt.Sprintf("%s %q", what, value), err)
}

// Users checks the users; one of them must be an administrator.
func (c *Checker) Users(users []User) {
	admins := 0
	for _, u := range users {
		_, nameErr := validate.Username(u.Name)
		roles, roleErr := store.ParseRoles(u.Role)
		if roleErr == nil {
			roleErr = Canonical(string(roles), u.Role, nil)
		}
		_, hashErr := bcrypt.Cost([]byte(u.PasswordHash))
		if u.Directory {
			hashErr = nil
			if u.PasswordHash != "" {
				hashErr = errors.New("user of the directory service with a password")
			}
		}
		c.Report(fmt.Sprintf("user %q", u.Name), errors.Join(nameErr, roleErr, hashErr, u.Factor.check()))
		c.Text("language", u.Language)
		if roles.Has(store.RoleAdmin) && !u.Directory {
			admins++
		}
	}
	if admins == 0 {
		c.Report("users", errors.New("no administrator"))
	}
}

// maxRecovery limits the recovery codes of one user.
const maxRecovery = 100

func (f *SecondFactor) check() error {
	if f == nil {
		return nil
	}
	if totp.Valid(f.Secret) != nil || f.Created <= 0 || len(f.Recovery) > maxRecovery {
		return errors.New("invalid second factor")
	}
	for _, hash := range f.Recovery {
		if sum, err := hex.DecodeString(hash); err != nil || len(sum) != sha256.Size {
			return errors.New("invalid recovery code")
		}
	}
	return nil
}

// Reactions checks the reactions; known reports whether an indicator exists.
func (c *Checker) Reactions(reactions []Reaction, known func(string) bool) {
	for _, r := range reactions {
		if !known(r.Indicator) || (r.Kind != store.ReactionMute && r.Kind != store.ReactionExclude) {
			c.Report("reaction", fmt.Errorf("unknown indicator %q or kind %q", r.Indicator, r.Kind))
		}
		c.Address("reaction", r.Address)
		c.Text("reaction", r.Note)
		c.Text("reaction", r.CreatedBy)
	}
}
