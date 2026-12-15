// Package indexed measures sparse writes to a large fixed array.
package indexed

import "github.com/loov/schedtest"

//go:generate go run ../../cmd/schedgen -in actors.go -out frames.go

//schedtest:scenario
func Writes(s *schedtest.Scenario) {
	var table [4097]int
	var marker string
	s.Group("write", 3, func(a *schedtest.Actor) {
		i := a.Choose("slot", 3)
		a.Step("update")
		table[i*2048]++
		a.Step("flag")
		marker = "done"
	})
	s.Invariant(func() bool { return marker == "" || table[0]+table[2048]+table[4096] > 0 })
}
