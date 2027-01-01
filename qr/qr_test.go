package qr

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

// TestStable pins the codes of all versions. The expected values were taken
// after an independent decoder (ZXing) had read every one of these codes.
func TestStable(t *testing.T) {
	for i, l := range layouts {
		bytes := l.data() - 2
		if i == 9 {
			bytes--
		}
		text := strings.Repeat("otpauth://totp/", 20)[:bytes]
		code, err := Encode(text)
		if err != nil || code.size != 21+4*i {
			t.Fatalf("version %d: %v", i+1, err)
		}
		sum := sha256.Sum256([]byte(code.SVG("code")))
		if got := hex.EncodeToString(sum[:6]); got != stable[i] {
			t.Errorf("version %d: %q", i+1, got)
		}
	}
	if _, err := Encode(strings.Repeat("x", 214)); !errors.Is(err, ErrTooLong) {
		t.Error(err)
	}
}

var stable = [10]string{"8b427cce44fd", "fe3b6140ba81", "0ae523826e23", "6f02b8643677", "1863151b5d85", "96b599484788", "407295d71ddd", "b3e145b15d19", "bbe6839374e2", "726b281a551f"}
