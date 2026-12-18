package compiler

import (
	"bytes"
	"testing"
)

// TestReplayCacheNamedTypes checks that the replay digest cache looks at the
// field's type rather than its spelling.
func TestReplayCacheNamedTypes(t *testing.T) {
	code, err := compile("actors.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type Name string
 type World struct{ Text Name }
 //schedtest:actor
 func Rename(a *schedtest.Actor, w *World){
 a.Step("write")
 w.Text = "x"
 }
 //schedtest:scenario Pair Rename*2
 `))
	if err != nil || !bytes.Contains(code, []byte("part0.Invalidate()")) {
		t.Fatal(err, string(code))
	}
}
