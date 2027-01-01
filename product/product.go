// Package product describes the identity of a product built on the core.
package product

// Info names a product. Both values are fixed at build time; the name shown
// in the web interface can be changed in config.yaml.
type Info struct {
	// Name is the product name, for example "patchGate".
	Name string
	// Service is the name of the service in lower case letters. It starts
	// the names of backups and downloads and is the default sender of
	// e-mails.
	Service string
}
