package schedtest

import (
	"go/token"
	"go/types"
	"slices"

	"github.com/loov/schedtest/internal/lane"
)

// number returns the fact of a constant.
func (c *laneScan) number(n int64) *lane.Fact {
	return c.Intern(lane.Fact{Values: slices.Repeat([]int64{n}, c.width())})
}

// same reports whether every actor has the same value.
func same(vals []int64) bool {
	for _, x := range vals {
		if x != vals[0] {
			return false
		}
	}
	return len(vals) > 0
}

// split returns a struct or an array as the parts that its fields and elements
// hold, so that a read of one of them finds what is known of it.
func (c *laneScan) split(f *lane.Fact, t types.Type) *lane.Fact {
	n := width(t)
	if n < 2 {
		return f
	}
	var parts []lane.Part
	leaves(t, 0, func(at int64, t types.Type) {
		for i := at; i < at+width(t); i++ {
			p := f.Part(i)
			if p == nil {
				p = c.Clean
			}
			if f.Values != nil {
				vals := make([]int64, len(f.Values))
				for k, id := range f.Values {
					vals[k] = c.values[id][i]
				}
				p = c.known(vals, t)
			}
			parts = append(parts, lane.Part{At: i, Fact: c.WithPosition(p, f)})
		}
	})
	return c.Intern(lane.Fact{Parts: parts})
}

// leaves calls visit for each value in t that is no struct or array, with its
// position after at.
func leaves(t types.Type, at int64, visit func(at int64, t types.Type)) {
	switch u := t.Underlying().(type) {
	case *types.Struct:
		if !opaqueType(t) {
			for field := range u.Fields() {
				leaves(field.Type(), at, visit)
				at += width(field.Type())
			}
			return
		}
	case *types.Array:
		for i := range u.Len() {
			leaves(u.Elem(), at+i*width(u.Elem()), visit)
		}
		return
	}
	visit(at, t)
}

// calculate evaluates an integer operation on what the actors hold, or reports
// false.
func calculate(op token.Token, a, b []int64, t types.Type) ([]int64, bool) {
	out := make([]int64, len(a))
	for i := range a {
		x, y := a[i], b[i]
		switch op {
		case token.ADD:
			x += y
		case token.SUB:
			x -= y
		case token.MUL:
			x *= y
		case token.XOR:
			x ^= y
		case token.QUO, token.REM:
			if y <= 0 || x < 0 {
				return nil, false
			}
			if op == token.QUO {
				x /= y
			} else {
				x %= y
			}
		default:
			return nil, false
		}
		// Small numbers have the same value in every integer type.
		if x < 0 || x > 127 {
			return nil, false
		}
		out[i] = x
	}
	return out, hasInfo(t, types.IsInteger)
}

// comparison reports whether op compares two values.
func comparison(op token.Token) bool {
	switch op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		return true
	}
	return false
}
