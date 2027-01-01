package webui

import (
	"net/url"
	"testing"
)

// Several secrets of one login belong to the user of their common prefix.
func TestSameLoginOfSeveralSecrets(t *testing.T) {
	old, form := url.Values{"snmp_user": {"a"}}, url.Values{"snmp_user": {"b"}}
	if sameLogin("snmp_auth_password", old, form) || !sameLogin("snmp_auth_password", old, old) || !sameLogin("community_password", old, form) {
		t.Error("secrets are not tied to their user")
	}
}
