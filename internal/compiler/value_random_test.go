package compiler

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// valueHead holds the types and the check that the random programs share.
const valueHead = `package probe
import "github.com/loov/schedtest"
type cell struct{ N int8; B bool }
var _ schedtest.Options
`

// valueWorld is the state of one program. # is the program's number. Big is
// large enough for the search to track its elements one by one. The actors
// start from different values, so that a wrong operand changes a result.
const valueWorld = `
type World# struct{ N int; U uint8; B bool; S string; A [3]int; Big [70]int; C [2]cell }
func (w *World#) start() { *w = World#{N: 5, U: 200, B: true, S: "a", A: [3]int{3, -7, 12}, Big: [70]int{17, 29, -40}, C: [2]cell{{N: 100}, {N: -9, B: true}}} }
//schedtest:atomic
func (w *World#) mix(n int) (int, bool) { defer func() { w.U++ }(); if n > 1 { return w.N, w.B }; w.A[1] += n; return n, !w.B }
`

// valueProgram writes the body of one actor.
type valueProgram struct {
	r           *rand.Rand
	vars, steps int
}

func (g *valueProgram) pick(list ...string) string { return list[g.r.IntN(len(list))] }

// variable returns a name that the actor has not used, except that it may
// shadow v1 in an inner block.
func (g *valueProgram) variable(depth int) string {
	if depth > 0 && g.r.IntN(2) == 0 {
		return "v1"
	}
	g.vars++
	return fmt.Sprintf("v%d", g.vars)
}

// index returns an index into an array of three or more.
func (g *valueProgram) index(ints []string) string {
	if len(ints) > 0 && g.r.IntN(2) == 0 {
		return "uint(" + g.pick(ints...) + ")%3"
	}
	return g.pick("0", "1", "2")
}

// expr returns an int expression over the world and the locals ints.
func (g *valueProgram) expr(ints []string, depth int) string {
	switch n := g.r.IntN(11); {
	case n == 0:
		return fmt.Sprint(g.r.IntN(9) - 3)
	case n <= 2 && len(ints) > 0:
		return g.pick(ints...)
	case n == 3:
		return "int(w.U)"
	case n == 4:
		return "w.A[" + g.index(ints) + "]"
	case n == 5:
		return "int(w.C[" + g.pick("0", "1") + "].N)"
	case n == 6:
		return "w.Big[" + g.index(ints) + "]"
	case n >= 7 && depth < 3:
		return "(" + g.expr(ints, depth+1) + " " + g.pick("+", "-", "*", "^", "&", "|", "&^") + " " + g.expr(ints, depth+1) + ")"
	}
	return "w.N"
}

func (g *valueProgram) cond(ints []string) string {
	return g.pick("w.B", "!w.B", g.expr(ints, 0)+" > "+g.expr(ints, 0), "w.C[1].B || "+g.expr(ints, 0)+" == 1", `w.S == "a"`, "w.C[0] == w.C[1]")
}

// block writes n statements. ints are the int locals in scope, refs pointers
// to int elements and cells pointers to cells.
func (g *valueProgram) block(ints, refs, cells []string, n, depth int) string {
	ints, refs, cells = ints[:len(ints):len(ints)], refs[:len(refs):len(refs)], cells[:len(cells):len(cells)]
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	declared := map[string]bool{}
	// declare adds an int local set to value and reads it once.
	declare := func(value, use string) {
		v := g.variable(depth)
		if declared[v] {
			return
		}
		declared[v] = true
		add("%s := %s", v, value)
		add(use, v)
		ints = append(ints, v)
	}
	for range n {
		switch g.r.IntN(18) {
		case 0, 1, 2:
			if g.steps < 4 {
				g.steps++
				add(`a.Step("s%d")`, g.steps)
			}
		case 3:
			declare(g.expr(ints, 0), "w.N ^= %s")
		case 4:
			if g.steps < 4 {
				g.steps++
				declare(`a.Choose("c", 2)`, "w.N += %s")
			}
		case 5:
			add("w.N = %s", g.expr(ints, 0))
		case 6:
			add("w.U += uint8(w.N ^ %s)", g.expr(ints, 0))
		case 7:
			add("w.A[%s] %s %s", g.index(ints), g.pick("=", "+=", "-=", "|="), g.expr(ints, 0))
		case 8:
			add("w.Big[%s] %s %s", g.index(ints), g.pick("=", "+="), g.expr(ints, 0))
		case 9:
			add("w.B = %s", g.cond(ints))
		case 10:
			add("%s", g.pick("w.C[1].N++", "w.C[0] = w.C[1]", "w.C[0].B = "+g.cond(ints), `w.S = "a"`, `w.S += "b"`))
		case 11:
			g.vars++
			p := fmt.Sprintf("p%d", g.vars)
			add("%s := %s", p, g.pick("&w.A[%s]", "&w.Big[%s]", "(&(w.A)[%s])"))
			out[len(out)-1] = fmt.Sprintf(out[len(out)-1], g.index(ints))
			add("*%s += 1", p)
			refs = append(refs, p)
		case 12:
			if len(refs) > 0 {
				add(g.pick("*%s = %s", "*(%s) = %s", "(*%s) -= %s"), g.pick(refs...), g.expr(ints, 0))
			}
		case 13:
			if depth < 2 {
				stmt := fmt.Sprintf("if %s {\n%s\n}", g.cond(ints), g.block(ints, refs, cells, 2, depth+1))
				if g.r.IntN(2) == 0 {
					stmt += fmt.Sprintf(" else {\n%s\n}", g.block(ints, refs, cells, 2, depth+1))
				}
				add("%s", stmt)
			}
		case 14:
			if depth < 1 && g.steps < 3 {
				g.steps++
				g.vars++
				i := fmt.Sprintf("i%d", g.vars)
				body := g.block(append(ints, i), refs, cells, 1, depth+1)
				add("%[1]s := 0\nfor %[1]s < 2 {\n%[1]s++\na.Step(\"l\")\n%[2]s\n}", i, body)
			}
		case 15:
			g.vars++
			p := fmt.Sprintf("q%d", g.vars)
			add("%s := &w.C[%s]", p, g.pick("0", "1"))
			add("%s.N++", p)
			cells = append(cells, p)
		case 16:
			if len(cells) > 0 {
				p := g.pick(cells...)
				add(g.pick("%s.N += int8(%s)", "(%s).N ^= int8(%s)", "w.N = int(%s.N) + %s"), p, g.expr(ints, 0))
			}
		case 17:
			g.vars++
			n, ok := fmt.Sprintf("n%d", g.vars), fmt.Sprintf("ok%d", g.vars)
			add("%s, %s := w.mix(%s)", n, ok, g.expr(ints, 0))
			add("if %s { w.N -= %s }", ok, n)
			ints = append(ints, n)
		}
	}
	if len(out) == 0 {
		return "w.N++"
	}
	return strings.Join(out, "\n")
}

// FuzzValuePlans compares generated plans with the original actors running
// as goroutines, on programs with branches, loops, small integers, structs,
// tracked arrays and pointers to elements. Every mode must reach the same
// final worlds, and the modes without a reduction the same worlds between
// steps as well.
func FuzzValuePlans(f *testing.F) {
	f.Add(uint64(1))
	f.Fuzz(func(t *testing.T, seed uint64) {
		if testing.Short() {
			t.Skip("needs go test and the module cache")
		}
		r := rand.New(rand.NewPCG(seed, 0))
		var programs, tests strings.Builder
		for id := range 20 {
			programs.WriteString(strings.ReplaceAll(valueWorld, "#", fmt.Sprint(id)))
			for _, actor := range []string{"X", "Y"} {
				g := valueProgram{r: r}
				fmt.Fprintf(&programs, "//schedtest:actor\nfunc %s%d(a *schedtest.Actor, w *World%[2]d) {\na.Step(\"i\")\n%s\n}\n", actor, id, g.block(nil, nil, nil, 8, 0))
			}
			second := "Y"
			if r.IntN(2) == 0 {
				second = "X" // two of a kind, for symmetry
				fmt.Fprintf(&programs, "//schedtest:scenario Plan%d X%[1]d*2\n", id)
			} else {
				fmt.Fprintf(&programs, "//schedtest:scenario Plan%d X%[1]d Y%[1]d\n", id)
			}
			fmt.Fprintf(&tests, "compare(t, %[1]d, newPlan%[1]d, func(s *plan%[1]dState) *World%[1]d { return &s.World }, X%[1]d, %[2]s%[1]d)\n", id, second)
		}
		runProbe(t, valueHead+programs.String(), fmt.Sprintf(valueOracle, tests.String()))
	})
}

const valueOracle = `package probe
import ("maps"; "testing"; "github.com/loov/schedtest")

func compare[S, W comparable, P interface{ *W; start() }](t *testing.T, id int, plan func() schedtest.Plan[S], world func(*S) P, actors ...func(*schedtest.Actor, P)) {
	ends, all := map[W]bool{}, map[W]bool{}
	var w *W
	schedtest.Search(t, func(r *schedtest.Run) {
		w = new(W)
		P(w).start()
		for _, actor := range actors { r.Go(func(a *schedtest.Actor) { actor(a, w) }) }
		r.Check = func() error { all[*w] = true; return nil }
	}, schedtest.Options{Trace: func([]schedtest.Choice) { ends[*w] = true }})
	for _, mode := range []struct{ name string; opts schedtest.Options }{
		{"plain", schedtest.Options{}},
		{"compact", schedtest.Options{Compact: true, Audit: true}},
		{"partial order", schedtest.Options{Reduction: schedtest.ReductionPartialOrder}},
		{"DPOR", schedtest.Options{Reduction: schedtest.ReductionDPOR}},
		{"symmetry", schedtest.Options{Symmetry: true}},
	} {
		m := plan()
		world(&m.Initial).start()
		if mode.opts.Symmetry && m.Canonical == nil { continue }
		got, seen := map[W]bool{}, map[W]bool{}
		m.Terminal = func(s S) error { got[*world(&s)] = true; return nil }
		reduced := mode.opts.Symmetry || mode.opts.Reduction != 0
		if !reduced { m.Check = func(s S) error { seen[*world(&s)] = true; return nil } }
		if stats, err := m.Explore(mode.opts); err != nil || !stats.Complete { t.Errorf("program %%d, %%s: complete %%v, %%v", id, mode.name, stats.Complete, err); continue }
		if !maps.Equal(got, ends) { t.Errorf("program %%d, %%s: %%d final worlds, want %%d", id, mode.name, len(got), len(ends)) }
		if !reduced && !maps.Equal(seen, all) { t.Errorf("program %%d, %%s: %%d worlds, want %%d", id, mode.name, len(seen), len(all)) }
	}
}

func TestPlans(t *testing.T) {
%s}
`
