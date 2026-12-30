package schedtest

import (
	"errors"
	"os"
	"syscall"
)

func tryBuildLock(path string) (lock *os.File, busy bool) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, false
	}
	// A sharing mode of zero grants exclusive access until the handle closes.
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		const sharingViolation = syscall.Errno(32)
		return nil, errors.Is(err, sharingViolation)
	}
	return os.NewFile(uintptr(h), path), false
}
