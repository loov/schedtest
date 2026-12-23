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
