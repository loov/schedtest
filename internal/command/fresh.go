package command

import (
	"reflect"
	"runtime"
)

// SearchFresh scopes replay suppression to the current call chain.
// A minimizer cannot pass options through a user-supplied callback.
//
//go:noinline
func SearchFresh(run func() error) error { return run() }

// Fresh reports whether a search was called by SearchFresh.
func Fresh() bool {
	entry := reflect.ValueOf(SearchFresh).Pointer()
	var pcs [32]uintptr
	for skip := 2; ; skip += len(pcs) {
		n := runtime.Callers(skip, pcs[:])
		frames := runtime.CallersFrames(pcs[:n])
		for {
			frame, more := frames.Next()
			if frame.Entry == entry {
				return true
			}
			if !more {
				break
			}
		}
		if n < len(pcs) {
			return false
		}
	}
}
