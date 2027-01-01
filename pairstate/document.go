// Package pairstate describes the product state two paired nodes share and
// hands it over between the product service and gatectl.
//
// The product stays the only source of its state: a Document is a complete
// copy for the transfer. Documents form a chain. Every document names its
// predecessors, so two nodes can tell which of them has the newer state and
// recognise changes made on both sides.
package pairstate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
)

// Schema is the version of the document layout.
const Schema = 1

// MaxBytes limits an encoded document.
const MaxBytes = 32 << 20

// maxAncestors limits the chain in a document. Nodes that are further apart
// are reported as a conflict, which an administrator resolves.
const maxAncestors = 500

// ErrInvalid is returned for a damaged or incomplete document.
var ErrInvalid = errors.New("invalid state document")

// Document is the shared state of a product.
type Document struct {
	Schema  int    `json:"schema"`
	Product string `json:"product"`
	// Version is the product version of the node that wrote the document.
	// It is not part of the checksum: an update alone is not a new state.
	Version string `json:"version"`
	// Checksum identifies the state: SHA-256 over the checksum of the
	// predecessor and the content.
	Checksum string `json:"checksum"`
	// Ancestors are the checksums of the earlier states, newest first.
	Ancestors []string `json:"ancestors"`
	// Content belongs to the product. It may contain password hashes and
	// passwords, but no private keys.
	Content json.RawMessage `json:"content"`
}

// next returns the document that follows d with other content. The zero
// Document has no predecessor.
func (d Document) next(product, version string, content json.RawMessage) Document {
	var ancestors []string
	if d.Checksum != "" {
		ancestors = append([]string{d.Checksum}, d.Ancestors...)
		ancestors = ancestors[:min(len(ancestors), maxAncestors)]
	}
	result := Document{Schema: Schema, Product: product, Version: version, Ancestors: ancestors, Content: content}
	result.Checksum = result.sum()
	return result
}

func (d Document) sum() string {
	previous := ""
	if len(d.Ancestors) > 0 {
		previous = d.Ancestors[0]
	}
	hash := sha256.New()
	hash.Write([]byte(previous + "\n"))
	hash.Write(d.Content)
	return hex.EncodeToString(hash.Sum(nil))
}

// Encode returns the document as JSON.
func (d Document) Encode() ([]byte, error) {
	data, err := json.Marshal(d)
	if err != nil {
		return nil, fmt.Errorf("encode state document: %w", err)
	}
	if len(data) > MaxBytes {
		return nil, fmt.Errorf("state document is larger than %d bytes", MaxBytes)
	}
	return data, nil
}

// Decode reads a document and checks that it is complete and undamaged.
func Decode(data []byte) (Document, error) {
	var d Document
	if err := decodeStrict(data, &d); err != nil {
		return Document{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return d, d.check()
}

func (d Document) check() error {
	switch {
	case d.Schema != Schema:
		return fmt.Errorf("%w: schema %d, expected %d", ErrInvalid, d.Schema, Schema)
	case len(d.Ancestors) > maxAncestors:
		return fmt.Errorf("%w: too many ancestors", ErrInvalid)
	case len(d.Content) == 0:
		return fmt.Errorf("%w: no content", ErrInvalid)
	case d.Checksum != d.sum():
		return fmt.Errorf("%w: checksum does not match", ErrInvalid)
	}
	for _, ancestor := range d.Ancestors {
		if sum, err := hex.DecodeString(ancestor); err != nil || len(sum) != sha256.Size {
			return fmt.Errorf("%w: malformed ancestor", ErrInvalid)
		}
	}
	return nil
}

// decodeStrict decodes exactly one JSON value without unknown fields.
func decodeStrict(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data")
	}
	return nil
}

// Relation says how the state of the partner relates to the local one.
type Relation string

// Relations.
const (
	Same         Relation = "same"
	LocalNewer   Relation = "local-newer"
	PartnerNewer Relation = "partner-newer"
	// Conflict: both sides changed their state, or they never had a common
	// one. Neither may overwrite the other without a decision.
	Conflict Relation = "conflict"
)

// Head names a document without carrying its content.
type Head struct {
	Product   string   `json:"product"`
	Version   string   `json:"version"`
	Checksum  string   `json:"checksum"`
	Ancestors []string `json:"ancestors"`
	Content   string   `json:"content"` // SHA-256 of the content
}

// Head returns the head of the document.
func (d Document) Head() Head {
	sum := sha256.Sum256(d.Content)
	return Head{Product: d.Product, Version: d.Version, Checksum: d.Checksum, Ancestors: d.Ancestors, Content: hex.EncodeToString(sum[:])}
}

// Compare returns the relation of the documents with these heads. Both nodes
// come to the same result, whichever of them asks.
func Compare(local, partner Head) Relation {
	switch {
	case local.Checksum == partner.Checksum:
		return Same
	case slices.Contains(partner.Ancestors, local.Checksum):
		return PartnerNewer
	case slices.Contains(local.Ancestors, partner.Checksum):
		return LocalNewer
	case local.Content != partner.Content:
		return Conflict
	case local.Checksum < partner.Checksum:
		// Equal content reached on different ways: one chain is continued.
		return PartnerNewer
	default:
		return LocalNewer
	}
}
