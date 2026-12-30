package rowbuffer

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler/testdata/baseline"
)

// The model starts before each method's first lock. The saved plan
// starts at that lock. The plan also combines the last reader's two
// broadcasts and unlock. Record the reader that still holds the lock
// in the model after copying the final row.
type transferKey struct {
	plan      transferState
	entered   uint8
	finishing int // actor ID plus one
}

func (s transferKey) step(p st.Machine[transferState], id int) (transferKey, int) {
	if s.entered&(1<<id) == 0 {
		s.entered |= 1 << id
		return s, 1
	}
	if s.finishing != 0 {
		// Other actors can still enter above. None can acquire the
		// mutex until the reader broadcasts and returns.
		if s.finishing != id+1 {
			return s, 0
		}
		s.finishing = 0
		return s, 1
	}
	label, n := p.Offer(s.plan, id)
	if n != 1 {
		return s, n
	}
	before := s.plan.World.next
	s.plan = p.Resume(s.plan, st.Choice{Actor: id, Label: label})
	if before < rows && s.plan.World.next == rows {
		s.finishing = id + 1
	}
	return s, 1
}

func writers[S comparable](t *testing.T, m st.Machine[S], first int) S {
	t.Helper()
	s := m.Initial
	for _, id := range []int{first, 1 - first} {
		label, n := m.Offer(s, id)
		if n != 1 {
			t.Fatal("writer", id, label, n)
		}
		s = m.Resume(s, st.Choice{Actor: id, Label: label})
	}
	return s
}

func TestTransferGraph(t *testing.T) {
	configs := []st.ModelConfig{{}, {MaxInstructions: 10000}, observeTransfer(t)}
	st.RunWithVariants(t, configs, func(t *testing.T) { checkTransferGraph(t, configs) })
}
func checkTransferGraph(t *testing.T, configs []st.ModelConfig) {
	p := newTransfer().Machine
	g, err := p.Explore(st.Options{})
	if err != nil || !g.Complete || g.States != 775 || g.Steps != 2350 || g.Runs != 1576 {
		t.Fatal(g, err)
	}
	for _, cfg := range configs {
		m, err := cfg.Compile(transferFixed)
		if err != nil {
			t.Fatal(err)
		}
		if m.Actors != 4 || p.Actors != m.Actors {
			t.Fatal(p.Actors, m.Actors)
		}
		baseline.Diverge(t, p, m, baseline.Difference{Path: []st.Choice{{Actor: 2}}, Actor: 2, Plan: 0, Model: 1})
		// In the plan each writer owns a column after one step.
		// In the model both are still at the lock, so the two
		// entry orders lead to the same state.
		if writers(t, p, 0) == writers(t, p, 1) || writers(t, m, 0) != writers(t, m, 1) {
			t.Fatal("expected only the model to merge 0,1 and 1,0")
		}
		initial := transferKey{plan: p.Initial}
		queue := []st.ModelState{m.Initial}
		forward := map[st.ModelState]transferKey{m.Initial: initial}
		reverse := map[transferKey]st.ModelState{initial: m.Initial}
		worlds := map[transferState]bool{}
		var entries, finishes, steps, terminals int
		for i := 0; i < len(queue); i++ {
			a := queue[i]
			b := forward[a]
			worlds[b.plan] = true
			if cfg.Overlay != nil && m.Eventually(a) != (b.plan.World.next == rows) {
				t.Fatal("delivery mismatch", a, b)
			}
			if err := check(b.plan.World); err != nil {
				t.Fatal(b, err)
			}
			start := steps
			for id := range m.Actors {
				label, n := m.Offer(a, id)
				next, count := b.step(p, id)
				if n != count || n > 1 {
					t.Fatal(b, id, label, n, count, m.Site(a, id))
				}
				if n == 0 {
					continue
				}
				if b.entered != next.entered {
					entries++
				} else if b.finishing != 0 {
					finishes++
				}
				steps++
				after := m.Resume(a, st.Choice{Actor: id, Label: label})
				if err := m.Check(after); err != nil {
					t.Fatal(b, err)
				}
				if old, ok := forward[after]; ok {
					if old != next {
						t.Fatal("model merged distinct plan states", old, next)
					}
					continue
				}
				if old, ok := reverse[next]; ok {
					t.Fatal("plan merged distinct model states", old, after, next)
				}
				forward[after], reverse[next] = next, after
				queue = append(queue, after)
			}
			if start == steps {
				terminals++
				if m.Terminal(a) != nil || p.Terminal(b.plan) != nil || b.plan.World.output != expected {
					t.Fatal(a, b)
				}
			}
		}
		// Every plan state has a counterpart after all actors enter
		// and the last reader releases the lock immediately. The walk
		// above checks every choice from each such counterpart.
		for state := range worlds {
			if _, ok := reverse[transferKey{plan: state, entered: 0xf}]; !ok {
				t.Fatal("missing replay state", state)
			}
		}
		checkRoutes(t, p, m)
		// The graph walk includes the initial state. Explore counts successors.
		if len(queue) != 1388 || steps != 4332 || len(worlds) != g.States+1 || entries != 734 || finishes != 8 || terminals != 1 {
			t.Fatal(cfg.MaxInstructions, cfg.Overlay != nil, len(queue), steps, len(worlds), entries, finishes, terminals)
		}
	}
}

// Add a delivery predicate to the real setup without changing the
// input used for the two timed searches.
func observeTransfer(t *testing.T) st.ModelConfig {
	// Helpers, methods and benchmarks can share the setup file. Use the
	// same declaration position as the setup passed to Compile.
	setup := runtime.FuncForPC(reflect.ValueOf(transferFixed).Pointer())
	path, line := setup.FileLine(setup.Entry())
	name := filepath.Base(path)
	src, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, name, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var body *ast.BlockStmt
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && set.Position(fn.Pos()).Line == line {
			if body != nil {
				t.Fatalf("ambiguous transfer setup at %s:%d", name, line)
			}
			body = fn.Body
		}
	}
	if body == nil {
		t.Fatalf("missing transfer setup at %s:%d", name, line)
	}
	at := set.Position(body.Rbrace).Offset
	observe := fmt.Sprintf("s.Eventually(func() bool { return b.next == rows && b.output == %#v })\n", expected)
	src = slices.Insert(src, at, []byte(observe)...)
	return st.ModelConfig{Overlay: map[string][]byte{name: src}}
}

// Count all paths by reusing the suffixes of each transfer state.
type suffix struct {
	next  [4]*suffix
	paths uint64
}

func suffixes[S comparable](t *testing.T, m st.Machine[S]) *suffix {
	memo := make(map[S]*suffix)
	var visit func(S) *suffix
	visit = func(s S) *suffix {
		if got := memo[s]; got != nil {
			if got.paths == 0 {
				t.Fatal("transfer cycle", s)
			}
			return got
		}
		node := new(suffix)
		memo[s] = node
		var paths uint64
		for id := range m.Actors {
			label, n := m.Offer(s, id)
			switch n {
			case 0:
			case 1:
				node.next[id] = visit(m.Resume(s, st.Choice{Actor: id, Label: label}))
				paths += node.next[id].paths
			default:
				t.Fatal("unexpected transfer choices", id, n)
			}
		}
		node.paths = max(1, paths)
		return node
	}
	return visit(m.Initial)
}

// A replay accepts a prefix, so a saved schedule can still run to its
// last choice without completing the transfer. Intersect the graphs
// by numeric actor choices to distinguish these two cases.
func checkRoutes(t *testing.T, p st.Machine[transferState], m st.Machine[st.ModelState]) {
	type overlap struct{ complete, prefix uint64 }
	memo := make(map[[2]*suffix]overlap)
	var visit func(a, b *suffix) overlap
	visit = func(a, b *suffix) overlap {
		key := [2]*suffix{a, b}
		if r, ok := memo[key]; ok {
			return r
		}
		var r overlap
		if a.next == [4]*suffix{} {
			if b.next == [4]*suffix{} {
				r.complete++
			} else {
				r.prefix++
			}
		} else {
			for id, step := range a.next {
				if step != nil && b.next[id] != nil {
					sub := visit(step, b.next[id])
					r.complete += sub.complete
					r.prefix += sub.prefix
				}
			}
		}
		memo[key] = r
		return r
	}
	a, b := suffixes(t, p), suffixes(t, m)
	r := visit(a, b)
	if a.paths != 134_653_632 || b.paths != 20_413_229_920 || r != (overlap{prefix: 31_125_216}) {
		t.Fatalf("saved %d model %d common %d prefix %d", a.paths, b.paths, r.complete, r.prefix)
	}
	// The saved schedule runs to completion on the plan. On the
	// model it runs without error but leaves both writers unfinished.
	const saved = "0,0,0,1,1,1,2,0,1,2,2,3"
	// Run all four entries first and let reader 2 release the final
	// lock immediately after delivering the last row.
	const expanded = "0,1,2,3,0,0,0,1,1,1,2,0,1,2,2,2,3"
	replayTransfer(t, p, saved, true)
	replayTransfer(t, m, saved, false)
	replayTransfer(t, m, expanded, true)
}

func replayTransfer[S comparable](t *testing.T, m st.Machine[S], schedule string, complete bool) {
	t.Helper()
	var delivered bool
	if m.Eventually != nil {
		check := m.Check
		m.Check = func(s S) error {
			delivered = m.Eventually(s)
			return check(s)
		}
	}
	terminal := m.Terminal
	done := false
	m.Terminal = func(s S) error {
		done = true
		return terminal(s)
	}
	stats, err := m.Explore(st.Options{Schedule: schedule})
	if m.Eventually != nil && delivered != complete {
		t.Fatal(schedule, "delivered", delivered)
	}
	if err != nil || !stats.Replayed || done != complete {
		t.Fatal(schedule, done, stats, err)
	}
}
