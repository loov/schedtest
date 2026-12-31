package main

import (
	"os"
	"strings"
	"testing"
)

func TestReplayLocalPanicType(t *testing.T) {
	const source = `package localpanic
import ("os"; "testing"; "github.com/loov/schedtest"; "github.com/loov/schedtest/native")
type Global int
func first() any { type Code int; type alias = Code; return []alias{1} }
func second() any { type Code int; return []Code{1} }
func TestBoom(t *testing.T) {
 native.Check(t, func(s *schedtest.Scenario) {
  s.Go("panic",func(a *schedtest.Actor){
   switch os.Getenv("PAYLOAD") {
   case "assert": a.Fatal("x")
   case "panic": panic(schedtest.Violation("x"))
   case "first": panic(first())
   case "second": panic(second())
   default: panic(Global(1))
   }
  })
 },schedtest.Options{})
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
	t.Setenv("PAYLOAD", "assert")
	if err := run([]string{"explore", "-out=assert.json", "."}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	t.Setenv("PAYLOAD", "panic")
	for _, mode := range []string{"replay", "minimize"} {
		if err := run([]string{mode, "-out=", "assert.json"}); exitCode(err) != statusNotReproduced {
			t.Errorf("%s matched an assertion with a panic: %v", mode, err)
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

func TestReplayCompiledPanicType(t *testing.T) {
	const source = `package typed
import ("testing"; "github.com/loov/schedtest")
func TestBoom(t *testing.T) {
 schedtest.Run(t, check)
}
func check(t *testing.T) {
 schedtest.Check(t, func(s *schedtest.Scenario) {
  s.Go("panic",func(a *schedtest.Actor){
   // unwind
   panic(1)
  })
 },schedtest.Options{})
}`
	module(t, "typed", map[string]string{"panic_test.go": source})
	for _, unwind := range []bool{false, true} {
		text, path := source, "direct.json"
		if unwind {
			text = strings.Replace(text, "// unwind", "defer func(){panic(recover())}()", 1)
			path = "deferred.json"
		}
		write := func(src string) {
			t.Helper()
			if err := os.WriteFile("panic_test.go", []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
		}
		write(text)
		if err := run([]string{"explore", "-out=" + path, "."}); exitCode(err) != 1 {
			t.Fatal(err)
		}
		if err := run([]string{"replay", path}); exitCode(err) != 1 {
			t.Fatal(err)
		}
		write(strings.Replace(text, "panic(1)", `panic("1")`, 1))
		for _, mode := range []string{"replay", "minimize"} {
			if err := run([]string{mode, "-out=", path}); exitCode(err) != statusNotReproduced {
				t.Errorf("%s matched int and string for %s: %v", mode, path, err)
			}
		}
	}
}
