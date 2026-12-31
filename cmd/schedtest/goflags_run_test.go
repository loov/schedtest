package main

import (
	"os"
	"strings"
	"testing"
)

// TestGoFlagsRun checks which tests run when GOFLAGS has a pattern. The
// command passes its own -run flags to go test, which override that one.
func TestGoFlagsRun(t *testing.T) {
	fixtureModule(t, "pattern")
	for _, tt := range []struct {
		env  string
		args []string
		want string
	}{
		{"", nil, "TestA TestB TestC "},
		{"-run=TestB", nil, "TestB "},
		{"--test.run=TestB", nil, "TestB "},
		{"'-run=TestA|TestB'", nil, "TestA TestB "},
		{"-run=TestA -run=TestB", nil, "TestB "},
		{"-run=TestB -run=", nil, "TestA TestB TestC "},
		// The command line overrides GOFLAGS, as in the go command.
		{"-run=TestB", []string{"-run="}, "TestA TestB TestC "},
		{"-run=TestB", []string{"-run=TestA"}, "TestA "},
		{"-run=TestB", []string{".", "--", "-run=TestC"}, "TestC "},
		{"-run=TestB", []string{".", "--", "-run="}, "TestA TestB TestC "},
	} {
		os.Remove("ran")
		t.Setenv("GOFLAGS", strings.TrimSpace("-mod=mod "+tt.env))
		if err := run(append([]string{"explore"}, tt.args...)); err != nil {
			t.Errorf("GOFLAGS=%s %q: %v", tt.env, tt.args, err)
		}
		if got, err := os.ReadFile("ran"); err != nil || string(got) != tt.want {
			t.Errorf("GOFLAGS=%s %q ran %q, want %q (%v)", tt.env, tt.args, got, tt.want, err)
		}
	}
}
