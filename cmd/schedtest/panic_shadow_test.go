package main

import "testing"

// The command must check the package built with the selected tags,
// including types that only a test file declares.
func TestReplayTaggedPanicType(t *testing.T) {
	module(t, "shadow", map[string]string{
		"code.go": `package shadow
type Code int
type Box[T any] int`,
		"local_test.go": `//go:build shadow

package shadow
import ("os";"testing";"github.com/loov/schedtest"; "github.com/loov/schedtest/native")
func one() any { type Code int; return Box[Code](1) }
func two() any { type Code int; return Box[Code](1) }
func TestBoom(t *testing.T) {
 native.Check(t, func(s *schedtest.Scenario) {
  s.Go("panic",func(a *schedtest.Actor){
   switch os.Getenv("PAYLOAD") {
   case "one": panic(one())
   case "two": panic(two())
   case "global": panic(Code(1))
   default: type Code int;panic(Code(1))
   }
  })
 },schedtest.Options{})
}`,
	})
	for _, pair := range [][2]string{{"global", "local"}, {"one", "two"}} {
		path := pair[0] + ".json"
		t.Setenv("PAYLOAD", pair[0])
		if err := run([]string{"explore", "-out=" + path, ".", "--", "-tags=shadow"}); exitCode(err) != 1 {
			t.Fatal(err)
		}
		replay := []string{"replay", path, "--", "-tags=shadow"}
		if err := run(replay); exitCode(err) != 1 {
			t.Fatal(err)
		}
		t.Setenv("PAYLOAD", pair[1])
		if err := run(replay); exitCode(err) != statusNotReproduced {
			t.Errorf("%s matched %s: %v", pair[0], pair[1], err)
		}
	}
}
