// Package counter keeps a local value across a call that can pause.
package counter

import "github.com/loov/schedtest"

//go:generate go run ../../cmd/schedgen -in actors.go -out frames.go

type Counter struct{ Count, Writes int }

//schedtest:actor
func Increment(a *schedtest.Actor, w *Counter) {
	if !a.Step("read") {
		return
	}
	old := w.Count
	pause(a, w)
	if !a.Step("write") {
		return
	}
	w.Count = old + 1
	w.Writes++
}

func pause(a *schedtest.Actor, w *Counter) {
	if !a.Step("pause") {
		return
	}
}

//schedtest:actor
func Pick(a *schedtest.Actor, w *Counter) {
	n := a.Choose("reserve", 2)
	if n < 0 {
		return
	}
	pause(a, w)
	w.Count = n
}
