package modeltest

import (
	"os"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

var adjacentSetup = func(s *schedtest.Scenario) { s.Go("adjacent", func(*schedtest.Actor) {}) }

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
	const path = "shifted_setup_test.go"
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range shiftedSetups() {
		cfg := schedtest.ModelConfig{Overlay: map[string][]byte{path: src}}
		if _, err := cfg.Compile(tt.setup); err != nil {
			t.Fatal(err)
		}
		cfg.Overlay[path] = []byte(strings.Replace(string(src), tt.before, strings.Repeat("\n", tt.lines)+tt.before, 1))
		m, err := cfg.Compile(tt.setup)
		if !useInterpreter && tt.moved != "" {
			// A compiled setup can move with its declaration.
			// Check which actor ran, since the old line still holds a setup.
			if err != nil {
				t.Fatal(err)
			}
			if label, n := m.Offer(m.Initial, 0); label != tt.moved || n != 1 {
				t.Errorf("before %q: got %q with %d choices, want %q", tt.before, label, n, tt.moved)
			}
		} else if err == nil || !strings.Contains(err.Error(), "cannot locate scenario") {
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
	for recv, cfg := range promotedSetups(src) {
		// The host already obtained the literal from secondOwner.setup.
		// A new method at its old line must not take over that binding.
		m, err := cfg.Compile((&embeddedOwner{}).setup())
		if useInterpreter {
			if err == nil || !strings.Contains(err.Error(), "cannot locate scenario") {
				t.Errorf("%s: got %v", recv, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if label, n := m.Offer(m.Initial, 0); label != "right" || n != 1 {
			t.Errorf("%s: got %q with %d choices, want right", recv, label, n)
		}
	}
}

type shiftedCase struct {
	setup  func(*schedtest.Scenario)
	before string
	lines  int
	moved  string
}

func shiftedSetups() []shiftedCase {
	other := func(s *schedtest.Scenario) { s.Go("wrong", func(*schedtest.Actor) {}) }
	inline := func(s *schedtest.Scenario) { s.Go("inline", func(*schedtest.Actor) {}) }
	_ = other
	return []shiftedCase{
		{namedSetup, "var adjacentSetup", 2, "named"},
		{adjacentSetup, "var adjacentSetup", 2, "adjacent"},
		{inline, "other :=", 1, ""},
		{secondSetup(), "func firstSetup", 3, "right"},
		{secondOwner{}.setup(), "func (firstOwner)", 3, "right"},
	}
}

func promotedSetups(src []byte) map[string]schedtest.ModelConfig {
	const file = "shifted_setup_test.go"
	configs := map[string]schedtest.ModelConfig{}
	const decl = "func (secondOwner) setup()"
	for _, recv := range []string{"embeddedOwner", "*embeddedOwner"} {
		inserted := "func (" + recv + ") setup() func(*schedtest.Scenario) {\n return func(s *schedtest.Scenario) {s.Go(\"other\", func(*schedtest.Actor){})}\n}\n"
		code := strings.Replace(string(src), decl, inserted+decl, 1)
		cfg := schedtest.ModelConfig{Overlay: map[string][]byte{file: []byte(code)}}
		configs[recv] = cfg
	}
	return configs
}
