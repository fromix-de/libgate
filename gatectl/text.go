package gatectl

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Text is a message of gatectl. gatectl writes English on the console and to
// the system log; a product shows the message in the language of the user.
// The English format is the key of the translation (messages.<language>.json),
// as in gettext, so that the source of gatectl stays readable. Arguments are
// sent as text; an argument may be a message itself.
//
// In JSON a text without translation, such as the output of a program, is a
// plain string.
type Text struct {
	plain  string
	format string
	args   []Text
	list   []Text // several texts, joined by sep
	sep    string
}

type wireText struct {
	Format string `json:"m,omitempty"`
	Args   []Text `json:"a,omitempty"`
	List   []Text `json:"list,omitempty"`
	Sep    string `json:"sep,omitempty"`
}

// verb matches one verb of a format, with an optional argument index.
var verb = regexp.MustCompile(`%(?:\[([0-9]+)\])?([-+# 0]*[0-9]*(?:\.[0-9]+)?)([a-zA-Z%])`)

// Plain returns a text that is not translated.
func Plain(s string) Text { return Text{plain: s} }

// Textf returns a message. The verbs are those of package fmt; %w is
// written like %v. An index such as %[2]s is only needed in translations.
func Textf(format string, args ...any) Text {
	t := Text{format: format}
	i := 0
	for _, m := range verb.FindAllStringSubmatch(format, -1) {
		if m[3] == "%" {
			continue
		}
		if i < len(args) {
			t.args = append(t.args, argument("%"+m[2]+m[3], args[i]))
		}
		i++
	}
	return t
}

func argument(verb string, arg any) Text {
	switch a := arg.(type) {
	case Text:
		return a
	case error:
		return TextOf(a)
	}
	return Plain(fmt.Sprintf(verb, arg))
}

// JoinText returns several texts as one, separated by sep. Empty texts are
// left out.
func JoinText(sep string, list ...Text) Text {
	var kept []Text
	for _, t := range list {
		if !t.IsZero() {
			kept = append(kept, t)
		}
	}
	switch len(kept) {
	case 0:
		return Text{}
	case 1:
		return kept[0]
	}
	return Text{list: kept, sep: sep}
}

// IsZero reports whether the text is empty; encoding/json asks it for
// omitzero.
func (t Text) IsZero() bool { return t.plain == "" && t.format == "" && len(t.list) == 0 }

// String returns the English text.
func (t Text) String() string { return t.In("en") }

// In returns the text in a language. Without a translation it is English.
func (t Text) In(language string) string {
	if len(t.list) > 0 {
		parts := make([]string, len(t.list))
		for i, p := range t.list {
			parts[i] = p.In(language)
		}
		return strings.Join(parts, t.sep)
	}
	if t.format == "" {
		return t.plain
	}
	format := t.format
	if s, ok := messages[language][format]; ok {
		format = s
	}
	next := 0
	return verb.ReplaceAllStringFunc(format, func(v string) string {
		m := verb.FindStringSubmatch(v)
		if m[3] == "%" {
			return "%"
		}
		i := next
		if m[1] != "" {
			i, _ = strconv.Atoi(m[1])
			i--
		}
		next = i + 1
		if i < 0 || i >= len(t.args) {
			return v
		}
		return t.args[i].In(language)
	})
}

// MarshalJSON writes a plain text as a string.
func (t Text) MarshalJSON() ([]byte, error) {
	if t.format == "" && len(t.list) == 0 {
		return json.Marshal(t.plain)
	}
	return json.Marshal(wireText{Format: t.format, Args: t.args, List: t.list, Sep: t.sep})
}

// UnmarshalJSON reads what MarshalJSON writes.
func (t *Text) UnmarshalJSON(data []byte) error {
	*t = Text{}
	if len(data) > 0 && data[0] == '"' {
		return json.Unmarshal(data, &t.plain)
	}
	var w wireText
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	*t = Text{format: w.Format, args: w.Args, list: w.List, sep: w.Sep}
	return nil
}

// textError is an error with a translatable message.
type textError struct {
	Text
	causes []error
}

func (e *textError) Error() string   { return e.String() }
func (e *textError) Unwrap() []error { return e.causes }

// Errorf is fmt.Errorf with a translatable message.
func Errorf(format string, args ...any) error {
	e := &textError{Text: Textf(format, args...)}
	for _, a := range args {
		if err, ok := a.(error); ok {
			e.causes = append(e.causes, err)
		}
	}
	return e
}

// Err returns the text as an error, nil if it is empty.
func (t Text) Err() error {
	if t.IsZero() {
		return nil
	}
	return &textError{Text: t}
}

// TextOf returns the message of an error. The parts of errors.Join follow
// each other line by line.
func TextOf(err error) Text {
	if err == nil {
		return Text{}
	}
	var e *textError
	if errors.As(err, &e) && error(e) == err {
		return e.Text
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok && strings.HasPrefix(fmt.Sprintf("%T", err), "*errors.") {
		var list []Text
		for _, part := range joined.Unwrap() {
			list = append(list, TextOf(part))
		}
		return JoinText("\n", list...)
	}
	return Plain(err.Error())
}

// Localize returns the message of an error in a language.
func Localize(err error, language string) string { return TextOf(err).In(language) }

//go:embed messages.*.json
var messageFiles embed.FS

// messages holds the translations by language and English format.
var messages = func() map[string]map[string]string {
	all := map[string]map[string]string{}
	entries, err := messageFiles.ReadDir(".")
	if err != nil {
		panic(err)
	}
	for _, e := range entries {
		data, err := messageFiles.ReadFile(e.Name())
		if err != nil {
			panic(err)
		}
		m := map[string]string{}
		if err = json.Unmarshal(data, &m); err != nil {
			panic(fmt.Sprintf("%s: %v", e.Name(), err))
		}
		language := strings.TrimPrefix(strings.TrimSuffix(path.Base(e.Name()), ".json"), "messages.")
		all[language] = m
	}
	return all
}()

// Messages returns the translations of a language by English format, for
// the test that checks them against the source of gatectl.
func Messages(language string) map[string]string { return messages[language] }

// Verbs returns the verbs of a format in order of their arguments, for the
// same test.
func Verbs(format string) []string {
	var out []string
	next := 0
	for _, m := range verb.FindAllStringSubmatch(format, -1) {
		if m[3] == "%" {
			continue
		}
		if m[1] != "" {
			next, _ = strconv.Atoi(m[1])
			next--
		}
		for len(out) <= next {
			out = append(out, "")
		}
		out[next] = m[2] + m[3]
		next++
	}
	return out
}
