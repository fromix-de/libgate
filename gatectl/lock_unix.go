//go:build unix

package gatectl

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// LockDir locks a directory whose files a product and gatectl both write,
// against the other one. It waits at most limit. The directory may belong to
// the unprivileged product, so gatectl must not depend on getting the lock.
func LockDir(dir string, limit time.Duration) (func(), error) {
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(limit); ; time.Sleep(100 * time.Millisecond) {
		if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) || time.Now().After(end) {
			f.Close()
			return nil, fmt.Errorf("lock %s: %w", dir, err)
		}
	}
}
