package flow

import (
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Control describes the branches of one function. Each scan owns its
// own Control because Deciders caches regions as it visits them.
type Control struct {
	Loops []*Loop
	// Dies holds the blocks that always end the run, unless the program
	// recovers a panic.
	Dies    map[*ssa.BasicBlock]bool
	always  map[*ssa.BasicBlock]map[*ssa.BasicBlock]bool // see after
	regions map[*ssa.BasicBlock]map[*ssa.BasicBlock]bool
}

// Loop is a natural loop. Its body includes its header.
type Loop struct {
	Header *ssa.BasicBlock
	Body   map[*ssa.BasicBlock]bool
}

// AnalyzeControl finds natural loops and the paths that end the run.
// aborts identifies calls that fail an assertion. It sees nil for a
// call without a static callee.
func AnalyzeControl(fn *ssa.Function, aborts func(*ssa.Function) bool) *Control {
	s := &Control{
		Dies:    make(map[*ssa.BasicBlock]bool, len(fn.Blocks)),
		always:  make(map[*ssa.BasicBlock]map[*ssa.BasicBlock]bool),
		regions: make(map[*ssa.BasicBlock]map[*ssa.BasicBlock]bool),
	}
	for _, at := range fn.Blocks {
		s.Dies[at] = slices.ContainsFunc(at.Instrs, func(ins ssa.Instruction) bool {
			call, ok := ins.(*ssa.Call)
			_, panics := ins.(*ssa.Panic)
			return panics || ok && aborts(call.Call.StaticCallee())
		})
	}
	for changed := true; changed; {
		changed = false
		for _, at := range fn.Blocks {
			if !s.Dies[at] && len(at.Succs) > 0 && !slices.ContainsFunc(at.Succs, func(to *ssa.BasicBlock) bool { return !s.Dies[to] }) {
				s.Dies[at], changed = true, true
			}
		}
	}
	for _, header := range fn.Blocks {
		var work []*ssa.BasicBlock
		for _, from := range header.Preds {
			if header.Dominates(from) {
				work = append(work, from)
			}
		}
		if len(work) == 0 {
			continue
		}
		body := map[*ssa.BasicBlock]bool{header: true}
		for len(work) > 0 {
			at := work[len(work)-1]
			if work = work[:len(work)-1]; !body[at] {
				body[at] = true
				work = append(work, at.Preds...)
			}
		}
		s.Loops = append(s.Loops, &Loop{header, body})
	}
	return s
}

// after returns the blocks that always run once a block does. The run ends in a
// block that dies, so what follows one does not count. A loop can go on forever.
func (s *Control) after(at *ssa.BasicBlock) map[*ssa.BasicBlock]bool {
	if known, ok := s.always[at]; ok {
		return known
	}
	s.always[at] = nil
	var all map[*ssa.BasicBlock]bool
	first := true
	for _, to := range at.Succs {
		if s.Dies[to] {
			continue
		}
		var next map[*ssa.BasicBlock]bool
		if !to.Dominates(at) {
			next = s.after(to)
		}
		if first {
			all = maps.Clone(next)
			first = false // a back edge counts, even when next is nil
			continue
		}
		maps.DeleteFunc(all, func(b *ssa.BasicBlock, _ bool) bool { return !next[b] })
	}
	if all == nil {
		all = map[*ssa.BasicBlock]bool{}
	}
	all[at] = true
	s.always[at] = all
	return all
}

// region returns the blocks that run or not depending on the branch at the end
// of a block.
func (s *Control) region(from *ssa.BasicBlock) map[*ssa.BasicBlock]bool {
	if r := s.regions[from]; r != nil {
		return r
	}
	r, always := map[*ssa.BasicBlock]bool{}, s.after(from)
	s.regions[from] = r
	var walk func(at *ssa.BasicBlock)
	walk = func(at *ssa.BasicBlock) {
		for _, to := range at.Succs {
			if !r[to] && (to == from || !always[to]) {
				r[to] = true
				if !s.Dies[to] && to != from {
					walk(to)
				}
			}
		}
	}
	walk(from)
	return r
}

// Deciders calls yield for each branch that decides if a block runs or, given
// the block after it, if control goes there from it.
func (s *Control) Deciders(at, to *ssa.BasicBlock, yield func(*ssa.If)) {
	for _, from := range at.Parent().Blocks {
		x := EndingIf(from)
		if x == nil {
			continue
		}
		if s.region(from)[at] || to != nil && from == at && !s.Dies[from.Succs[0]] && !s.Dies[from.Succs[1]] {
			yield(x)
		}
	}
}

// EndingIf returns the branch at the end of a block, if it has one.
func EndingIf(at *ssa.BasicBlock) *ssa.If {
	x, _ := at.Instrs[len(at.Instrs)-1].(*ssa.If)
	return x
}

// CountedLoop describes a loop whose counter advances from zero in
// unit steps. A range over an integer can test the incremented value.
type CountedLoop struct {
	*Loop
	Test    *ssa.BasicBlock // the block that tests the bound
	Phi     *ssa.Phi        // the loop-carried variable
	Counter ssa.Value       // the phi or its increment
}

// Count checks for an induction variable counting from zero up to n.
// fixedNumber gives the known value of the bound, or -1 if unknown.
func (l *Loop) Count(n int, fixedNumber func(ssa.Value) int64) (CountedLoop, bool) {
	for _, ins := range l.Header.Instrs {
		phi, ok := ins.(*ssa.Phi)
		if !ok {
			break
		}
		var first *ssa.Const
		var next *ssa.BinOp
		valid := hasInfo(phi.Type(), types.IsInteger)
		for i, p := range l.Header.Preds {
			switch v := phi.Edges[i].(type) {
			case *ssa.Const:
				valid = valid && !l.Body[p] && (first == nil || EqualValue(first, v))
				first = v
			case *ssa.BinOp:
				valid = valid && l.Body[p] && increments(v, phi) && (next == nil || next == v)
				next = v
			default:
				valid = false
			}
		}
		if !valid || first == nil || next == nil {
			continue
		}
		start, exact := constant.Int64Val(constant.ToInt(first.Value))
		if !exact {
			continue
		}
		loop := CountedLoop{Loop: l, Test: l.Header, Phi: phi, Counter: phi}
		tested := ssa.Value(phi)
		x := EndingIf(l.Header)
		switch {
		case start == -1 && next.Block() == l.Header:
			loop.Counter, tested = next, next
		case start != 0:
			continue
		case x == nil || l.Body[x.Block().Succs[1]] || !tests(x, phi):
			loop.Test, tested = next.Block(), next
			if x = EndingIf(loop.Test); slices.ContainsFunc(l.Header.Preds, func(p *ssa.BasicBlock) bool { return l.Body[p] && p != loop.Test }) {
				continue
			}
		}
		if x != nil && tests(x, tested) && l.Body[x.Block().Succs[0]] && !l.Body[x.Block().Succs[1]] && fixedNumber(x.Cond.(*ssa.BinOp).Y) == int64(n) {
			return loop, true
		}
	}
	return CountedLoop{}, false
}

// tests reports whether a branch compares v with a bound.
func tests(x *ssa.If, v ssa.Value) bool {
	cond, ok := x.Cond.(*ssa.BinOp)
	return ok && cond.Op == token.LSS && cond.X == v
}

// increments reports whether x is phi+1.
func increments(x *ssa.BinOp, phi *ssa.Phi) bool {
	c, ok := x.Y.(*ssa.Const)
	return ok && x.Op == token.ADD && x.X == phi && c.Int64() == 1
}

// EqualValue reports whether two operands are the same register or constant.
func EqualValue(x, y ssa.Value) bool {
	a, ok := x.(*ssa.Const)
	b, both := y.(*ssa.Const)
	if !ok || !both || a.Value == nil || b.Value == nil {
		return x == y || ok && both && a.Value == b.Value
	}
	return constant.Compare(a.Value, token.EQL, b.Value)
}

// Result reports whether v is what a fold leaves after the last iteration, given
// a value that the loop computes.
func (l CountedLoop) Result(v ssa.Value) bool {
	return slices.ContainsFunc(l.Header.Instrs, func(ins ssa.Instruction) bool {
		x, ok := ins.(*ssa.Phi)
		return ok && x != l.Phi && (l.Test == l.Header && v == x || l.Test != l.Header && slices.Contains(x.Edges, v))
	})
}
