//go:build openbsd

package sandbox

import (
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

// Apply unveils exactly paths, locks the unveil list and pledges promises.
// Programs started via exec (doas) are not restricted by these promises.
func Apply(paths []Path, promises string) error {
	// Go reads /etc/localtime when the local time zone is used for the first
	// time. Inside the sandbox this fails, and UTC would apply.
	_ = time.Local.String()
	for _, path := range paths {
		if err := unix.Unveil(path.Path, path.Permissions); err != nil {
			return fmt.Errorf("unveil %s: %w", path.Path, err)
		}
	}
	if err := unix.UnveilBlock(); err != nil {
		return fmt.Errorf("lock unveil: %w", err)
	}
	if err := unix.PledgePromises(promises); err != nil {
		return fmt.Errorf("pledge: %w", err)
	}
	return nil
}

// Supported reports whether Apply restricts the process.
func Supported() bool { return true }
