package model

import (
	"fmt"
	"go/types"
	"slices"
)

// The reference runner deliberately copies the full heap and every
// stack. Each transition gets a fresh ID even when it returns to a
// previous configuration. It shares instruction semantics with the VM.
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

func (s *image) record() State {
	id := State(len(s.images))
	s.images = append(s.images, s)
	return id
}

// Compare externally visible behavior on every prefix, including paths
// that would normally stop at a previously visited optimized state.
// Heap addresses and intern IDs are private to each runner.
func (s *image) difference(other *image) string {
	if s.failure != other.failure {
		return fmt.Sprintf("failure %q versus %q", s.failure, other.failure)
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
		for i := range obj.size {
			_, typ := field(obj.elem, i%width(obj.elem))
			if _, ok := typ.Underlying().(*types.Basic); !ok {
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
