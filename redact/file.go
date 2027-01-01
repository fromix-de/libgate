package redact

import (
	"crypto/sha256"
	"encoding/hex"
)

// File is a configuration file with its secrets hidden.
type File struct {
	Path    string `json:"path"`
	Owner   string `json:"owner,omitempty"` // owner and group
	Mode    string `json:"mode,omitempty"`
	Content string `json:"content,omitempty"`
	// SHA256 is the checksum of the file on the system. It is empty when a
	// secret was hidden: the checksum of the original would allow guessing
	// a weak secret.
	SHA256   string `json:"sha256,omitempty"`
	Redacted bool   `json:"redacted,omitempty"`
	Error    string `json:"error,omitempty"`
}

// NewFile returns a file with its secrets hidden.
func NewFile(path, owner, mode string, content []byte) File {
	f := File{Path: path, Owner: owner, Mode: mode, Content: Text(string(content))}
	if f.Redacted = f.Content != string(content); !f.Redacted {
		sum := sha256.Sum256(content)
		f.SHA256 = hex.EncodeToString(sum[:])
	}
	return f
}
