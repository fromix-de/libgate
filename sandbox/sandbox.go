// Package sandbox restricts the running process with OpenBSD's unveil(2) and
// pledge(2). On other operating systems Apply is a no-op so that development
// and tests work unchanged.
package sandbox

// Path is a file system path the process may access after sandboxing.
// Permissions use unveil(2) letters: r, w, x and c.
type Path struct {
	Path        string
	Permissions string
}
