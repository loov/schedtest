package rowbuffer

import "github.com/loov/schedtest"

// transferSSA exercises the same readers and writers as Transfer through
// their original methods, without relying on the generated API.
func transferSSA(s *schedtest.Scenario) {
	b := NewBuffer()
	s.Group("writer", 2, func(*schedtest.Actor) { b.Write() })
	s.Group("reader", 2, func(*schedtest.Actor) { b.Read() })
}
