package compiler

import (
	"bytes"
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
