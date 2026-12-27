// Package ssac contains the fixed-layout experiment for the compiled SSA
// backend. It emits Go into a temporary test overlay.
package ssac

import (
	"fmt"
	"go/constant"
	"go/format"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ssa"
)

type emitter struct {
	strings.Builder
	root         *ssa.Function
	fields       map[ssa.Value]int
	types        []types.Type
	headers      []*viewCell
	published    map[ssa.Value]*backing
	sites        []*backing
	sizing       bool
	edges        bool
	nodes        []*types.Named
	initialEdges []initialEdge
	actor, check *body
	labels       []string
	checkSite    string
	checkRead    uint64
	entrySite    string
}

type body struct {
	fn       *ssa.Function
	captures map[ssa.Value]int
	views    map[ssa.Value]*viewCell
}

func (e *emitter) line(s string, args ...any) { fmt.Fprintf(&e.Builder, s+"\n", args...) }

func site(fn *ssa.Function, p token.Pos) string {
	if !p.IsValid() {
		p = fn.Pos()
	}
	pos := fn.Prog.Fset.Position(p)
	return fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
}

type unsupported string

func fail(fn *ssa.Function, ins ssa.Instruction, reason string) {
	p := fn.Pos()
	if ins != nil {
		p = ins.Pos()
	}
	panic(unsupported(fmt.Sprintf("%s: %s: %s", site(fn, p), fn, reason)))
}

// Fixed accepts one straight-line actor group with scalar values,
// bounded arrays and slices, and individually allocated nodes. The
// caller has checked the scenario signature and model reachability.
func Fixed(root *ssa.Function) (src []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			if msg, ok := r.(unsupported); ok {
				err = fmt.Errorf("%s: %s", root, msg)
				return
			}
			panic(r)
		}
	}()
	e := &emitter{root: root, fields: make(map[ssa.Value]int)}
	e.setup()
	e.planViews()
	e.line("package %s", root.Pkg.Pkg.Name())
	e.line(`import st "github.com/loov/schedtest"`)
	e.nodeTypes()
	e.line("type worldSSA struct {")
	for i, t := range e.types {
		switch t := t.(type) {
		case *types.Array:
			e.line("W%d [%d]%s", i, t.Len(), e.storedType(t.Elem()))
		case *types.Pointer:
			e.line("W%d addrSSA", i)
		case *types.Slice:
			e.line("W%d sliceSSA", i)
		default:
			e.line("W%d %s", i, t)
		}
	}
	if len(e.sites) > 0 {
		e.line("Roots [%d]rootsSSA", len(e.labels))
	}
	e.line("Actors [%d]frameSSA\n}", len(e.labels))
	e.lower(e.actor)
	if e.check != nil {
		e.lower(e.check)
	} else {
		e.line("func checkSSA(*worldSSA) error{return nil}")
	}
	e.machine()
	return format.Source([]byte(e.String()))
}

// method identifies a call by its resolved declaration on the parameter's
// own method set. A promoted method or an indirect call cannot qualify.
func method(c *ssa.Call, param *ssa.Parameter, name string) bool {
	if len(c.Call.Args) == 0 || c.Call.Args[0] != param {
		return false
	}
	fn := c.Call.StaticCallee()
	obj, idx, _ := types.LookupFieldOrMethod(param.Type(), false, nil, name)
	return fn != nil && obj != nil && len(idx) == 1 && fn.Object() == obj
}

func scalar(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Info()&(types.IsBoolean|types.IsInteger|types.IsString) != 0
}

func (e *emitter) setup() {
	fn := e.root
	if len(fn.Blocks) != 1 || len(fn.Params) != 1 || len(fn.FreeVars) != 0 {
		fail(fn, nil, "need straight-line setup")
	}
	views := setupViews{values: map[ssa.Value]setupView{}, cells: map[ssa.Value]*viewCell{}}
	for _, ins := range fn.Blocks[0].Instrs {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.MakeClosure, *ssa.Return:
		case *ssa.Alloc:
			t := x.Type().(*types.Pointer).Elem()
			switch t := t.(type) {
			case *types.Pointer:
				// A zero-initialized node root uses the same packed
				// representation as an element of an array of roots.
				if e.node(t.Elem()) {
					e.edges = true
					e.fields[x] = len(e.types)
					e.types = append(e.types, t)
					continue
				}
				if e.element(t.Elem()) {
					continue
				}
			case *types.Slice:
				if e.element(t.Elem()) {
					continue
				}
			}
			a, ok := t.(*types.Array)
			if !scalar(t) && (!ok || a.Len() == 0 || !e.element(a.Elem())) {
				fail(fn, x, "unsupported shared type "+t.String())
			}
			e.fields[x] = len(e.types)
			e.types = append(e.types, t)
		case *ssa.UnOp, *ssa.IndexAddr, *ssa.Slice, *ssa.Store:
			e.viewInstruction(&views, ins)
		case *ssa.Call:
			args := x.Call.Args
			if len(args) < 2 {
				fail(fn, x, "unknown setup call")
			}
			b := &body{captures: map[ssa.Value]int{}, views: map[ssa.Value]*viewCell{}}
			switch c := args[len(args)-1].(type) {
			case *ssa.MakeClosure:
				b.fn = c.Fn.(*ssa.Function)
				for i, v := range c.Bindings {
					if r, ok := views.cells[v]; ok {
						b.views[b.fn.FreeVars[i]] = r
						continue
					}
					id, ok := e.fields[v]
					if !ok {
						fail(fn, x, "capture is not a setup allocation")
					}
					b.captures[b.fn.FreeVars[i]] = id
				}
			case *ssa.Function:
				b.fn = c
			default:
				fail(fn, x, "need direct actor or check")
			}
			switch {
			case method(x, fn.Params[0], "Group"), method(x, fn.Params[0], "Go"):
				if e.actor != nil {
					fail(fn, x, "multiple groups")
				}
				e.actor = b
				e.entrySite = site(fn, x.Pos())
				name, ok := args[1].(*ssa.Const)
				if !ok {
					fail(fn, x, "dynamic label")
				}
				label := constant.StringVal(name.Value)
				if len(args) == 4 {
					n := count(fn, x, args[2])
					for i := range n {
						e.labels = append(e.labels, fmt.Sprintf("%s[%d]", label, i))
					}
				} else {
					if label == "" {
						label = "actor0"
					}
					e.labels = []string{label}
				}
			case method(x, fn.Params[0], "Invariant"):
				if e.check != nil {
					fail(fn, x, "multiple checks")
				}
				e.check = b
				e.checkSite = site(fn, x.Pos())
			default:
				fail(fn, x, "unknown setup call")
			}
		default:
			fail(fn, x, fmt.Sprintf("unsupported setup operation %T", ins))
		}
	}
	if e.actor == nil {
		fail(fn, nil, "no actor")
	}
}

func count(fn *ssa.Function, x *ssa.Call, v ssa.Value) int {
	if c, ok := v.(*ssa.Const); ok {
		if n, ok := constant.Int64Val(c.Value); ok && n > 0 && n <= 1024 {
			return int(n)
		}
	}
	fail(fn, x, "expected constant count in 1..1024")
	return 0
}

type gate struct {
	pc          int
	call        *ssa.Call
	label       string
	variants    int
	live        []ssa.Value
	arrays      []int
	read, write uint64
}

// survives follows uses after a gate. Stop at a new definition of v,
// including the result of the gate itself. Actor loops are initially
// excluded so instruction limits cannot disappear on a back edge.
func survives(v ssa.Value, call *ssa.Call) bool {
	def := v.(ssa.Instruction)
	if def.Block() != call.Block() {
		return false
	}
	code := call.Block().Instrs
	at := slices.Index(code, ssa.Instruction(call))
	if slices.Index(code, def) >= at {
		return false
	}
	for _, use := range *v.Referrers() {
		if _, debug := use.(*ssa.DebugRef); !debug && slices.Index(code, use) > at {
			return true
		}
	}
	return false
}

func (e *emitter) lower(b *body) {
	fn := b.fn
	actor := b == e.actor
	if (len(b.views) > 0 || e.edges) && len(fn.Blocks) != 1 {
		fail(fn, nil, "captured view with branches")
	}
	if actor && len(fn.Blocks) != 1 {
		fail(fn, nil, "actor with branches")
	}
	l := e.layout(b)
	gates := []gate{{variants: 1}}
	var vals []ssa.Value
	names := map[ssa.Value]string{}
	for _, block := range fn.Blocks {
		for _, ins := range block.Instrs {
			if x, ok := ins.(*ssa.Call); ok && (builtin(x) == "" || len(l.refs) == 0) {
				if !actor || len(fn.Params) != 1 || (!method(x, fn.Params[0], "Step") && !method(x, fn.Params[0], "Choose")) {
					fail(fn, x, "unsupported call")
				}
				label, ok := x.Call.Args[1].(*ssa.Const)
				if !ok {
					fail(fn, x, "dynamic label")
				}
				g := gate{pc: len(gates), call: x, label: constant.StringVal(label.Value), variants: 1}
				if len(x.Call.Args) == 3 {
					g.variants = count(fn, x, x.Call.Args[2])
				}
				for _, v := range vals {
					if survives(v, x) {
						if f, ok := v.(*ssa.FieldAddr); ok {
							fail(fn, f, "field address live across a step")
						}
						g.live = append(g.live, v)
					}
				}
				for _, prev := range block.Instrs {
					if alloc, ok := prev.(*ssa.Alloc); ok && e.published[alloc] == nil && survives(alloc, x) {
						g.arrays = append(g.arrays, l.alloc[alloc].id)
					}
				}
				gates = append(gates, g)
			}
			if v, ok := ins.(ssa.Value); ok {
				if _, alloc := v.(*ssa.Alloc); alloc && e.published[v] == nil {
					if _, ok := l.alloc[v]; !ok {
						fail(fn, ins, "unsupported allocation")
					}
					continue
				}
				if _, addr := v.(*ssa.IndexAddr); addr && len(l.refs) == 0 {
					continue
				}
				if _, ref := l.refs[v]; !ref && !scalar(v.Type()) {
					fail(fn, ins, "non-scalar register")
				}
				names[v] = fmt.Sprintf("r%d", len(vals))
				vals = append(vals, v)
			}
		}
	}
	var collection uint64
	if actor {
		if e.edges || len(l.refs) > 0 || e.check != nil && len(e.check.views) > 0 {
			e.line("type wordSSA = %s", l.word())
			e.line("type addrSSA struct{base,off wordSSA}; type sliceSSA struct{addrSSA;n,limit wordSSA}")
		}
		if e.edges {
			e.edgeCode(l)
		}
		e.line("type frameSSA struct{PC int")
		for _, slot := range l.private {
			for _, g := range gates {
				if l.live(g, slot.id, names) != "" {
					e.line("%s [%d]%s", slot.name(), slot.size, slot.elem)
					break
				}
			}
		}
		saved := map[ssa.Value]bool{}
		var savedOrder []ssa.Value
		for _, g := range gates {
			for _, v := range g.live {
				if !saved[v] {
					savedOrder = append(savedOrder, v)
					saved[v] = true
					if e.movable(l.refs[v]) {
						continue
					}
					e.line("%s %s", names[v], l.frameType(v))
				}
			}
		}
		e.line("}")
		e.line("var labelsSSA=[...]string{")
		for _, label := range e.labels {
			e.line("%q,", label)
		}
		e.line("}")
		e.line("func offerSSA(s *worldSSA,id int)(string,int){ switch s.Actors[id].PC{case 0:return labelsSSA[id],1")
		for _, g := range gates[1:] {
			e.line("case %d:return %q,%d", g.pc, g.label, g.variants)
		}
		e.line("};return \"\",0}")
		e.line("func siteSSA(s worldSSA,id int)string{switch s.Actors[id].PC{case 0:return labelsSSA[id]+%q", " ./"+e.entrySite)
		for _, g := range gates[1:] {
			e.line("case %d:return labelsSSA[id]+%q", g.pc, " ./"+site(fn, g.call.Pos()))
		}
		e.line("};return labelsSSA[id]}")
		collection = e.collect(l, savedOrder, names, gates)
		resume := "applySSA"
		if len(e.sites) > 0 {
			resume = "resumeSSA"
		}
		e.line("func %s(s *worldSSA,c st.Choice,j *st.Journal){ f:=&s.Actors[c.Actor]", resume)
	} else {
		e.line("func checkSSA(s *worldSSA)error{")
	}
	for _, slot := range l.private {
		e.line("var %s [%d]%s; _=%s", slot.name(), slot.size, slot.elem, slot.name())
	}
	for _, v := range vals {
		if _, ok := l.refs[v]; ok {
			e.line("var a%s addrSSA;_=a%s", names[v], names[v])
		}
		e.line("var %s %s;_=%s", names[v], e.nativeType(v.Type()), names[v])
	}
	if actor {
		e.line("switch f.PC{case 0:goto B0")
		for _, g := range gates[1:] {
			e.line("case %d:", g.pc)
			for _, slot := range l.private {
				if l.live(g, slot.id, names) != "" {
					e.line("%s=f.%s", slot.name(), slot.name())
				}
			}
			for _, v := range g.live {
				src := "f."
				if e.movable(l.refs[v]) {
					src = "s.Roots[c.Actor]."
				}
				l.decode(e, v, names[v], src+names[v])
			}
			e.line("goto G%d", g.pc)
		}
		e.line("};panic(\"invalid continuation\")")
	} else {
		e.line("goto B0")
	}
	arg := func(v ssa.Value) string {
		if c, ok := v.(*ssa.Const); ok {
			if c.IsNil() {
				return "nil"
			}
			return c.Value.ExactString()
		}
		if n, ok := names[v]; ok {
			return n
		}
		fail(fn, nil, "unknown operand")
		return ""
	}
	pc := 0
	// Resolve the part and its mask together. Touch identifies the changed
	// element only on the steps that actually write the array.
	field := func(ins ssa.Instruction, v ssa.Value, store bool) string {
		if _, cell := b.views[v]; cell {
			fail(fn, ins, "cannot reassign captured view")
		}
		if _, ok := l.refs[v]; ok {
			if ptr, ok := v.Type().(*types.Pointer); !ok || !e.element(ptr.Elem()) {
				fail(fn, ins, "expected array element address")
			}
			l.access(&gates[pc], v, store)
			if store {
				l.touch(e, "a"+arg(v), "0", "1")
			}
			return "*" + arg(v)
		}
		base := v
		a, indexed := v.(*ssa.IndexAddr)
		if indexed {
			base = a.X
		}
		id, ok := b.captures[base]
		if !ok {
			fail(fn, ins, "address outside world")
		}
		if store {
			gates[pc].write |= 1 << id
		} else {
			gates[pc].read |= 1 << id
		}
		if indexed {
			if store {
				e.line("j.Touch(%d,int(%s))", id, arg(a.Index))
			}
			return fmt.Sprintf("s.W%d[%s]", id, arg(a.Index))
		}
		return fmt.Sprintf("s.W%d", id)
	}
	jump := func(from, to *ssa.BasicBlock) {
		if to.Index <= from.Index && to.Dominates(from) {
			fail(fn, from.Instrs[len(from.Instrs)-1], "back edge")
		}
		pred := slices.Index(to.Preds, from)
		var dst, src []string
		for _, ins := range to.Instrs {
			p, ok := ins.(*ssa.Phi)
			if !ok {
				break
			}
			dst = append(dst, arg(p))
			src = append(src, arg(p.Edges[pred]))
		}
		if len(dst) > 0 {
			e.line("%s=%s", strings.Join(dst, ","), strings.Join(src, ","))
		}
		e.line("goto B%d", to.Index)
	}
	for _, block := range fn.Blocks {
		e.line("B%d:", block.Index)
		for _, ins := range block.Instrs {
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.Phi:
			case *ssa.Alloc:
				if e.published[x] != nil {
					data := l.fresh(e, &gates[pc], x, arg(x))
					if l.publishedArray(x) {
						e.line("%s=(%s)(%s)", arg(x), e.nativeType(x.Type()), data)
					} else {
						e.line("%s=&%s[0]", arg(x), data)
					}
				}
			case *ssa.MakeSlice:
				data := l.fresh(e, &gates[pc], x, arg(x))
				e.line("%s=%s[:%s]", arg(x), data, arg(x.Len))
			case *ssa.Slice:
				l.slice(e, x, arg)
			case *ssa.FieldAddr:
				e.line("%s=&%s.F%d", arg(x), arg(x.X), x.Field)
				e.line("a%s=a%s", arg(x), arg(x.X))
			case *ssa.IndexAddr:
				if _, ok := l.refs[x]; ok {
					l.index(e, x, arg)
					continue
				}
				if _, ok := b.captures[x.X]; !ok {
					fail(fn, x, "unsupported array")
				}
				for _, g := range gates[1:] {
					if survives(x, g.call) {
						fail(fn, x, "array address live across a step")
					}
				}
				for _, use := range *x.Referrers() {
					switch use.(type) {
					case *ssa.DebugRef, *ssa.Store, *ssa.UnOp:
					default:
						fail(fn, x, "escaping array address")
					}
				}
				e.line("_=&%s", field(x, x, false))
			case *ssa.UnOp:
				if r, ok := b.views[x.X]; ok && x.Op == token.MUL {
					if r.id < 0 {
						r.load(e, arg(x))
					} else {
						gates[pc].read |= 1 << r.id
						l.decode(e, x, arg(x), fmt.Sprintf("s.W%d", r.id))
					}
					continue
				}
				if x.Op == token.MUL {
					src := field(x, x.X, false)
					if _, ok := x.Type().(*types.Pointer); ok {
						l.decode(e, x, arg(x), "unpackSSA("+src+")")
					} else {
						e.line("%s=%s", arg(x), src)
					}
				} else {
					e.line("%s=%s%s", arg(x), x.Op, arg(x.X))
				}
			case *ssa.BinOp:
				e.line("%s=%s %s %s", arg(x), arg(x.X), x.Op, arg(x.Y))
			case *ssa.Convert:
				e.line("%s=%s(%s)", arg(x), x.Type(), arg(x.X))
			case *ssa.Store:
				if !actor {
					fail(fn, x, "write in invariant")
				}
				if r := b.views[x.Addr]; r != nil {
					gates[pc].write |= 1 << r.id
					e.line("s.W%d=%s", r.id, l.encode(x.Val, arg(x.Val)))
					continue
				}
				dst := field(x, x.Addr, true)
				if _, ok := x.Val.Type().(*types.Pointer); ok {
					e.line("%s=%s", dst, l.storeEdge(b, x, arg))
				} else {
					e.line("%s=%s", dst, arg(x.Val))
				}
			case *ssa.If:
				e.line("if %s {", arg(x.Cond))
				jump(block, block.Succs[0])
				e.line("}")
				jump(block, block.Succs[1])
			case *ssa.Jump:
				jump(block, block.Succs[0])
			case *ssa.Call:
				if builtin(x) != "" {
					l.call(e, &gates[pc], x, arg)
					continue
				}
				pc++
				g := gates[pc]
				e.line("*f=frameSSA{PC:%d,", pc)
				for _, v := range g.live {
					if !e.movable(l.refs[v]) {
						l.save(e, v, arg(v))
					}
				}
				e.line("}")
				if len(e.sites) > 0 {
					e.line("s.Roots[c.Actor]=rootsSSA{")
					for _, v := range g.live {
						if e.movable(l.refs[v]) {
							l.save(e, v, arg(v))
						}
					}
					e.line("}")
				}
				for _, slot := range l.private {
					if cond := l.live(g, slot.id, names); cond != "" {
						e.line("if %s{f.%s=%s}", cond, slot.name(), slot.name())
					}
				}
				e.line("return;G%d:", pc)
				if len(x.Call.Args) == 3 {
					e.line("%s=c.Variant", arg(x))
				} else {
					e.line("%s=true", arg(x))
				}
			case *ssa.Return:
				if actor {
					if len(e.sites) > 0 {
						e.line("s.Roots[c.Actor]=rootsSSA{}")
					}
					e.line("*f=frameSSA{PC:-1};return")
				} else {
					e.line("if !%s{return st.Violation(%s)};return nil", arg(x.Results[0]), strconv.Quote(e.checkSite))
				}
			default:
				fail(fn, ins, fmt.Sprintf("unsupported operation %T", ins))
			}
		}
	}
	e.line("}")
	if !actor {
		e.checkRead = gates[0].read
		return
	}
	e.line("func accessSSA(s *worldSSA,id int)st.Access{switch s.Actors[id].PC{")
	if len(e.types) < 64 || len(e.types) == 64 && len(e.sites) == 0 {
		for _, g := range gates {
			e.line("case %d:return st.Access{Read:%d,Write:%d}", g.pc, g.read|collection, g.write|collection)
		}
	}
	e.line("};return st.Access{Unknown:true}}")
}

func (e *emitter) machine() {
	e.line(`func machineSSA() st.Machine[worldSSA] {
 m:=st.Machine[worldSSA]{Actors:len(labelsSSA),Site:siteSSA}
 m.Offer=func(s worldSSA,id int)(string,int){return offerSSA(&s,id)}
 m.Resume=func(s worldSSA,c st.Choice)worldSSA{applySSA(&s,c,nil);return s}
 m.Check=func(s worldSSA)error{return checkSSA(&s)}`)
	for _, edge := range e.initialEdges {
		e.line("m.Initial.W%d[%d]=packSSA(addrSSA{base:%d,off:%d})", edge.dst.field, edge.dst.low, edge.src.field, edge.src.low)
	}
	for _, h := range e.headers {
		h.init(e)
	}
	// Reduction includes the invariant's reads even on a gate that
	// only changes the local frame. The journal only needs actor writes.
	e.line("m.Access=func(s worldSSA,id int)st.Access{a:=accessSSA(&s,id);a.Read|=%d;return a}", e.checkRead)
	e.line(`m.BindObservers(st.Observers[worldSSA]{Check:checkSSA})
 m.Mutation=&st.Mutation[worldSSA]{
 Offer:offerSSA, ApplyTracked:applySSA,
 Apply:func(s *worldSSA,c st.Choice){applySSA(s,c,nil)},
 Access:accessSSA,
 Bind:func(j *st.Journal,s *worldSSA){`)
	// Collection can rewrite a whole backing, including elements
	// outside the recorded scalar writes. Journal it as one value.
	for i, t := range e.types {
		if _, array := t.(*types.Array); array && !e.collected(i) && !e.traced(i) {
			e.line("st.TrackArray(j,s.W%d[:])", i)
		} else {
			e.line("st.TrackPart(j,&s.W%d)", i)
		}
	}
	if len(e.sites) > 0 {
		e.line("st.TrackPart(j,&s.Roots)")
	}
	e.line(`for i:=range s.Actors{st.TrackPart(j,&s.Actors[i])}
 }}
 return m
 }`)
}
