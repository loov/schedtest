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
	if s.misused != other.misused {
		return fmt.Sprintf("disagreement on API misuse for %q", s.failure)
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
	if s.comparisons == nil && len(s.fixed) != 0 {
		last := s.fixed[len(s.fixed)-1]
		s.comparisons = make([]wordComparison, last.base+last.size)
		for _, obj := range s.fixed {
			// The history slot holds a runner-local tuple ID in an int.
			if obj.base != s.historyAddr {
				comparisonLayout(s.comparisons[obj.base:obj.base+obj.size], obj.elem)
			}
		}
	}
	for i, kind := range s.comparisons {
		if kind == skipWord {
			continue
		}
		addr := int64(i)
		x, y := s.load(addr), other.load(addr)
		switch kind {
		case compareAssertion:
			if x == 0 && y == 0 || x != 0 && y != 0 && s.assertions[x-1].same(other.assertions[y-1]) {
				continue
			}
		case compareTime:
			if (x < timeSplit) == (y < timeSplit) && s.instant(x) == other.instant(y) {
				continue
			}
		case compareComplex:
			if slices.Equal(s.values[x], other.values[y]) {
				continue
			}
		case compareText:
			if s.text[x] == other.text[y] {
				continue
			}
		case compareBool:
			if (x != 0) == (y != 0) {
				continue
			}
		default:
			if x == y {
				continue
			}
		}
		obj := s.fixed[objectIndex(s.fixed, addr)]
		_, typ := fieldAt(obj.elem, (addr-obj.base)%width(obj.elem))
		return fmt.Sprintf("setup word %d (%s versus %s)", addr, s.display(typ, x), other.display(typ, y))
	}
	return ""
}

// wordComparison records how to compare a setup word across runners.
// Addresses and packed IDs have meaning only within their own runner.
type wordComparison byte

const (
	skipWord wordComparison = iota
	compareScalar
	compareAssertion
	compareTime
	compareText
	compareComplex
	compareBool
)

// comparisonLayout fills the comparison for each word occupied by repeated
// values of t. Only a mismatch needs the field path and the printed values.
func comparisonLayout(dst []wordComparison, t types.Type) {
	if len(dst) == 0 {
		return
	}
	// Named basic types such as time.Duration still carry plain values.
	if _, basic := t.Underlying().(*types.Basic); !basic && special(t) != "" {
		if k, ok := specialKind(t); !ok || k != traceScalar {
			return
		}
		dst[0] = compareScalar
		if isSpecial(t, "time", "Time") {
			dst[0] = compareTime
		} else if isSpecial(t, "runtime", "TypeAssertionError") {
			dst[0] = compareAssertion
		}
	} else {
		switch u := t.Underlying().(type) {
		case *types.Struct:
			at := 0
			for f := range u.Fields() {
				end := min(len(dst), at+int(width(f.Type())))
				comparisonLayout(dst[at:end], f.Type())
				at = end
			}
		case *types.Array:
			comparisonLayout(dst, u.Elem())
			return
		case *types.Basic:
			switch {
			case u.Kind() == types.UnsafePointer:
				return
			case u.Info()&types.IsComplex != 0:
				dst[0] = compareComplex
			case u.Info()&types.IsString != 0:
				dst[0] = compareText
			case u.Info()&types.IsBoolean != 0:
				dst[0] = compareBool
			default:
				dst[0] = compareScalar
			}
		default:
			return
		}
	}
	for i := int(width(t)); i < len(dst); {
		i += copy(dst[i:], dst[:i])
	}
}
