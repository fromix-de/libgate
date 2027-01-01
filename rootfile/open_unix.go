//go:build unix

package rootfile

import "syscall"

// Nonblock keeps the open of a FIFO from waiting for its other end.
const Nonblock = syscall.O_NONBLOCK

const noFollow = syscall.O_NOFOLLOW
