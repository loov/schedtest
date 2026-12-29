package ssac

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"math"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// An acyclic actor executes each allocation at most once. Its
// private slots follow the shared fields in the address space. A slot
// number only has meaning within the current actor, so a private
// reference must never escape into shared storage.
type backing struct {
	id, size int
	elem     types.Type
}

func (b backing) name() string { return "data" + strconv.Itoa(b.id) }

// A slice can retain its original storage or move into any subsequent
// append site. Only the selected backing belongs in a snapshot.
type origins struct {
	slots  []int
	bound  int // upper bound on capacity
	length int // upper bound on the number of initialized elements
}

type layout struct {
	tables     map[ssa.Instruction]*table
	shared     int
	largest    int
	refs       map[ssa.Value]origins
	alloc      map[ssa.Value]backing
	private    []backing
	locals     map[ssa.Value]backing
	copies     map[ssa.Instruction]backing // source and destination of private array copies
	scalars    map[ssa.Value]int           // addresses of setup fields, materialized on return
	recordRows records
	rows       records // dynamically selected rows keyed by their SSA address
}

func (e *emitter) scalarCapture(b *body, v ssa.Value) (int, bool) {
	id, ok := b.captures[v]
	ptr, pointer := v.Type().(*types.Pointer)
	return id, ok && pointer && e.setupScalar(id) && types.Identical(ptr.Elem(), e.types[id])
}

func builtin(c *ssa.Call) string {
	if fn, ok := c.Call.Value.(*ssa.Builtin); ok {
		return fn.Name()
	}
	return ""
}

func (e *emitter) layout(b *body) *layout {
	l := &layout{tables: b.tables, shared: len(e.types), refs: map[ssa.Value]origins{}, alloc: map[ssa.Value]backing{}}
	for _, t := range e.types {
		if a, ok := t.(*types.Array); ok {
			l.largest = max(l.largest, int(a.Len()))
		}
	}
	if b.end == 0 && len(b.views) == 0 && !e.edges {
		return l
	}
	// Leave the scalar and constant-array fast path alone unless the
	// actor needs references in its registers.
	enabled := e.edges || b.elementArgs || len(b.views) > 0
	for _, ins := range b.code {
		switch x := ins.(type) {
		case *ssa.Alloc, *ssa.Slice, *ssa.MakeSlice:
			enabled = true
		case *ssa.IndexAddr:
			if b.records[x.X] != nil {
				enabled = true
			}
			for _, live := range b.live {
				if live[x] {
					enabled = true
				}
			}
		}
	}
	if !enabled {
		return l
	}
	for v, id := range b.captures {
		if a, ok := e.types[id].(*types.Array); ok {
			l.refs[v] = origins{[]int{id}, int(a.Len()), int(a.Len())}
		} else if _, ok := e.scalarCapture(b, v); ok && b.elementArgs {
			// Direct loads and stores still name the field without a
			// register. Only a returned pointer needs a saved address.
			if l.scalars == nil {
				l.scalars = make(map[ssa.Value]int)
			}
			l.scalars[v] = id
		}
	}
	// Cap the experiment's frame size. Larger or unbounded allocations
	// need general heap storage.
	const maxElements = 1 << 16
	reserve := func(v ssa.Value, n int64, elem types.Type) backing {
		// Nodes have a single object per slot. Arrays and slices
		// may contain pointers to them, never inline node values.
		valid := e.element(elem)
		if a, ok := v.(*ssa.Alloc); ok && e.nodeIndex(elem) >= 0 {
			valid = e.published[v] != nil && types.Identical(a.Type().(*types.Pointer).Elem(), elem)
		}
		if n < 0 || n > maxElements || !valid || pointerDepth(elem) > 0 && e.published[v] == nil {
			fail(b.fn, v.(ssa.Instruction), "unsupported or unbounded backing")
		}
		slot := backing{l.shared + len(l.private), int(n), elem}
		if site := e.published[v]; site != nil {
			if e.sizing {
				if n*int64(len(e.labels)) > maxElements {
					fail(b.fn, v.(ssa.Instruction), "published backing too large")
				}
				site.size = max(site.size, int(n))
			}
			slot = *site
		} else {
			l.private = append(l.private, slot)
		}
		l.alloc[v] = slot
		l.refs[v] = origins{[]int{slot.id}, slot.size, slot.size}
		return slot
	}
	for _, ins := range b.code {
		source := func(v ssa.Value) origins {
			// A return may forward a frame parameter before the
			// shared registers have been assigned. Follow the actual
			// argument of this invocation back to its original index.
			for {
				slot, ok := v.(*returnSlot)
				if !ok || !indexedAddress(slot) {
					break
				}
				v = slot.inputs[0]
			}
			if id, ok := l.scalars[v]; ok {
				return origins{[]int{id}, 1, 1}
			}
			r, ok := l.refs[v]
			if !ok {
				fail(b.fn, ins, "unknown backing array")
			}
			return r
		}
		if v, ok := ins.(ssa.Value); ok {
			_, slice := v.Type().(*types.Slice)
			if result := b.results[v]; result != nil && (elementPointer(v.Type()) || slice) {
				if slot, ok := result.(*returnSlot); ok {
					var targets origins
					for _, input := range slot.inputs {
						targets.include(source(input))
					}
					l.refs[slot] = targets
				}
				l.refs[v] = source(result)
				continue
			}
			if _, slice := v.Type().Underlying().(*types.Slice); slice {
				if _, plain := v.Type().(*types.Slice); !plain {
					fail(b.fn, ins, "named slice type")
				}
			}
		}
		switch x := ins.(type) {
		case *ssa.Phi:
			_, ptr := x.Type().(*types.Pointer)
			_, slice := x.Type().(*types.Slice)
			if !ptr && !slice {
				continue
			}
			if ptr && !e.element(x.Type()) {
				fail(b.fn, x, "unsupported pointer join")
			}
			var r origins
			for _, edge := range x.Edges {
				if c, ok := edge.(*ssa.Const); ok && c.IsNil() && ptr {
					continue
				}
				r.include(source(edge))
			}
			l.refs[x] = r
		case *ssa.Lookup:
			if m := b.tables[x]; m != nil && m.targets != nil {
				l.refs[x] = *m.targets
			}
		case *ssa.UnOp:
			if r, ok := b.views[x.X]; ok {
				if r.id < 0 {
					l.refs[x] = r.initial()
				} else {
					l.refs[x] = r.targets
				}
			} else if ptr, ok := x.Type().(*types.Pointer); ok && e.edges {
				if id, captured := b.captures[x.X]; !captured || !e.nodeRoot(id) {
					source(x.X)
				}
				l.refs[x] = e.targets(ptr.Elem())
			}
		case *ssa.Alloc:
			a, ok := x.Type().(*types.Pointer).Elem().(*types.Array)
			if !ok {
				if e.published[x] != nil {
					reserve(x, 1, x.Type().(*types.Pointer).Elem())
					continue
				}
				if scalarLocal(x) && b.end != 0 {
					if l.locals == nil {
						l.locals = map[ssa.Value]backing{}
					}
					l.locals[x] = reserve(x, 1, x.Type().(*types.Pointer).Elem())
					continue
				}
				fail(b.fn, x, "need an array allocation")
			}
			reserve(x, a.Len(), a.Elem())
		case *ssa.Store:
			l.arrayCopy(x)
		case *ssa.MakeSlice:
			c, ok := x.Cap.(*ssa.Const)
			if !ok {
				fail(b.fn, x, "dynamic allocation capacity")
			}
			n, ok := integerValue(c)
			if !ok {
				fail(b.fn, x, "invalid allocation capacity")
			}
			reserve(x, n, x.Type().Underlying().(*types.Slice).Elem())
		case *ssa.Slice:
			r := source(x.X)
			// A two-index high bound limits length only. Reslicing can
			// still expose every element through the original capacity.
			if n, ok := staticIndex(x.Max); ok {
				r.bound = min(n, r.bound)
			}
			if x.High != nil {
				r.length = r.bound
				if n, ok := staticIndex(x.High); ok {
					r.length = min(n, r.bound)
				}
			}
			if low, ok := staticIndex(x.Low); ok {
				r.bound = max(r.bound-low, 0)
				r.length = max(r.length-low, 0)
			}
			l.refs[x] = r
		case *ssa.FieldAddr:
			if rows := l.recordRows[x.X]; rows != nil {
				r := origins{bound: 1, length: 1}
				for _, row := range rows.fields {
					r.slots = append(r.slots, row.fields[x.Field].slot)
				}
				l.refs[x] = r
				continue
			}
			e.fieldOwner(b, x)
			l.refs[x] = source(x.X)
		case *ssa.IndexAddr:
			if rows := b.records[x.X]; rows != nil {
				l.bindRows(b, x, rows)
			} else {
				l.refs[x] = source(x.X)
			}
		case *ssa.Call:
			if b.builtins[x] != nil || b.tables[x] != nil {
				continue
			}
			args := x.Call.Args
			switch builtin(x) {
			case "append", "copy":
				if b.end == 0 {
					fail(b.fn, x, "mutation in invariant")
				}
				if len(args) != 2 {
					fail(b.fn, x, "expected two slice operands")
				}
				dst, src := source(args[0]), source(args[1])
				if builtin(x) == "append" {
					if dst.bound > maxElements || src.bound > maxElements {
						fail(b.fn, x, "unbounded append")
					}
					length := dst.length + src.length
					n := growthBound(dst.bound, length)
					slot := reserve(x, int64(n), x.Type().Underlying().(*types.Slice).Elem())
					// A previous actor can already have grown at this site.
					ids := dst.slots
					if !slices.Contains(ids, slot.id) {
						ids = append(ids[:len(ids):len(ids)], slot.id)
					}
					l.refs[x] = origins{slots: ids, bound: max(dst.bound, n), length: length}
				}
			case "len", "cap":
				if _, ok := args[0].Type().Underlying().(*types.Slice); !ok {
					fail(b.fn, x, "expected slice")
				}
				source(args[0])
			case "":
			default:
				fail(b.fn, x, "unsupported builtin")
			}
		}
	}
	l.checkRecordRows(b)
	l.checkLocals(b)
	return l
}

func scalarRow(t types.Type) bool {
	a, ok := t.(*types.Array)
	return ok && scalar(a.Elem())
}

// A whole shared row is a value at load time. Keep that value even
// when the source changes before the store. A dynamic address names
// one row, while its reduction mask covers all reachable rows.
func (l *layout) sharedRow(e *emitter, b *body, v ssa.Value) bool {
	if l.rows[v] != nil {
		return true
	}
	id, ok := b.captures[v]
	a := indexedArray(v.Type())
	return ok && a != nil && scalarRow(a) && types.Identical(a, e.types[id])
}

// Copy scalar arrays by value. The load must keep the original value
// even if a later assignment changes the source. Both addresses name
// whole private backings, so neither operation touches shared storage.
func (l *layout) arrayCopy(store *ssa.Store) {
	load, ok := store.Val.(*ssa.UnOp)
	if !ok || load.Op != token.MUL {
		return
	}
	a, ok := load.Type().(*types.Array)
	if !ok || !scalar(a.Elem()) || onlyUser(load) != store {
		return
	}
	src, from := l.alloc[load.X]
	dst, to := l.alloc[store.Addr]
	if !from || !to || src.id < l.shared || dst.id < l.shared {
		return
	}
	if l.copies == nil {
		l.copies = make(map[ssa.Instruction]backing)
	}
	l.copies[load], l.copies[store] = src, dst
}

// growthBound sizes only the fresh backing. On that path the old
// capacity must be strictly smaller than the resulting length. On
// reuse the result keeps its original capacity, even for an empty
// append, so callers must retain that bound for future reslicing.
func growthBound(capacity, length int) int {
	return max(length, 2*min(capacity, length-1))
}

// Generic instantiation can leave an integral float or complex
// constant behind an integer SSA type. Int64Val requires an Int.
func integerValue(c *ssa.Const) (int64, bool) {
	t, ok := c.Type().Underlying().(*types.Basic)
	if !ok || t.Info()&types.IsInteger == 0 || c.Value == nil {
		return 0, false
	}
	return constant.Int64Val(constant.ToInt(c.Value))
}

func staticIndex(v ssa.Value) (int, bool) {
	c, ok := v.(*ssa.Const)
	if !ok {
		return 0, false
	}
	n, ok := integerValue(c)
	return int(n), ok && n >= 0 && n <= math.MaxInt
}

// A saved offset is relative to the whole array even for a short
// subslice. Include the one-past-end position of a zero-length slice,
// every backing ID and the shared/private cutoff used by the journal.
func (l *layout) limit() int {
	largest := max(l.largest, l.shared+len(l.private))
	for _, r := range l.refs {
		largest = max(largest, r.bound)
	}
	return largest
}

func word(largest int) string {
	switch {
	case largest <= math.MaxUint8:
		return "uint8"
	case largest <= math.MaxUint16:
		return "uint16"
	default:
		return "int"
	}
}

func (l *layout) publishedArray(v ssa.Value) bool {
	slot, ok := l.alloc[v]
	if !ok || slot.id >= l.shared {
		return false
	}
	ptr, ok := v.Type().(*types.Pointer)
	if !ok {
		return false
	}
	_, array := ptr.Elem().(*types.Array)
	return array
}

func (l *layout) address(v ssa.Value, arg func(ssa.Value) string) string {
	if ptr, ok := v.Type().Underlying().(*types.Pointer); ok {
		if _, ok := ptr.Elem().Underlying().(*types.Array); ok && !l.publishedArray(v) && l.rows[v] == nil {
			return Fragment("(@addrSSA{base:%d})", l.refs[v].slots[0])
		}
	}
	return "a" + arg(v)
}

func (l *layout) array(id int) string {
	if id < l.shared {
		return fmt.Sprintf("s.W%d", id)
	}
	return l.private[id-l.shared].name()
}

func (l *layout) frameType(v ssa.Value) string {
	if isTime(v.Type()) {
		return pattern("@st.ModelTime")
	}
	if l.recordRows[v] != nil {
		return "int"
	}
	if a, ok := v.(*ssa.MakeMap); ok {
		return l.tables[a].name()
	}
	if it, ok := v.(*ssa.Range); ok {
		return l.tables[it].cursor()
	}
	if _, ok := l.refs[v]; ok {
		if _, slice := v.Type().Underlying().(*types.Slice); slice {
			return pattern("@sliceSSA")
		}
		return pattern("@addrSSA")
	}
	if t := v.Type().Underlying(); scalar(t) {
		return t.String()
	}
	return v.Type().String()
}

// Save backing data only while some live operand points to it. Dead
// private bytes would otherwise keep equivalent schedules apart.
func (b *body) liveBacking(e *emitter, g gate, id int) string {
	for _, slot := range g.arrays {
		if slot == id {
			return "true"
		}
	}
	var tests []string
	for _, v := range g.live {
		if slices.Contains(b.layout.refs[v].slots, id) {
			tests = append(tests, fmt.Sprintf("a%s.base==%d", b.names[v], id))
		}
	}
	if b.stack != nil && g.caller != nil {
		if held := b.stack.holds(e, b, id); held != "" {
			tests = append(tests, held)
		}
	}
	return strings.Join(tests, "||")
}

func (l *layout) decode(e *emitter, v ssa.Value, name, saved string) {
	r, ok := l.refs[v]
	if !ok {
		e.line("%s=%s", name, saved)
		return
	}
	_, slice := v.Type().Underlying().(*types.Slice)
	if slice {
		e.line("a%s=%s.addr", name, saved)
	} else {
		e.line("a%s=%s", name, saved)
	}
	e.line("switch a%s.base{", name)
	if e.edges && !slice {
		e.line("case @nilSSA:%s=nil", name)
	}
	for _, id := range r.slots {
		if slice {
			e.line("case %d: %s=%s[a%s.off:a%s.off+%s.n:a%s.off+%s.limit]", id, name, l.array(id), name, name, saved, name, saved)
		} else if e.setupScalar(id) {
			e.line("case %d: %s=&s.W%d", id, name, id)
		} else if ptr, ok := v.Type().(*types.Pointer); ok && id < l.shared && types.Identical(ptr.Elem(), e.types[id]) {
			e.line("case %d: %s=&%s", id, name, l.array(id))
		} else if l.publishedArray(v) {
			e.line("case %d: %s=(%s)(%s[a%s.off:])", id, name, e.nativeType(v.Type()), l.array(id), name)
		} else {
			e.line("case %d: %s=&%s[a%s.off]", id, name, l.array(id), name)
		}
	}
	e.line("default:panic(\"invalid saved backing\")}")
}

func (l *layout) save(e *emitter, v ssa.Value, name string) {
	e.line("%s:%s,", name, l.encode(v, name))
}

func (l *layout) encode(v ssa.Value, name string) string {
	if _, ok := l.refs[v]; !ok {
		return name
	}
	if _, slice := v.Type().Underlying().(*types.Slice); slice {
		return Fragment("@sliceSSA{a%s,@wordSSA(len(%s)),@wordSSA(cap(%s))}", name, name, name)
	}
	return "a" + name
}

func (l *layout) access(g *gate, v ssa.Value, write bool) {
	for _, id := range l.refs[v].slots {
		if id < l.shared {
			if write {
				g.write |= 1 << id
			} else {
				g.read |= 1 << id
			}
		}
	}
}

// touch covers every element in a bulk write, even if an earlier
// scalar store has already switched the journal to sparse updates.
func (l *layout) touch(e *emitter, addr, start, n string) {
	e.line("if j!=nil && %s.base<%d{for k:=range %s{j.Touch(int(%s.base),int(%s.off)+(%s)+k)}}", addr, l.shared, n, addr, addr, start)
}

func (l *layout) call(e *emitter, g *gate, x *ssa.Call, arg func(ssa.Value) string) {
	args := x.Call.Args
	result, dst := arg(x), arg(args[0])
	switch op := builtin(x); op {
	case "len", "cap":
		e.line("%s=%s(%s)", result, op, dst)
	case "copy", "append":
		src := arg(args[1])
		l.access(g, args[1], false)
		l.access(g, args[0], true)
		if op == "copy" {
			e.line("%s=copy(%s,%s)", result, dst, src)
			l.touch(e, "a"+dst, "0", result)
			return
		}
		l.access(g, args[0], false)
		e.line("if len(%s)<=cap(%s)-len(%s){", src, dst, dst)
		e.line("a%s=a%s", result, dst)
		l.touch(e, "a"+dst, "len("+dst+")", "len("+src+")")
		e.line("%s=append(%s,%s...)", result, dst, src)
		e.line("}else{")
		// The model doubles capacity unless the requested length is larger.
		e.line("n:=len(%s)+len(%s)", dst, src)
		data := l.fresh(e, g, x, result)
		if slot := l.alloc[x]; slot.id < l.shared {
			g.write |= 1 << slot.id
			l.touch(e, "a"+result, "0", "n")
		}
		e.line("%s=%s[:n:max(n,2*cap(%s))]", result, data, dst)
		e.line("copy(%s,%s);copy(%s[len(%s):],%s)", result, dst, result, dst, src)
		e.line("}")
	default:
		panic("unhandled slice builtin")
	}
}

func (l *layout) source(v ssa.Value, arg func(ssa.Value) string) string {
	if _, ok := v.Type().Underlying().(*types.Pointer); ok && !l.publishedArray(v) && l.rows[v] == nil {
		return l.array(l.refs[v].slots[0])
	}
	return arg(v)
}

func (l *layout) slice(e *emitter, x *ssa.Slice, arg func(ssa.Value) string) {
	low, high, limit := "0", "", ""
	if x.Low != nil {
		low = runtimeOperand(x.Low, arg)
	}
	if x.High != nil {
		high = runtimeOperand(x.High, arg)
	}
	if x.Max != nil {
		limit = ":" + runtimeOperand(x.Max, arg)
	}
	e.line("%s=%s[%s:%s%s]", arg(x), l.source(x.X, arg), low, high, limit)
	e.line("a%s=%s;a%s.off+=@wordSSA(%s)", arg(x), l.address(x.X, arg), arg(x), low)
}

func (l *layout) index(e *emitter, x *ssa.IndexAddr, arg func(ssa.Value) string) {
	if rows := l.rows[x]; rows != nil {
		l.decode(e, x, arg(x), Fragment("@addrSSA{base:@wordSSA(%d+int(%s))}", rows.slot, runtimeOperand(x.Index, arg)))
		return
	}
	e.line("%s=&%s[%s]", arg(x), l.source(x.X, arg), runtimeOperand(x.Index, arg))
	e.line("a%s=%s;a%s.off+=@wordSSA(%s)", arg(x), l.address(x.X, arg), arg(x), runtimeOperand(x.Index, arg))
}
