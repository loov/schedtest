package schedtest

import (
	"fmt"
	"go/types"
	"slices"
)

// copyAll copies the entire heap and every stack. The full-copy reference
// runner forks this way for every transition, and history replay and
// probes use it for a private copy of one state.
func (s *image) copyAll() *image {
	n := *s
	n.flat = slices.Clone(s.flat)
	n.objects = slices.Clone(s.objects)
	n.actors = slices.Clone(s.actors)
	for i, t := range n.actors {
		n.actors[i] = t.clone()
	}
	n.timers = slices.Clone(s.timers)
	return &n
}

// difference compares observable behavior at every prefix, including revisits.
// Heap addresses and interned IDs belong to each runner.
func (s *image) difference(other *image) string {
	if s.limited && !other.limited {
		// The full copy keeps garbage that the other runner collects, so
		// it can run out of memory first. checkError reports that limit.
		return ""
	}
	if s.failure != other.failure {
		return fmt.Sprintf("failure %q versus %q", s.failure, other.failure)
	}
	// s is the reference runner, and its limit alone returned above.
	if s.limited != other.limited {
		return fmt.Sprintf("only the optimized runner hit a limit with %q", s.failure)
	}
	if s.violation != other.violation {
		who := "optimized"
		if s.violation {
			who = "reference"
		}
		return fmt.Sprintf("only the %s runner reports %q as a violation", who, s.failure)
	}
	if s.failure != "" {
		return ""
	}
	if s.now != other.now || s.delay() != other.delay() {
		return "clock or next deadline"
	}
	if len(s.actors) != len(other.actors) {
		return "actor count"
	}
	for i, a := range s.actors {
		b := other.actors[i]
		x, n := s.offer(i)
		y, m := other.offer(i)
		if n != m || n > 0 && x != y || a.wake != b.wake || (a.cond == 0) != (b.cond == 0) || len(a.frames) != len(b.frames) {
			return fmt.Sprintf("actor %d readiness", i)
		}
		for j, f := range a.frames {
			g := b.frames[j]
			if f.fn != g.fn || f.pc != g.pc {
				return fmt.Sprintf("actor %d frame %d", i, j)
			}
		}
	}
	for _, obj := range s.objects[:s.fixed] {
		// The history slot holds a runner-local tuple ID in an int.
		if obj.base == s.historyAddr {
			continue
		}
		for i := range obj.size {
			_, typ := fieldAt(obj.elem, i%width(obj.elem))
			if !comparableWord(typ) {
				continue
			}
			addr := obj.base + i
			x, y := s.display(typ, s.load(addr)), other.display(typ, other.load(addr))
			if x != y {
				return fmt.Sprintf("setup word %d (%s versus %s)", addr, x, y)
			}
		}
	}
	return ""
}

// comparableWord reports whether two runners store equal values of t as
// comparable words. Addresses and packed values differ between them, and so
// do the handles in timers.
func comparableWord(t types.Type) bool {
	if k, ok := specialKind(t); ok {
		return k == traceScalar && !isSpecial(t, "time", "Timer")
	}
	basic, ok := t.Underlying().(*types.Basic)
	return ok && basic.Kind() != types.UnsafePointer
}
