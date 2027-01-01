package webui

import "testing"

func TestSecretField(t *testing.T) {
	for name, want := range map[string]bool{"parent_password": true, "password": false, "parent_username": false} {
		if secretField(name) != want {
			t.Errorf("secretField(%q) = %v", name, !want)
		}
	}
}
