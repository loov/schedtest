package rowbuffer

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/gosource"
)

func writers(t *testing.T, m schedtest.Compiled, first int) schedtest.ModelState {
	t.Helper()
	s := m.Initial
	for _, id := range []int{first, 1 - first} {
		label, n := m.Offer(s, id)
		if n != 1 {
			t.Fatal("writer", id, label, n)
		}
		s = m.Resume(s, schedtest.Choice{Actor: id, Label: label})
	}
	return s
}

func TestTransferGraph(t *testing.T) {
	configs := []schedtest.ModelConfig{{}, {MaxInstructions: 10000}, observeTransfer(t)}
	schedtest.RunWithVariants(t, configs, func(t *testing.T) { checkTransferGraph(t, configs) })
}
func checkTransferGraph(t *testing.T, configs []schedtest.ModelConfig) {
	for _, cfg := range configs {
		m, err := cfg.Compile(transferFixed)
		if err != nil {
			t.Fatal(err)
		}
		if m.Actors != 4 || writers(t, m, 0) != writers(t, m, 1) {
			t.Fatal("writer entry order changed the state before locking")
		}
		stats, err := m.Explore(schedtest.Options{})
		if err != nil || !stats.Complete || stats.States != 1387 || stats.Steps != 4332 || stats.Runs != 2946 {
			t.Fatal(stats, err)
		}
		if paths := transferPaths(t, m); paths != 20_413_229_920 {
			t.Fatal(paths)
		}
		replayTransfer(t, m, "0,0,0,1,1,1,2,0,1,2,2,3", false)
		replayTransfer(t, m, "0,1,2,3,0,0,0,1,1,1,2,0,1,2,2,2,3", true)
	}
}

// Add a delivery predicate to the real setup without changing the
// input used for the two timed searches.
func observeTransfer(t *testing.T) schedtest.ModelConfig {
	// Helpers, methods and benchmarks can share the setup file. Use the
	// same declaration position as the setup passed to Compile.
	setup := runtime.FuncForPC(reflect.ValueOf(transferFixed).Pointer())
	path, line := setup.FileLine(setup.Entry())
	name := filepath.Base(path)
	src, err := gosource.Build{Context: t.Context()}.ReadFile(name)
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
	return schedtest.ModelConfig{Overlay: map[string][]byte{name: src}}
}

// Reuse suffix counts at each join instead of enumerating billions
// of schedules. A zero count marks a state still on the active path.
func transferPaths(t *testing.T, m schedtest.Compiled) uint64 {
	memo := make(map[schedtest.ModelState]uint64)
	var visit func(schedtest.ModelState) uint64
	visit = func(s schedtest.ModelState) uint64 {
		if paths, ok := memo[s]; ok {
			if paths == 0 {
				t.Fatal("transfer cycle", s)
			}
			return paths
		}
		memo[s] = 0
		var paths uint64
		for id := range m.Actors {
			label, n := m.Offer(s, id)
			switch n {
			case 0:
			case 1:
				next := m.Resume(s, schedtest.Choice{Actor: id, Label: label})
				if err := m.Check(next); err != nil {
					t.Fatal(err)
				}
				paths += visit(next)
			default:
				t.Fatal("unexpected transfer choices", id, n)
			}
		}
		if paths == 0 {
			if err := m.Terminal(s); err != nil {
				t.Fatal(err)
			}
			paths = 1
		}
		memo[s] = paths
		return paths
	}
	return visit(m.Initial)
}

func replayTransfer(t *testing.T, m schedtest.Compiled, schedule string, complete bool) {
	t.Helper()
	var delivered bool
	if m.Eventually != nil {
		check := m.Check
		m.Check = func(s schedtest.ModelState) error {
			delivered = m.Eventually(s)
			return check(s)
		}
	}
	terminal := m.Terminal
	done := false
	m.Terminal = func(s schedtest.ModelState) error {
		done = true
		return terminal(s)
	}
	stats, err := m.Explore(schedtest.Options{Schedule: schedule})
	if m.Eventually != nil && delivered != complete {
		t.Fatal(schedule, "delivered", delivered)
	}
	if err != nil || !stats.Replayed || done != complete {
		t.Fatal(schedule, done, stats, err)
	}
}
