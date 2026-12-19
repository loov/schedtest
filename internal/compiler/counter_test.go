//go:build go1.28

package compiler

import "testing"

// TestCounterSchedules checks that a generated sync.Counter keeps every
// Add, unlike a plain field updated in two steps.
func TestCounterSchedules(t *testing.T) {
	if testing.Short() {
		t.Skip("needs go test and the module cache")
	}
	runProbeVersion(t, "1.28", `package probe
 import ("sync"; "github.com/loov/schedtest")
 type World struct{ hits sync.Counter[int64]; Done int }
 //schedtest:actor
 func Hit(a *schedtest.Actor,w *World){
 w.hits.Add(2)
 a.Step("done")
 w.Done++
 }
 //schedtest:scenario Hits Hit*2
 `, `package probe
import ("errors";"testing";"github.com/loov/schedtest")
func TestHits(t *testing.T){
 m:=newHits()
 m.Check=func(s hitsState)error{
 if s.World.Done == 2 && s.World.hits.Value() != 4 { return errors.New("lost add") }
 return nil
 }
 if _, err := m.Explore(schedtest.Options{}); err != nil { t.Fatal(err) }
}
`)
}
