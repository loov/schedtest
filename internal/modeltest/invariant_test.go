package modeltest

import (
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// pairs holds an even number of items whenever nobody holds mu.
//
//schedtest:invariant len(p.items)%2 == 0 && !p.mu.Locked() && p.mu.Locked() == false
type pairs struct {
	mu    sync.Mutex
	items []int
}

// add passes through an odd length while it holds the lock.
func (p *pairs) add(v int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.items = append(p.items, v)
	runtime.Gosched()
	p.items = append(p.items, v)
}

// addBroken releases the lock with an odd length.
func (p *pairs) addBroken(v int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.items = append(p.items, v)
}

// mirror has no mutex, so its invariant holds after every step.
//
//schedtest:invariant m.a == m.b
type mirror struct{ a, b int }

type invariantWorld struct {
	list  pairs
	lists [2]pairs
}

// TestTypeInvariant checks invariants of values that setup allocates,
// including values nested in fields and arrays, only while they are at
// rest.
func TestTypeInvariant(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		w := &invariantWorld{}
		p := &pairs{}
		s.Go("a", func(*schedtest.Actor) {
			p.add(1)
			w.lists[1].add(2)
		})
		s.Go("b", func(*schedtest.Actor) {
			p.add(3)
			w.list.add(4)
		})
	}, schedtest.Options{})
}

// TestTypeInvariantFailures checks a value left broken at rest, a nested
// one, and a value without a mutex broken between two steps.
func TestTypeInvariantFailures(t *testing.T) {
	for name, tt := range map[string]struct {
		setup func(*schedtest.Scenario)
		want  string
	}{
		"at rest": {
			func(s *schedtest.Scenario) {
				p := &pairs{}
				s.Go("a", func(*schedtest.Actor) { p.addBroken(1) })
			},
			"invariant_test.go:15: pairs invariant len(p.items)%2 == 0",
		},
		"nested": {
			func(s *schedtest.Scenario) {
				w := &invariantWorld{}
				s.Go("a", func(*schedtest.Actor) { w.lists[1].addBroken(1) })
			},
			"pairs invariant len(p.items)%2 == 0",
		},
		"no mutex": {
			func(s *schedtest.Scenario) {
				m := &mirror{}
				var mu sync.Mutex
				s.Go("a", func(*schedtest.Actor) {
					m.a++
					mu.Lock()
					m.b++
					mu.Unlock()
				})
			},
			"invariant_test.go:39: mirror invariant m.a == m.b",
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, err := schedtest.Compile(tt.setup)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("want %q, got %v", tt.want, err)
			}
		})
	}
}

// TestTypeInvariantSetup checks every value that setup leaves broken, also
// one that nothing refers to any more.
func TestTypeInvariantSetup(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		draft := &mirror{a: 1}
		kept := &mirror{a: draft.a, b: draft.a}
		s.Go("a", func(*schedtest.Actor) { _ = kept.a })
	})
	if want := "mirror invariant m.a == m.b"; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("want %q, got %v", want, err)
	}
}

// TestTypeInvariantLoadErrors checks invariants the loader rejects.
func TestTypeInvariantLoadErrors(t *testing.T) {
	src, err := os.ReadFile("invariant_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range typeInvariantLoadErrorsCases() {
		changed := strings.Replace(string(src), tt.before, tt.after, 1)
		if changed == string(src) {
			t.Fatalf("%q not found", tt.before)
		}
		cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"invariant_test.go": []byte(changed)}}
		_, err := cfg.Compile(func(s *schedtest.Scenario) {
			s.Go("a", func(*schedtest.Actor) {})
		})
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: want %q, got %v", tt.after, tt.want, err)
		}
	}
}

func typeInvariantLoadErrorsCases() []sourceEdit {
	return []sourceEdit{
		{"//schedtest:invariant m.a == " + "m.b\n", "//schedtest:invariant m.c == m.b\n", "m.c undefined"},
		{"&& p.mu.Locked() == " + "false\n", "&& !p.mu.Held()\n", "an invariant has no current actor to ask Held or RHeld about"},
		{"type invariantWorld " + "struct {", "//schedtest:invariant true\ntype genericBox[T any] struct{ v T }\n\ntype invariantWorld struct {", "invariants of generic types are not supported yet"},
		{"func (p *pairs) addBroken" + "(v int) {\n", "func (p *pairs) addBroken(v int) {\n//schedtest:invariant true\n", "schedtest:invariant belongs in the doc comment of a type"},
	}
}

//schedtest:invariant false
type invariantByte byte

//schedtest:invariant false
type invariantRune rune

func invariantText[T ~[]invariantRune](s string) T { return T(s) }

func TestTypeInvariantText(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"invariantByte": func(s *schedtest.Scenario) {
			b := []invariantByte("x")
			s.Go("byte", func(*schedtest.Actor) { _ = len(b) })
		},
		"invariantRune": func(s *schedtest.Scenario) {
			type glyph = []invariantRune
			r := invariantText[glyph]("é")
			s.Go("rune", func(*schedtest.Actor) { _ = len(r) })
		},
	} {
		if _, err := schedtest.Compile(setup); err == nil || !strings.Contains(err.Error(), name+" invariant false") {
			t.Errorf("%s: want broken invariant, got %v", name, err)
		}
	}
	schedtest.Check(t, func(s *schedtest.Scenario) {
		b := []invariantByte("")
		s.Go("empty", func(*schedtest.Actor) { _ = len(b) })
	}, schedtest.Options{})
}
