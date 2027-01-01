package totp

import (
	"testing"
	"time"
)

// TestVectors uses the vectors of RFC 6238, appendix B, shortened to six
// digits.
func TestVectors(t *testing.T) {
	secret := encoding.EncodeToString([]byte("12345678901234567890"))
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471",
		1234567890: "005924", 2000000000: "279037", 20000000000: "353130"} {
		if got, err := Code(secret, time.Unix(at, 0)); err != nil || got != want {
			t.Errorf("code at %d = %s, %v, want %s", at, got, err, want)
		}
	}
}

func TestMatch(t *testing.T) {
	secret, now := NewSecret(), time.Unix(1_800_000_000, 0)
	if err := Valid(secret); err != nil {
		t.Fatal(err)
	}
	for offset, want := range map[time.Duration]bool{0: true, 30 * time.Second: true, -30 * time.Second: true, time.Minute: false, -time.Minute: false} {
		code, _ := Code(secret, now.Add(offset))
		step, ok := Match(secret, code, now)
		if ok != want || ok && step != now.Add(offset).Unix()/period {
			t.Errorf("code of %s: %d %v", offset, step, ok)
		}
	}
	for _, code := range []string{"", "12345", "1234567", "abcdef"} {
		if _, ok := Match(secret, code, now); ok {
			t.Errorf("%q accepted", code)
		}
	}
	for _, bad := range []string{"", "!", "ABCDEFGH", secret + "AAAAAAAA"} {
		if Valid(bad) == nil {
			t.Errorf("secret %q accepted", bad)
		}
	}
}

func TestURI(t *testing.T) {
	want := "otpauth://totp/patchGate%20gate1:max.muster?secret=ABC&issuer=patchGate+gate1"
	if got := URI("patchGate gate1", "max.muster", "ABC"); got != want {
		t.Error(got)
	}
}
