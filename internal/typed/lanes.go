package typed

import (
	"go/types"
	"slices"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

type lanes struct {
	first, count int
	inferred     bool
	columns      []*cell
}

// A lane declaration is also a claim for Verify to test. Retain the
// actor range even when an observer makes every position distinct.
func (s *initializer) declareLanes(x *ssa.Call, infer bool) error {
	args := x.Call.Args
	if len(args) != 3 || !s.scenario[args[0]] {
		return at(x.Parent(), x.Pos(), "need a lane declaration on the scenario")
	}
	first := s.bound(args[1], -1)
	n := -1
	var column *cell
	if infer {
		n = s.bound(args[2], -1)
	} else {
		column = s.cells[args[2]]
		if column == nil || !column.array || column.offset != 0 || len(column.members) != cap(column.members) {
			return at(x.Parent(), x.Pos(), "need a full lane slice")
		}
		n = len(column.members)
	}
	if first < 0 || n < 2 || n > 64 || first > len(s.entries)-n {
		return at(x.Parent(), x.Pos(), "need 2..64 registered lanes")
	}
	if s.lanes == nil {
		s.lanes = &lanes{first: first, count: n, inferred: infer}
	} else if infer || s.lanes.inferred || s.lanes.first != first || s.lanes.count != n {
		return at(x.Parent(), x.Pos(), "incompatible lane ranges")
	}
	if column != nil {
		if slices.ContainsFunc(s.lanes.columns, func(v *cell) bool { return v.members[0] == column.members[0] }) {
			return at(x.Parent(), x.Pos(), "duplicate lane column")
		}
		s.lanes.columns = append(s.lanes.columns, column)
	}
	return nil
}

func (s *initializer) laneCall(x *ssa.Call, method types.Object) (bool, error) {
	if method == nil {
		return false, nil
	}
	switch method {
	case s.laneDeclaration:
		return true, s.declareLanes(x, false)
	case s.inferLanes:
		return true, s.declareLanes(x, true)
	}
	return false, nil
}

func (c *compiler) bindLanes(src *fixed.Source) {
	if c.lanes == nil {
		return
	}
	src.Line("m.Canonical=func(w @worldSSA)@worldSSA{return w}")
	src.Line("m.Representative=func(w @worldSSA,id int)bool{return true}")
	src.Line("@st.BindLanes(&m,%d,%d,nil,nil)", c.lanes.first, c.lanes.count)
}
