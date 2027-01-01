package gatectl

import (
	"regexp"
	"strings"
)

// Names and addresses that the web interface and gatectl both check.

// importName is the name of a file in ImportDir.
var importName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)

// ValidImport reports whether a file may have this name in ImportDir.
func ValidImport(name string) bool { return importName.MatchString(name) }

var backupName = regexp.MustCompile(`^(gateos-[a-z0-9-]{1,63}-)[0-9]{8}-[0-9]{6}\.gbk$`)

// BackupOf returns the part of the name of a backup that stands for its
// system, "" for any other name.
func BackupOf(name string) string {
	if m := backupName.FindStringSubmatch(name); m != nil {
		return m[1]
	}
	return ""
}

var sourceURL = regexp.MustCompile(`^https?://[A-Za-z0-9.-]+(:[0-9]{1,5})?(/[A-Za-z0-9._~%/+-]*)?$`)

// SourceURL checks the address of the release directory of a product: http or
// https, no user name, query or characters a shell would interpret. The
// signature of a release is checked anyway; the address only says where to
// look.
func SourceURL(text string) (address string, ok bool) {
	text = strings.TrimRight(strings.TrimSpace(text), "/")
	if len(text) > 512 || !sourceURL.MatchString(text) {
		return "", false
	}
	return text, true
}
