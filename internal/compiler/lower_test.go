package compiler

import (
	"bytes"
	"strings"
	"testing"
)

// TestFoldedConstants checks that constant expressions reach the generated
// code as their folded value, so float constants keep Go's exact arithmetic.
func TestFoldedConstants(t *testing.T) {
	code, err := compile("actor.go", []byte(`package demo
 import "github.com/loov/schedtest"
 const quarter = 0.25
 type World struct{ Count int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("start")
 w.Count = int(quarter*4)
 }
 `))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(code, []byte("w.Count = int(1)")) {
		t.Fatal(string(code))
	}
}

// TestUserUnlockMethod checks that a user method named like a mutex
// operation is not lowered as one.
func TestUserUnlockMethod(t *testing.T) {
	_, err := compile("actor.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type Flag struct{ N int }
 func (f *Flag) Unlock() { f.N++ }
 type World struct{ F Flag; Seen int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("bump")
 w.F.Unlock()
 }
 `))
	if err == nil || !strings.Contains(err.Error(), "unsupported call") {
		t.Fatal(err)
	}
}
