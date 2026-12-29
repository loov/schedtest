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
	for _, args := range [][]string{{"-args", "-h"}, {"--args", "--help"}, {"-args", "-help=false"}, {"-h"}, {"-?"}, {"--?"}} {
		if err := checkFlags("explore", config{goTest: args}, nil); exitCode(err) != 2 {
			t.Errorf("%q: got %v, want refusal", args, err)
		}
	}
	for _, args := range [][]string{{"-args", "-?"}, {"-?=value"}, {"-args", "--", "-h"}, {"-run", "-help"}, {"-args", "-test.run", "--help"}} {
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
		{"-args", "-custom", "--", "-test.count=0"},
		{"-custom", "-x", "-args", "--", "-test.count=0"},
		{"-args", "-custom", "-test.run", "-test.count=0"},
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
		{"-args", "-custom=--", "--", "-test.count=0"},
		{"-custom", "value", "--", "-test.count=0"},
		{"-custom", "-v", "--", "-test.count=0"},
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

func TestJSONCustomTerminator(t *testing.T) {
	defaults := map[string]string{"json": "true"}
	for _, tt := range []struct {
		env    map[string]string
		args   []string
		refuse bool
	}{
		{nil, []string{"-json", "-args", "-test.skip", "-test.v=true", "-test.count=0"}, true},
		{defaults, []string{"--args", "-test.skip", "-test.v=false", "-test.list=."}, true},
		{defaults, []string{"-args", "-test.skip", "-test.v=true", "-test.count=1"}, false},
		{nil, []string{"-json", "-args", "-test.count=0", "-test.run", "-test.v=true", "-test.count=1"}, true},
		{nil, []string{"-json", "-args", "-custom", "-test.v=true", "--", "-test.count=0"}, true},
		{defaults, []string{"--args", "-custom", "-test.v=true", "-test.v=false", "--", "-test.list=."}, true},
		{defaults, []string{"-custom", "--", "-test.count=0", "-test.run", "-test.v=true", "-test.count=1"}, true},
		{defaults, []string{"-json=false", "-args", "-custom", "-test.v=true", "--", "-test.count=0"}, false},
		{defaults, []string{"-args", "-custom", "--test.v=true", "--", "-test.count=0"}, false},
		{defaults, []string{"-args", "-custom", "-test.v", "--", "-test.count=0"}, false},
		{defaults, []string{"-run", "-test.v=true", "-count=1"}, false},
		{nil, []string{"-json", "-custom", "-v", "--", "-test.count=0"}, true},
		{nil, []string{"-custom", "-test.v=true", "-json", "--", "-test.list=."}, true},
		{defaults, []string{"-custom", "-v", "--", "-test.count=0"}, true},
		{defaults, []string{"-json=false", "-custom", "-v", "--", "-test.count=0"}, false},
		{defaults, []string{"-custom=x", "-v", "--", "-test.count=0"}, false},
	} {
		if err := checkFlags("explore", config{goTest: tt.args}, tt.env); (exitCode(err) == 2) != tt.refuse {
			t.Errorf("%q: %v, want refusal %t", tt.args, err, tt.refuse)
		}
	}
}

// The test binary accepts -test.fuzzworker even though go test does not
// list a -fuzzworker flag. It skips all ordinary tests when set.
func TestFuzzWorker(t *testing.T) {
	for _, args := range [][]string{
		{"-test.fuzzworker"},
		{"--test.fuzzworker=1"},
		{"-args", "-test.fuzzworker=true"},
		{"-test.fuzzworker", "-args", "-custom", "x", "-test.fuzzworker=false"},
	} {
		if err := checkFlags("explore", config{goTest: args}, nil); exitCode(err) != 2 {
			t.Errorf("%q: got %v, want refusal", args, err)
		}
	}
	for _, args := range [][]string{
		{"-test.fuzzworker=false"},
		{"-test.fuzzworker", "-args", "-test.fuzzworker=false"},
		{"-args", "-fuzzworker"},
		{"-args", "--", "-test.fuzzworker"},
		{"-args", "-test.run", "-test.fuzzworker"},
	} {
		if err := checkFlags("explore", config{goTest: args}, nil); err != nil {
			t.Errorf("%q: %v", args, err)
		}
	}
}

func TestCompiledOnlyOverlay(t *testing.T) {
	const tag = "schedtest_compiledonly"
	for _, tc := range []struct {
		env  string
		args []string
		want bool
	}{
		{"", nil, true},
		{tag, nil, false},
		{"other", []string{"-tags", "more," + tag}, false},
		{tag, []string{"-tags="}, true},
		{tag, []string{"-tags=other", "-args", "-tags=" + tag}, true},
		{"", []string{"-tags=" + tag, "--tags=other"}, true},
		{"", []string{"-tags=" + tag + "extra"}, true},
		{"", []string{"-run", "-tags=" + tag}, true},
	} {
		c := config{overlay: true, goTest: tc.args}
		if err := c.selectOverlay(map[string]string{"tags": tc.env}); err != nil || c.overlay != tc.want {
			t.Errorf("tags %q args %q: overlay %v error %v", tc.env, tc.args, c.overlay, err)
		}
	}
	for _, c := range []config{{overlay: true, overlayExplicit: true}, {compiled: true, overlay: true}} {
		if err := c.selectOverlay(map[string]string{"tags": tag}); exitCode(err) != 2 {
			t.Errorf("%+v: %v", c, err)
		}
	}
}
