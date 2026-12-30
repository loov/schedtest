//go:build !darwin && !dragonfly && !freebsd && !illumos && !linux && !netbsd && !openbsd && !windows

package schedtest

import "os"

func tryBuildLock(path string) (lock *os.File, busy bool) { return nil, false }
