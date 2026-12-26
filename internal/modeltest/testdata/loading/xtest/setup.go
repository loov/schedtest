package xtest

import "github.com/loov/schedtest"

var done = make(chan struct{})

// CheckClosed should see the close in export_test.go only in xtest's own test binary.
func CheckClosed(s *schedtest.Scenario, want bool) {
	s.Go("check", func(*schedtest.Actor) {
		closed := false
		select {
		case <-done:
			closed = true
		default:
		}
		if closed != want {
			panic("wrong test initializer")
		}
	})
}
