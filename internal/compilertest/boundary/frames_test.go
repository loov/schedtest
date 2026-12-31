package boundary

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

func sum[T ~int](xs []T, visit func(T) T) T {
	if len(xs) == 0 {
		return 0
	}
	return visit(xs[0]) + sum(xs[1:], visit)
}

// Each recursive call suspends with a live closure. The spawned child
// keeps an alias to the same map entry after its parent has parked.
func frameSetup(s *schedtest.Scenario) {
	m := make(map[int][]int)
	s.Go("parent", func(a *schedtest.Actor) {
		n := a.Choose("delta", 2)
		m[1] = []int{1, n}
		ch := make(chan int)
		add := func(x int) int { a.Step("visit"); return x + n }
		total := sum(m[1], add)
		go func(xs []int) { xs[0]++; ch <- xs[0] }(m[1])
		if <-ch != 2 || m[1][0] != 2 || total != 1+3*n {
			panic("lost frame")
		}
	})
}

func framePaths(t *testing.T) {
	testFrameHistory(t)
	var paths [][]schedtest.Choice
	var budgets []frameBudget
	for _, shared := range []bool{false, true} {
		budgets = append(budgets, frameBudgets(t, shared)...)
		for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
			cfg := schedtest.ModelConfig{Mode: mode, SharedMemory: shared}
			paths = append(paths, queuePaths(t, cfg)...)
			cfg.Check(t, frameOperands, schedtest.Options{})
			cfg.Check(t, frameSlices, schedtest.Options{})
			cfg.Check(t, frameCalls, schedtest.Options{})
			bound := cfg
			bound.MaxInstructions = 10000
			bound.Check(t, frameExits, schedtest.Options{})
			cfg.Check(t, frameEdges, schedtest.Options{})
			if got := cfg.Check(t, frameLabels, schedtest.Options{Exhaustive: true}); got.Runs != 4 {
				t.Fatal("wrong number of choices", got)
			}
			m, err := cfg.Compile(frameSetup)
			if err != nil {
				t.Fatal(err)
			}
			got, err := m.Explore(schedtest.Options{Exhaustive: true, Trace: func(path []schedtest.Choice) { paths = append(paths, slices.Clone(path)) }})
			if err != nil || !got.Complete || got.Runs < 2 {
				t.Fatal(got, err)
			}
			if mode == schedtest.ModelOptimized {
				for _, r := range []schedtest.Reduction{schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR, schedtest.ReductionEntry} {
					if _, err := m.Explore(schedtest.Options{Reduction: r, Verify: true}); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
	data, err := json.Marshal(struct {
		Paths   [][]schedtest.Choice
		Budgets []frameBudget
	}{paths, budgets})
	if err != nil {
		t.Fatal(err)
	}
	// Cover the actor, label and variant of every choice and the
	// instruction budgets of the original TestFrameReference at b884ccc1.
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != "79acafdd1b01dbdf6cced2fbf46414755a96b2324740c0da9341cb2e3cc70ae3" {
		t.Fatalf("frame schedules or budgets changed: %s", got)
	}
}

func TestFrameCompiled(t *testing.T) { schedtest.Run(t, framePaths) }

type frameBudget struct {
	Setup bool
	Stats schedtest.Stats
}

// Compare the exact limits where setup, a step and the complete search
// first succeed. Recovery must not reset the count for the current step.
func frameBudgets(t *testing.T, shared bool) []frameBudget {
	var results []frameBudget
	for n := 1; n <= 96; n++ {
		cfg := schedtest.ModelConfig{MaxInstructions: n, SharedMemory: shared}
		m, err := cfg.Compile(frameRecovery)
		result := frameBudget{Setup: err == nil}
		if err == nil {
			result.Stats, err = m.Explore(schedtest.Options{})
		}
		if err != nil && !errors.As(err, new(schedtest.Limitation)) {
			t.Fatal(shared, n, err)
		}
		results = append(results, result)
		if result.Stats.Complete {
			return results
		}
	}
	t.Fatal("instruction budget never completed the search", shared)
	return nil
}

func frameRecovery(s *schedtest.Scenario) {
	p := &frameCounter{}
	s.Go("recover", func(a *schedtest.Actor) {
		for i := 1; i <= 2; i++ {
			a.Step("loop")
			if !nilIndex[int](nil, i) || p.add(1) != i {
				panic("lost recovery or call")
			}
		}
	})
}

// Both binaries run the same terminal specification. A second check
// with an incorrect result must fail even after the first one passed.
func testFrameHistory(t *testing.T) {
	step := func(state, x int) (int, int) { return state + x, state + x }
	setup := func(s *schedtest.Scenario, h *schedtest.History[int, int], delta *int) {
		s.Go("add", func(a *schedtest.Actor) {
			id := h.Begin(2)
			a.Step("apply")
			h.End(id, 2+*delta)
		})
	}
	for _, shared := range []bool{false, true} {
		cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare, SharedMemory: shared}
		for _, delta := range []int{0, 1, 0} {
			m, err := cfg.CompileLinearCase(0, step, delta, setup)
			if err != nil {
				t.Fatal(err)
			}
			got, err := m.Explore(schedtest.Options{})
			if (err == nil) != (delta == 0) || got.Complete != (delta == 0) {
				t.Fatal(shared, delta, got, err)
			}
		}
	}
}

// A managed loop reuses its instruction bindings across choices and
// suspensions. Its registers and the objects they point at change.
func frameOperands(s *schedtest.Scenario) {
	type pair struct{ left, right uint64 }
	type alias = pair
	s.Go("operands", func(a *schedtest.Actor) {
		n := uint64(a.Choose("delta", 2))
		rows := make([]alias, 2)
		x, y := n, n+2
		for i := range rows {
			p := &rows[i]
			p.left, p.right = x, y
			a.Step("saved")
			x, y = p.right, p.left
		}
		if x != n || y != n+2 || rows[1].left != y || rows[1].right != x {
			panic("stale operand")
		}
		if ^uint64(0)-x != ^n || float64(y)+0.25 != float64(n)+2.25 {
			panic("wrong literal")
		}
		var empty [2]struct{}
		if &empty[n] == nil || &empty[:][n] == nil {
			panic("lost empty element")
		}
		type huge = [1 << 21]byte
		if n > 1 {
			var xs []huge
			_ = &xs[n]
		}
		if !nilIndex[huge](nil, int(n)) {
			panic("missing nil check")
		}
	})
}

// Nil must panic before checking the index or computing the model
// width of T, even when i is outside the array.
func nilIndex[T any](p *[1]T, i int) (caught bool) {
	defer func() { caught = recover() != nil }()
	_ = &p[i]
	return false
}

type prefixPair [2]int

func badPrefix[T ~int | ~uint64](p *prefixPair, n T) (caught bool) {
	defer func() { caught = recover() != nil }()
	_ = p[:n]
	return false
}

func frameSlices(s *schedtest.Scenario) {
	s.Go("slice", func(a *schedtest.Actor) {
		var data prefixPair
		p := &data
		for n := 0; n <= 2; n++ {
			x := p[:n]
			y := make([]int, n, 2)
			if x == nil || len(x) != n || cap(x) != 2 || len(y) != n || cap(y) != 2 {
				panic("wrong prefix")
			}
			x[:2][1] = n
			a.Step("updated")
			if data[1] != n || len(x[n:n:2]) != 0 {
				panic("lost prefix alias")
			}
		}
		var empty [0]int
		if empty[:] == nil || !badPrefix(nil, 0) || !badPrefix(p, -1) || !badPrefix(p, ^uint64(0)) {
			panic("missing array or bound check")
		}
	})
}

type frameCounter struct{ n int }

func (c *frameCounter) add(x int) int {
	c.n += x
	return c.n
}

func descend[T ~int](a *schedtest.Actor, n T) T {
	if n == 0 {
		a.Step("leaf")
		return 0
	}
	return n + descend(a, n-1)
}

// Each return resumes a different caller at the same recursive call
// site. A captured function and a slice length must still use the
// values from the current iteration.
func frameCalls(s *schedtest.Scenario) {
	s.Go("calls", func(a *schedtest.Actor) {
		var counter frameCounter
		p := &counter
		var xs []int
		for i := 1; i <= 3; i++ {
			n := descend(a, i)
			if n != i*(i+1)/2 || len(xs) != i-1 {
				panic("stale frame argument")
			}
			xs = append(xs, p.add(n))
			read := func() int { return xs[len(xs)-1] }
			if callFrameClosure(read) != counter.n {
				panic("stale capture")
			}
		}
		if counter.n != 10 {
			panic("lost receiver")
		}
	})
}

func callFrameClosure(read func() int) int { return read() }

// Each visit to the same call site has a different number of choices.
// The dynamic step uses the name selected before it suspended.
func frameLabels(s *schedtest.Scenario) {
	s.Go("labels", func(a *schedtest.Actor) {
		names := []string{"left", "right"}
		for n := 1; n <= len(names); n++ {
			i := a.ChooseNamed("name", names[:n])
			a.Step(names[i])
			if i >= n || a.Choose("index", n) >= n {
				panic("stale choice count")
			}
		}
	})
}

// The back edge swaps live registers. The incoming edge carries a
// string literal and must still work when it can't bind all the moves.
func frameEdges(s *schedtest.Scenario) {
	s.Go("edges", func(a *schedtest.Actor) {
		type count uint8
		n := a.Choose("count", 2) + 1
		x, y := count(255), count(1)
		text := "initial"
		for i := 0; i < n; i++ {
			odd := i%2 != 0
			if odd {
				text = "odd"
			}
			a.Step(text)
			if odd != (text == "odd") || x+y != count(i) {
				panic("stale comparison or wrap")
			}
			x, y = y, x+1
		}
		if n == 1 && (x != 1 || y != 0) || n == 2 && (x != 0 || y != 2) {
			panic("sequential phi moves")
		}
	})
}

// A defer captures its receiver now. Change the local pointer and
// suspend before returning two live values through the same call site.
func frameExitPair[T ~int](a *schedtest.Actor, p, q *sync.Mutex, x T) (T, T) {
	p.Lock()
	defer p.Unlock()
	p = q
	a.Step("held")
	if !p.TryLock() {
		panic("wrong lock")
	}
	p.Unlock()
	return x + 1, x
}

func frameExits(s *schedtest.Scenario) {
	var p, q sync.Mutex
	s.Go("pair", func(a *schedtest.Actor) {
		type count int
		held, other := &p, &q
		for i := count(1); i <= 3; i++ {
			first, second := frameExitPair(a, held, other, i)
			if first != i+1 || second != i || !held.TryLock() {
				panic("wrong pair or deferred receiver")
			}
			held.Unlock()
			held, other = other, held
		}
	})
}
