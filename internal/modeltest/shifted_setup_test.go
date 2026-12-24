package modeltest

import (
	"os"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

var adjacentSetup = func(s *schedtest.Scenario) { s.Go("wrong", func(*schedtest.Actor) {}) }

func namedSetup(s *schedtest.Scenario) { s.Go("named", func(*schedtest.Actor) {}) }

func firstSetup() func(*schedtest.Scenario) {
	return func(s *schedtest.Scenario) { s.Go("wrong", func(*schedtest.Actor) {}) }
}
func secondSetup() func(*schedtest.Scenario) {
	return func(s *schedtest.Scenario) { s.Go("right", func(*schedtest.Actor) {}) }
}

type firstOwner struct{}
type secondOwner struct{}
type embeddedOwner struct{ secondOwner }

func (firstOwner) setup() func(*schedtest.Scenario) {
	return func(s *schedtest.Scenario) { s.Go("wrong", func(*schedtest.Actor) {}) }
}
func (secondOwner) setup() func(*schedtest.Scenario) {
	return func(s *schedtest.Scenario) { s.Go("right", func(*schedtest.Actor) {}) }
}

func TestShiftedSetup(t *testing.T) {
	other := func(s *schedtest.Scenario) { s.Go("wrong", func(*schedtest.Actor) {}) }
	inline := func(s *schedtest.Scenario) { s.Go("inline", func(*schedtest.Actor) {}) }
	_, _ = adjacentSetup, other
	const path = "shifted_setup_test.go"
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		setup  func(*schedtest.Scenario)
		before string
		lines  int
	}{
		{namedSetup, "var adjacentSetup", 2},
		{inline, "other :=", 1},
		{secondSetup(), "func firstSetup", 3},
		{secondOwner{}.setup(), "func (firstOwner)", 3},
	} {
		cfg := schedtest.ModelConfig{Overlay: map[string][]byte{path: src}}
		if _, err := cfg.Compile(tt.setup); err != nil {
			t.Fatal(err)
		}
		cfg.Overlay[path] = []byte(strings.Replace(string(src), tt.before, strings.Repeat("\n", tt.lines)+tt.before, 1))
		if _, err := cfg.Compile(tt.setup); err == nil || !strings.Contains(err.Error(), "cannot locate scenario") {
			t.Errorf("before %q: want shifted setup error, got %v", tt.before, err)
		}
	}
}

func TestShiftedPromotedSetup(t *testing.T) {
	const file = "shifted_setup_test.go"
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	const decl = "func (secondOwner) setup()"
	for _, recv := range []string{"embeddedOwner", "*embeddedOwner"} {
		inserted := "func (" + recv + ") setup() func(*schedtest.Scenario) {\n return func(s *schedtest.Scenario) {s.Go(\"other\", func(*schedtest.Actor){})}\n}\n"
		code := strings.Replace(string(src), decl, inserted+decl, 1)
		cfg := schedtest.ModelConfig{Overlay: map[string][]byte{file: []byte(code)}}
		if _, err := cfg.Compile((&embeddedOwner{}).setup()); err == nil || !strings.Contains(err.Error(), "cannot locate scenario") {
			t.Errorf("%s: got %v", recv, err)
		}
	}
}
