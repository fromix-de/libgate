// Package totp implements time-based one-time codes (RFC 6238) with the
// parameters every authenticator app supports: HMAC-SHA-1, 30 seconds, six
// digits.
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"time"
)

const (
	period = 30 // seconds
	digits = 6
	// secretBytes is the length RFC 4226 recommends.
	secretBytes = 20
	// skew is the number of time steps a clock may be off.
	skew = 1
)

var encoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret returns a random secret in base32.
func NewSecret() string {
	secret := make([]byte, secretBytes)
	_, _ = rand.Read(secret) // never fails, see crypto/rand
	return encoding.EncodeToString(secret)
}

// Valid checks the form of a secret made by NewSecret.
func Valid(secret string) error {
	key, err := encoding.DecodeString(secret)
	if err == nil && len(key) != secretBytes {
		err = fmt.Errorf("%d bytes instead of %d", len(key), secretBytes)
	}
	if err != nil {
		return fmt.Errorf("secret of the one-time codes: %w", err)
	}
	return nil
}

// Match returns the time step of a code that is valid at now.
func Match(secret, code string, now time.Time) (step int64, ok bool) {
	key, err := encoding.DecodeString(secret)
	if err != nil || len(code) != digits {
		return 0, false
	}
	current := now.Unix() / period
	for s := current - skew; s <= current+skew; s++ {
		if subtle.ConstantTimeCompare([]byte(at(key, s)), []byte(code)) == 1 {
			step, ok = s, true
		}
	}
	return step, ok
}

// Code returns the code of a secret at now.
func Code(secret string, now time.Time) (string, error) {
	key, err := encoding.DecodeString(secret)
	if err != nil {
		return "", err
	}
	return at(key, now.Unix()/period), nil
}

// at is the HOTP value of RFC 4226 for the counter step.
func at(key []byte, step int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:]) & 0x7fffffff
	return fmt.Sprintf("%0*d", digits, value%1_000_000)
}

// URI returns the address an authenticator app reads from a QR code. issuer
// and account are shown in the app.
func URI(issuer, account, secret string) string {
	return "otpauth://totp/" + url.PathEscape(issuer) + ":" + url.PathEscape(account) +
		"?secret=" + secret + "&issuer=" + url.QueryEscape(issuer)
}
