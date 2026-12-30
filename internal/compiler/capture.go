package compiler

import (
	"fmt"
	"go/types"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// One closure body can be registered several times. Resolve each
// capture after setup, when even pointers assigned late are known.
func (s *initializer) bind() error {
	actors := make([]closure, len(s.entries))
	for i, e := range s.entries {
		actors[i] = e.closure
	}
	checks := make([]closure, len(s.checks))
	for i, e := range s.checks {
		checks[i] = e.closure
	}
	if err := s.bindClosures(actors); err != nil {
		return err
	}
	return s.bindClosures(checks)
}

func (s *initializer) bindClosures(list []closure) error {
	seen := map[*ssa.Function]bool{}
	for _, body := range list {
		fn := body.fn
		if seen[fn] {
			continue
		}
		seen[fn] = true
		for i, dst := range fn.FreeVars {
			bindings := make([]*cell, len(list))
			for id, e := range list {
				if e.fn == fn {
					if len(e.captures) != len(fn.FreeVars) {
						return at(fn, dst.Pos(), "missing registration binding")
					}
					bindings[id] = e.captures[i]
				}
			}
			v := s.project(bindings, 0)
			if v == nil {
				return at(fn, dst.Pos(), "need fixed closure captures")
			}
			s.cells[dst] = v
		}
	}
	return nil
}

// Fold identical addresses before descending into records. A shared
// field then stays a single field even if only one pair of actors
// aliases it. Different addresses select a slot by actor index.
func (s *initializer) project(cells []*cell, depth int) *cell {
	if depth > 64 {
		return nil
	}
	var first *cell
	same := true
	for _, v := range cells {
		if v == nil {
			continue
		}
		if first == nil {
			first = v
		}
		if !types.Identical(first.typ, v.typ) {
			return nil
		}
		same = same && first == v
	}
	if same && first.body.fn == nil && (first.target == nil || first.target.body.fn == nil) {
		return first
	}
	result := &cell{typ: first.typ}
	child := func(get func(*cell) *cell) *cell {
		next := make([]*cell, len(cells))
		for i, v := range cells {
			if v == nil {
				continue
			}
			next[i] = get(v)
			if next[i] == nil {
				return nil
			}
		}
		return s.project(next, depth+1)
	}
	switch {
	case first.ch != nil:
		// The same closure can capture a fresh channel on each trip
		// through a setup loop. Preserve the binding for each registration.
		result.ch = &channel{elem: first.ch.elem, bindings: make([]*channel, len(cells))}
		for i, v := range cells {
			if v == nil {
				v = first
			}
			if v.ch == nil || v.ch.id < 0 || len(v.ch.bindings) != 0 {
				return nil
			}
			result.ch.bindings[i] = v.ch
		}
	case first.body.fn != nil:
		fn := first.body.fn
		for _, v := range cells {
			if v != nil && v.body.fn != fn {
				if s.boundTry(fn) {
					return s.projectTry(cells, first)
				}
				// For different capture-free functions the registration
				// itself supplies the selector. No environment is shared.
				result.byActor = make([]*ssa.Function, len(cells))
				for id, binding := range cells {
					if binding == nil {
						binding = first
					}
					f := binding.body.fn
					if f == nil || len(f.FreeVars) != 0 || f.Signature.Variadic() || functionPackage(f) != s.pkg || s.replacements[f] != nil || s.intrinsic != nil && s.intrinsic(f) {
						return nil
					}
					result.byActor[id] = f
				}
				return result
			}
		}
		for i, dst := range fn.FreeVars {
			selected := child(func(v *cell) *cell { return v.body.captures[i] })
			if selected == nil || s.cells[dst] != nil && s.cells[dst] != selected {
				return nil
			}
			s.cells[dst] = selected
		}
		result.body = first.body
	case first.target != nil:
		result.target = child(func(v *cell) *cell { return v.target })
		if result.target == nil {
			return nil
		}
	case first.locker != nil:
		mu := child(func(v *cell) *cell {
			if v.locker == nil {
				return nil
			}
			return v.locker.target
		})
		if !s.isLocker(mu) || !s.indexCapture(result, cells) {
			return nil
		}
		s.bindLocker(result)
		result.locker.target = mu
	case len(first.members) > 0:
		// Different slices can share a backing but start at different
		// positions. Project their constant elements like record fields.
		// Keep the result without a backing for dynamic reslices.
		if first.array {
			view, ok := first.typ.Underlying().(*types.Slice)
			if !ok || !scalar(view.Elem()) || len(first.members) > 64 {
				return nil
			}
		}
		for i := range first.members {
			v := child(func(v *cell) *cell {
				if len(v.members) != len(first.members) {
					return nil
				}
				return v.member(i)
			})
			if v == nil {
				return nil
			}
			result.members = append(result.members, v)
		}
	case first.backing != nil && scalar(first.typ):
		var expr strings.Builder
		fmt.Fprintf(&expr, "*([...]*%s{", first.typ.Underlying())
		for i, v := range cells {
			if v == nil {
				continue
			}
			if v.backing == nil || v.backing.field == "" || v.indexValue != nil {
				return nil
			}
			v.backing.indices = ^uint(0)
			fmt.Fprintf(&expr, "%d:&%s,", i, v.reference())
		}
		expr.WriteString("}[id])")
		result.selection = expr.String()
	case scalar(first.typ), s.mutex.typ != nil && types.Identical(first.typ, s.mutex.typ), s.isRW(first.typ):
		if !s.indexCapture(result, cells) {
			return nil
		}
	default:
		return nil
	}
	return result
}

func (s *initializer) indexCapture(result *cell, cells []*cell) bool {
	table := s.table(result.typ)
	indices := make([]string, len(cells))
	for i, v := range cells {
		indices[i] = "0"
		if v != nil {
			index, ok := table.slots[v]
			if !ok {
				return false
			}
			indices[i] = strconv.Itoa(index)
		}
	}
	result.field = table.name + "[[...]int{" + strings.Join(indices, ",") + "}[id]]"
	return true
}

// Group only the types requiring indexed access. The ordinary cells
// still describe initialization, changes and direct aliases.
type captureTable struct {
	name  string
	typ   types.Type
	slots map[*cell]int
}

func (s *initializer) table(t types.Type) *captureTable {
	for _, table := range s.tables {
		if types.Identical(t, table.typ) {
			return table
		}
	}
	table := &captureTable{name: fmt.Sprintf("T%d", len(s.tables)), typ: t, slots: map[*cell]int{}}
	for _, v := range s.shared {
		if types.Identical(t, v.typ) {
			n := len(table.slots)
			table.slots[v] = n
			v.field = fmt.Sprintf("%s[%d]", table.name, n)
			v.indexed = true
		}
	}
	s.tables = append(s.tables, table)
	return table
}

// A shared RWMutex can supply both try methods to the same registration
// helper. Reserve the writer phases, then skip them for the readers.
func (s *initializer) projectTry(cells []*cell, first *cell) *cell {
	if len(first.body.captures) != 1 || len(cells) != len(s.entries) {
		return nil
	}
	mu := first.body.captures[0]
	if mu == nil || !s.isRW(mu.typ) {
		return nil
	}
	var writer closure
	var readers []string
	for i, v := range cells {
		if v == nil {
			continue
		}
		if !s.boundTry(v.body.fn) || len(v.body.captures) != 1 || v.body.captures[0] != mu {
			return nil
		}
		switch v.body.fn.Object() {
		case s.rw.tryRead:
			readers = append(readers, fmt.Sprintf("%d:true", i))
		case s.rw.tryWrite:
			writer = v.body
		default:
			return nil
		}
	}
	if writer.fn == nil || len(readers) == 0 {
		return nil
	}
	dst := writer.fn.FreeVars[0]
	if s.cells[dst] != nil && s.cells[dst] != mu {
		return nil
	}
	s.cells[dst] = mu
	return &cell{typ: first.typ, body: writer, tryReaders: fmt.Sprintf("[%d]bool{%s}[id]", len(cells), strings.Join(readers, ","))}
}
