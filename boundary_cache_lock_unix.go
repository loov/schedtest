//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package schedtest

import (
	"errors"
	"os"
	"syscall"
)

func tryBuildLock(path string) (lock *os.File, busy bool) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600) //nolint:forbidigo // Cache sidecar outside the source overlay.
	if err != nil {
		return nil, false
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return f, false
	}
	f.Close()
	return nil, errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EINTR)
}
