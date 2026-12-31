package variants

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func setup(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) { a.Choose("pick", count()) })
}

func counter(s *schedtest.Scenario) {
	n := 0
	s.Go("actor", func(a *schedtest.Actor) { n = count(); a.Choose("pick", n) })
}

func withInput(s *schedtest.Scenario, n int) {
	s.Go("actor", func(a *schedtest.Actor) { a.Choose("pick", count()+n) })
}

func three() int           { return 3 }
func four() int            { return 4 }
func use(f func() int) int { return f() }

func indirect(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) { a.Choose("pick", use(count)) })
}

func unsupported() int { return len([][]int{{1}}) }
func rescued(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) { a.Choose("pick", unsupported()) })
}

func checkHost(t *testing.T, want int) {
	t.Helper()
	if got := count(); got != want {
		t.Fatalf("host count = %d, want %d", got, want)
	}
	got := schedtest.Check(t, setup, schedtest.Options{})
	if !got.Complete || got.Runs != want {
		t.Fatal("default setup", got)
	}
}

func overlay(src string) schedtest.ModelConfig {
	return schedtest.ModelConfig{Overlay: map[string][]byte{"count.go": []byte(src)}}
}
func replace(fn func() int) schedtest.ModelConfig {
	return schedtest.ModelConfig{Replace: map[string]string{"variants.count": schedtest.Replacement(fn)}}
}
func TestVariants(t *testing.T) {
	first := overlay("package variants\nimport \"strconv\"\nfunc count() int {return strconv.IntSize/32+3}\n")
	second := overlay("package variants\nimport \"math/bits\"\nfunc count() int {return bits.UintSize/32+7}\n")
	combined := first
	combined.Replace = replace(three).Replace
	configs := []schedtest.ModelConfig{first, second, replace(three), replace(four), combined}
	schedtest.RunWithVariants(t, configs, func(t *testing.T) {
		checkHost(t, 2)
		for i, want := range []int{strconv.IntSize/32 + 3, strconv.IntSize/32 + 7, 3, 4, 3} {
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				t.Parallel()
				cfg := configs[i]
				for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
					cfg.Mode = mode
					got := cfg.Check(t, setup, schedtest.Options{})
					if !got.Complete || got.Runs != want {
						t.Fatal(mode, got)
					}
					m, err := cfg.CompileCase(1, withInput)
					if err != nil {
						t.Fatal(mode, err)
					}
					got, err = m.Explore(schedtest.Options{})
					if err != nil || !got.Complete || got.Runs != want+1 {
						t.Fatal(mode, got, err)
					}
				}
			})
		}
		cfg := overlay("package variants\nfunc count() int {return 9}\n")
		if _, err := cfg.Compile(setup); err == nil || !strings.Contains(err.Error(), "undeclared source variant") {
			t.Fatal(err)
		}
		if got := replace(three).Check(t, indirect, schedtest.Options{}); !got.Complete || got.Runs != 3 {
			t.Fatal(got)
		}
	})
}

func TestReplacements(t *testing.T) {
	shared := replace(four)
	shared.SharedMemory = true
	rescue := schedtest.ModelConfig{Replace: map[string]string{"variants.unsupported": schedtest.Replacement(three)}}
	schedtest.RunWithVariants(t, []schedtest.ModelConfig{shared, rescue}, func(t *testing.T) {
		checkHost(t, 2)
		if _, err := replace(four).Compile(setup); err == nil {
			t.Fatal("undeclared ordinary variant")
		}
		if got := shared.Check(t, counter, schedtest.Options{}); got.Runs != 4 {
			t.Fatal(got)
		}
		m, err := shared.CompileCase(1, withInput)
		if err != nil {
			t.Fatal(err)
		}
		if got := m.Search(t, schedtest.Options{}); got.Runs != 5 {
			t.Fatal(got)
		}
		if got := schedtest.Check(t, rescued, schedtest.Options{}); !got.Complete || got.Runs != 1 {
			t.Fatal(got)
		}
		if got := rescue.Check(t, rescued, schedtest.Options{}); got.Runs != 3 {
			t.Fatal(got)
		}
	})
}

func TestOrdinary(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		checkHost(t, 2)
		if _, err := replace(three).Compile(setup); err == nil {
			t.Fatal("leaked variant")
		}
	})
}

// An edited declaration can move. A literal at the old location can
// change meaning without changing its signature.
func TestMoved(t *testing.T) {
	source := []byte(`package variants

import "github.com/loov/schedtest"

func literal() func(*schedtest.Scenario){
    return func(s *schedtest.Scenario){s.Go("wrong",func(a *schedtest.Actor){a.Choose("pick",7)})}
}

func moved(s *schedtest.Scenario){
    s.Go("actor",func(a *schedtest.Actor){a.Choose("pick",5)})
}
`)
	cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"./moved.go": source}}
	original, err := os.ReadFile("moved.go")
	if err != nil {
		t.Fatal(err)
	}
	shift := bytes.Replace(original, []byte("func literal()"), []byte("func other(){}\n\nfunc literal()"), 1)
	shifted := schedtest.ModelConfig{Overlay: map[string][]byte{"moved.go": shift}, Replace: replace(four).Replace}
	schedtest.RunWithVariants(t, []schedtest.ModelConfig{cfg, shifted}, func(t *testing.T) {
		if got := shifted.Check(t, literal(), schedtest.Options{}); got.Runs != 4 {
			t.Fatal(got)
		}
		if got := cfg.Check(t, moved, schedtest.Options{}); got.Runs != 5 {
			t.Fatal(got)
		}
		if got := schedtest.Check(t, moved, schedtest.Options{}); got.Runs != 2 {
			t.Fatal(got)
		}
		if _, err := cfg.Compile(literal()); err == nil || !strings.Contains(err.Error(), "named setup") {
			t.Fatal(err)
		}
		source[0] = 'X'
		if _, err := cfg.Compile(moved); err == nil || !strings.Contains(err.Error(), "undeclared source variant") {
			t.Fatal(err)
		}
	})
}

type reader struct{ n int }
type source interface{ Read() int }

func (r reader) Read() int      { return r.n }
func shifted(r reader) int      { return r.n + 1 }
func shiftedAgain(r reader) int { return r.n + 2 }
func forward(r source) int      { return r.Read() }

func methods(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) {
		n := 1 + a.Choose("pick", 2)
		r := reader{n}
		if r.Read() != n+1 || shifted(r) != n+2 {
			panic("direct replacement")
		}
		var src source = r
		a.Step("pause")
		if forward(src) != n+1 {
			panic("interface replacement")
		}
	})
}

func interfaceOnly(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) {
		var r source = reader{2}
		a.Choose("count", r.Read())
	})
}

func TestMethods(t *testing.T) {
	one := schedtest.ModelConfig{Replace: map[string]string{"variants.reader.Read": schedtest.Replacement(shifted)}}
	two := schedtest.ModelConfig{Replace: map[string]string{"variants.reader.Read": schedtest.Replacement(shifted), "variants.shifted": schedtest.Replacement(shiftedAgain)}}
	schedtest.RunWithVariants(t, []schedtest.ModelConfig{one, two}, func(t *testing.T) {
		if got := two.Check(t, methods, schedtest.Options{}); got.Runs != 2 {
			t.Fatal(got)
		}
		if got := one.Check(t, interfaceOnly, schedtest.Options{}); got.Runs != 3 {
			t.Fatal(got)
		}
		if got := schedtest.Check(t, interfaceOnly, schedtest.Options{}); got.Runs != 2 {
			t.Fatal(got)
		}
	})
}

// A contract in checked.go makes the loader parse it twice.
// A change inside the selected literal is safe. A change to the owner
// after the literal invalidates the match even at the same offset.
func TestEditedLiteral(t *testing.T) {
	src, err := os.ReadFile("checked.go")
	if err != nil {
		t.Fatal(err)
	}
	edited := bytes.Replace(src, []byte("positive(2)"), []byte("positive(3 + 1)"), 1)
	moved := bytes.Replace(edited, []byte("func checkedLiteral()"), []byte("func extra() {}\n\nfunc checkedLiteral()"), 1)
	suffix := bytes.TrimSuffix(edited, []byte("}\n"))
	changed := append(bytes.Clone(suffix), []byte("// different owner body\n}\n")...)
	configs := []schedtest.ModelConfig{}
	for _, data := range [][]byte{edited, moved, changed} {
		configs = append(configs, schedtest.ModelConfig{Overlay: map[string][]byte{"checked.go": data}})
	}
	schedtest.RunWithVariants(t, configs, func(t *testing.T) {
		for _, cfg := range configs[:2] {
			m, err := cfg.Compile(checkedLiteral())
			if err != nil {
				t.Fatal(err)
			}
			if site := m.Site(m.Initial, 0); !strings.Contains(site, "positive(3 + 1)") {
				t.Fatal(site)
			}
			if got := m.Search(t, schedtest.Options{}); got.Runs != 4 {
				t.Fatal(got)
			}
		}
		if _, err := configs[2].Compile(checkedLiteral()); err == nil || !strings.Contains(err.Error(), "named setup") {
			t.Fatal(err)
		}
		if got := schedtest.Check(t, checkedLiteral(), schedtest.Options{}); got.Runs != 2 {
			t.Fatal(got)
		}
	})
}

func TestMutation(t *testing.T) {
	edit := schedtest.SourceMutation{File: "count.go", Before: "return 2", After: "return 3"}
	cfg, err := edit.Config()
	if err != nil {
		t.Fatal(err)
	}
	schedtest.RunWithVariants(t, []schedtest.ModelConfig{cfg}, func(t *testing.T) {
		checkHost(t, 2)
		result, err := edit.Run(func(changed schedtest.ModelConfig) (schedtest.Stats, error) {
			m, err := changed.Compile(setup)
			if err != nil {
				return schedtest.Stats{}, err
			}
			return m.Explore(schedtest.Options{})
		})
		if err != nil || result.Failure != nil || !result.Stats.Complete || result.Stats.Runs != 3 {
			t.Fatal(result, err)
		}
		checkHost(t, 2)
	})
}

// An overlay with no source file cannot be cached. Keep it out of the
// variants shared by the package host.
func TestMissingOverlay(t *testing.T) {
	cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"missing.go": nil}}
	schedtest.RunWithVariants(t, []schedtest.ModelConfig{cfg}, func(t *testing.T) {
		if _, err := cfg.CompileCase(1, withInput); err == nil || !strings.Contains(err.Error(), "missing.go") {
			t.Fatalf("missing overlay file: %v", err)
		}
	})
}

func copyReceiver(s *schedtest.Scenario) {
	s.Group("copy", 2, func(a *schedtest.Actor) {
		r := reader{n: a.Choose("n", 2)}
		var saved source = r
		r.n++
		a.Step("pause")
		if forward(saved)+1 != r.n {
			panic("stale receiver")
		}
	})
}

func TestCopyReceiver(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		schedtest.Check(t, copyReceiver, schedtest.Options{Compact: true, Audit: true, Verify: true})
	})
}

func panicReceiver(s *schedtest.Scenario) {
	s.Go("panic", func(*schedtest.Actor) { panic(reader{3}) })
}
