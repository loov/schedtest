package main

import (
	"slices"
	"testing"
)

func TestBinaryBuildFlags(t *testing.T) {
	for _, args := range [][]string{{"-tags=real", "-test.tags=fake", "-test.modfile=bad"}, {"-tags=real", "-args", "-test.tags=fake", "-test.race", "-test.overlay=bad"}} {
		if flags := buildFlags(args); !slices.Equal(flags, []string{"-tags=real"}) {
			t.Error(args, flags)
		}
	}
}

func TestHelpFlags(t *testing.T) {
	for _, args := range [][]string{{"-args", "-h"}, {"--args", "--help"}, {"-args", "-help=false"}, {"-h"}} {
		if err := checkFlags("explore", config{goTest: args}, nil); exitCode(err) != 2 {
			t.Errorf("%q: got %v, want refusal", args, err)
		}
	}
	for _, args := range [][]string{{"-args", "--", "-h"}, {"-run", "-help"}, {"-args", "-test.run", "--help"}} {
		if err := checkFlags("explore", config{goTest: args}, nil); err != nil {
			t.Errorf("%q: %v", args, err)
		}
	}
}

func TestJSONOverride(t *testing.T) {
	env := map[string]string{"json": "true"}
	if jsonOutput(env, []string{"-json", "--json=false"}) || !jsonOutput(env, []string{"-args", "-json=false"}) {
		t.Fatal("only go test flags should override GOFLAGS")
	}
}

// A custom boolean leaves the following word as the first positional
// argument, which stops the test binary from seeing later overrides.
func TestAmbiguousOverrides(t *testing.T) {
	for _, args := range [][]string{
		{"-args", "-test.count=0", "-custom", "value", "-test.count=1"},
		{"-test.list=.", "-custom", "value", "-test.list="},
		{"-args", "-test.count=0", "-custom", "-test.count=1"},
	} {
		if err := checkFlags("explore", config{goTest: args}, nil); exitCode(err) != 2 {
			t.Errorf("%q: %v", args, err)
		}
	}
	for _, args := range [][]string{
		{"-args", "-test.count=0", "-custom=value", "-test.count=1"},
		{"-args", "-custom", "value", "-test.count=1"},
		{"-args", "-test.count=0", "-test.v", "-test.count=1"},
	} {
		if err := checkFlags("explore", config{goTest: args}, nil); err != nil {
			t.Errorf("%q: %v", args, err)
		}
	}
}

func TestFuzzReplay(t *testing.T) {
	for _, mode := range []string{"explore", "replay", "minimize"} {
		for _, args := range [][]string{{"-fuzz=FuzzModel"}, {"-args", "-test.fuzz", "FuzzModel"}, nil} {
			var env map[string]string
			if args == nil {
				env = map[string]string{"fuzz": "FuzzModel"}
			}
			if err := checkFlags(mode, config{goTest: args}, env); (err != nil) != (mode != "explore") {
				t.Errorf("%s %q: %v", mode, args, err)
			}
		}
		if err := checkFlags(mode, config{goTest: []string{"-fuzz="}}, map[string]string{"fuzz": "FuzzModel"}); err != nil {
			t.Error(err)
		}
	}
}
