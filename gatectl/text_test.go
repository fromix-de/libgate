package gatectl

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
)

func TestTextLanguages(t *testing.T) {
	messages["test"] = map[string]string{"%s instead of %s": "statt %[2]s nun %[1]s", "failed: %w": "Fehler: %w", "saved": "gespeichert"}
	defer delete(messages, "test")
	inner := Errorf("%s instead of %s", "a", Textf("saved"))
	err := Errorf("failed: %w", errors.Join(inner, os.ErrNotExist))
	if got := err.Error(); got != "failed: a instead of saved\nfile does not exist" {
		t.Errorf("English %q", got)
	}
	if got := Localize(err, "test"); got != "Fehler: statt gespeichert nun a\nfile does not exist" {
		t.Errorf("translated %q", got)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Error("the cause is lost")
	}
	data, e := json.Marshal(TextOf(err))
	if e != nil {
		t.Fatal(e)
	}
	var back Text
	if e = json.Unmarshal(data, &back); e != nil {
		t.Fatal(e)
	}
	if back.In("test") != Localize(err, "test") || back.String() != err.Error() {
		t.Errorf("after JSON %q", back.In("test"))
	}
}

func TestTextJSON(t *testing.T) {
	var s struct {
		A Text `json:"a,omitzero"`
		B Text `json:"b,omitzero"`
	}
	if err := json.Unmarshal([]byte(`{"a":"100 % Text"}`), &s); err != nil || s.A.String() != "100 % Text" || !s.B.IsZero() {
		t.Errorf("%+v %v", s, err)
	}
	data, err := json.Marshal(s)
	if err != nil || string(data) != `{"a":"100 % Text"}` {
		t.Errorf("%s %v", data, err)
	}
	if (Text{}).Err() != nil || !TextOf(nil).IsZero() {
		t.Error("empty text is an error")
	}
}

func TestTextf(t *testing.T) {
	if got := Textf("%d%% of %q, %04o", 5, "x\n", 0o75).String(); got != fmt.Sprintf("%d%% of %q, %04o", 5, "x\n", 0o75) {
		t.Error(got)
	}
	if got := JoinText(", ", Textf("a"), Text{}, Plain("b %s")).String(); got != "a, b %s" {
		t.Error(got)
	}
	// Fewer arguments than verbs must not fail: the text may come from a
	// newer or damaged file.
	if got := Textf("%s and %s", "a").String(); got != "a and %s" {
		t.Error(got)
	}
}
