package preset

import (
	"embed"
	"strings"
	"testing"
	_ "unsafe" // for go:linkname

	"loading/preset/dep"

	"github.com/loov/schedtest"
)

//go:embed motd.txt

// The blank line above does not end the directive.
var text string

var (
	plain string
	//go:embed motd.txt
	//go:embed *.go
	files embed.FS
	//go:embed motd.txt
	data []byte
	last string
)

//go:linkname other loading/preset/dep.Motd
var other string

//go:linkname alias loading/preset/dep.Counter
var alias int

// version and built can be set with -ldflags=-X.
var (
	version = "dev"
	built   string
)

// length has a contract, so the loader rewrites this file.
//
//schedtest:requires n >= 0
func length(n int) int { return n }

// TestPreset checks that the model rejects a variable that starts with a
// value from outside the Go source, instead of starting it empty.
func TestPreset(t *testing.T) {
	alias = 3
	if dep.Counter != 3 {
		t.Fatal("linkname target did not change")
	}
	entries, err := files.ReadDir(".")
	if err != nil || len(entries) < 2 || text == "" || len(data) == 0 || dep.Motd == "" || other == "" {
		t.Fatal("the variables are empty")
	}
	const directive = "a go:embed or go:linkname directive sets it"
	linked := ""
	if version != "dev" || built != "" || dep.Version != "dev" || dep.Unset != "" {
		if version == "dev" || built == "" || dep.Version == "dev" || dep.Unset == "" {
			t.Fatal("run with all variables set or none")
		}
		linked = "-ldflags=-X sets it"
	}
	for _, tt := range []struct {
		name, want string
		setup      func(*schedtest.Scenario)
	}{
		{"text", directive, func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = length(len(text)) }) }},
		{"text", directive, func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { text += "x" }) }},
		{"files", directive, func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = files == embed.FS{} }) }},
		{"data", directive, func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(data) }) }},
		{"other", directive, func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(other) }) }},
		{"dep.Counter", directive, func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = dep.Counter }) }},
		{"alias", directive, func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = alias }) }},
		{"dep.Motd", directive, func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(dep.Motd) }) }},
		{"plain", "", func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(plain) }) }},
		{"last", "", func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(last) }) }},
		{"version", linked, func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(version) }) }},
		{"built", linked, func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { built += "x" }) }},
		{"dep.Version", linked, func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(dep.Version) }) }},
		{"dep.Unset", linked, func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) { _ = len(dep.Unset) }) }},
	} {
		_, err := schedtest.Compile(tt.setup)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.name+", "+tt.want)) {
			t.Errorf("%s: got %v, want %q", tt.name, err, tt.want)
		}
	}
}
