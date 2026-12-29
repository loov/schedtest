package command

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestBuildFlagEnviron(t *testing.T) {
	previous := os.Args
	t.Cleanup(func() { os.Args = previous })
	r := Request{Reports: "work/reports", Profiles: "work/cpu", Flags: []string{"-modfile=one\ntwo.mod", "-tags=debug", "-overlay=raw\xff", `-pkgdir=dir\n`}}
	r.Linker = []LinkFlag{{Pattern: "example.com/...", Names: []string{"example.com/v.Version"}}, {Pattern: "other"}}
	os.Args = []string{"example.test", r.Marker()}
	for _, s := range r.Environ(nil) {
		key, value, _ := strings.Cut(s, "=")
		t.Setenv(key, value)
	}
	if got := take(); got.Profiles != r.Profiles || !slices.Equal(got.Flags, r.Flags) || !reflect.DeepEqual(got.Linker, r.Linker) {
		t.Fatalf("got %+v, want %+v", got, r)
	}
	if os.Getenv(profilesEnv) != "" {
		t.Fatal("child profile path leaked into the test environment")
	}
	if os.Getenv(linkerEnv) != "" {
		t.Fatal("linker flags leaked into the test environment")
	}
}

// TestFuzzing checks the spellings of -test.fuzz that the flag package
// accepts.
func TestFuzzing(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"test.fuzz=FuzzX"}, false},
		{[]string{"---test.fuzz=FuzzX"}, false},
		{[]string{"--", "-test.fuzz=FuzzX"}, false},
		{[]string{"file", "-test.fuzz=FuzzX"}, false},
		{[]string{"-test.run", "-test.fuzz=FuzzX"}, false},
		{[]string{"-test.run", "X", "-test.fuzz=FuzzX"}, true},
		{[]string{"-custom", "value", "-test.fuzz=FuzzX"}, true},
		{[]string{"--test.custom", "value", "-test.fuzz=FuzzX"}, true},
		{[]string{"-custom=foo", "file", "-test.fuzz=FuzzX"}, false},
		{[]string{"-custom", "--", "-test.fuzz=FuzzX"}, false},
		{[]string{"-test.v", "file", "-test.fuzz=FuzzX"}, false},
		{[]string{"-custom", "-test.fuzz=FuzzX"}, true},
		{[]string{"-test.fuzz=FuzzX"}, true},
		{[]string{"--test.fuzz=FuzzX"}, true},
		{[]string{"-test.v", "-test.fuzz", "FuzzX"}, true},
		{[]string{"-test.fuzz="}, false},
		{[]string{"-test.fuzz", "", "-test.v"}, false},
		{[]string{"-test.fuzz=FuzzX", "-test.fuzz="}, false},
		{[]string{"-test.fuzztime=1s"}, false},
		{[]string{"-test.run=FuzzX"}, false},
	} {
		if got := fuzzing(tt.args); got != tt.want {
			t.Errorf("%q: got %v", tt.args, got)
		}
	}
}
