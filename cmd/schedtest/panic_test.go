package main

import (
	"os"
	"strings"
	"testing"
)

func TestReplayLocalPanicType(t *testing.T) {
	const source = `package localpanic
import ("os"; "testing"; st "github.com/loov/schedtest")
type Global int
func first() any { type Code int; type alias = Code; return []alias{1} }
func second() any { type Code int; return []Code{1} }
func TestBoom(t *testing.T) {
 st.Test(t, func(s *st.Scenario) {
  s.Go("panic",func(a *st.Actor){
   switch os.Getenv("PAYLOAD") {
   case "first": panic(first())
   case "second": panic(second())
   default: panic(Global(1))
   }
  })
 },st.Options{})
}`
	module(t, "localpanic", map[string]string{"panic_test.go": source})
	t.Setenv("PAYLOAD", "first")
	if err := run([]string{"explore", "-out=first.json", "."}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	if err := run([]string{"replay", "first.json"}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	t.Setenv("PAYLOAD", "second")
	for _, mode := range []string{"replay", "minimize"} {
		if err := run([]string{mode, "-out=", "first.json"}); exitCode(err) != statusNotReproduced {
			t.Errorf("%s matched distinct local types: %v", mode, err)
		}
	}
	// An unrelated rebuild must still match a package-level type.
	t.Setenv("PAYLOAD", "global")
	if err := run([]string{"explore", "-out=global.json", "."}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	if err := os.WriteFile("panic_test.go", []byte(strings.Replace(source, "second() any", "second() any /* changed */", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"replay", "global.json"}); exitCode(err) != 1 {
		t.Fatal(err)
	}
}
