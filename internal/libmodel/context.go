//lint:file-ignore U1000 The compiler looks up these closures by name.

package libmodel

import "context"

// The model represents a cancel function by its context. These wrap one
// in an ordinary closure when a program converts it to a plain function
// type, as errgroup does.

func cancelClosure(cancel context.CancelFunc) func() { return func() { cancel() } }

func causeClosure(cancel context.CancelCauseFunc) func(error) {
	return func(err error) { cancel(err) }
}
