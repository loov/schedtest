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
	actor, check *body
	labels       []string
	checkSite    string
	entrySite    string
}

type body struct {
	fn       *ssa.Function
	captures map[ssa.Value]int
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

// Fixed accepts a single actor group with scalar locals, shared scalars
// and fixed arrays. The caller has already checked the scenario signature
// and the model's reachability rules.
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
	e.line("package %s", root.Pkg.Pkg.Name())
	e.line(`import st "github.com/loov/schedtest"`)
	e.line("type worldSSA struct {")
	for i, t := range e.types {
		e.line("W%d %s", i, t)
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
	for _, ins := range fn.Blocks[0].Instrs {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.MakeClosure, *ssa.Return:
		case *ssa.Alloc:
			t := x.Type().(*types.Pointer).Elem()
			a, ok := t.(*types.Array)
			if !scalar(t) && (!ok || a.Len() == 0 || !scalar(a.Elem())) {
				fail(fn, x, "unsupported shared type "+t.String())
			}
			e.fields[x] = len(e.types)
			e.types = append(e.types, t)
		case *ssa.Call:
			args := x.Call.Args
			if len(args) < 2 {
				fail(fn, x, "unknown setup call")
			}
			b := &body{captures: map[ssa.Value]int{}}
			switch c := args[len(args)-1].(type) {
			case *ssa.MakeClosure:
				b.fn = c.Fn.(*ssa.Function)
				for i, v := range c.Bindings {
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
	if actor && len(fn.Blocks) != 1 {
		fail(fn, nil, "actor with branches")
	}
	gates := []gate{{variants: 1}}
	var vals []ssa.Value
	names := map[ssa.Value]string{}
	for _, block := range fn.Blocks {
		for _, ins := range block.Instrs {
			if x, ok := ins.(*ssa.Call); ok {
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
						g.live = append(g.live, v)
					}
				}
				gates = append(gates, g)
			}
			if v, ok := ins.(ssa.Value); ok {
				if _, addr := v.(*ssa.IndexAddr); addr {
					continue
				}
				if !scalar(v.Type()) {
					fail(fn, ins, "non-scalar register")
				}
				names[v] = fmt.Sprintf("r%d", len(vals))
				vals = append(vals, v)
			}
		}
	}
	if actor {
		e.line("type frameSSA struct{PC int")
		saved := map[ssa.Value]bool{}
		for _, g := range gates {
			for _, v := range g.live {
				if !saved[v] {
					e.line("%s %s", names[v], v.Type())
					saved[v] = true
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
		e.line("func applySSA(s *worldSSA,c st.Choice,j *st.Journal){ f:=&s.Actors[c.Actor]")
	} else {
		e.line("func checkSSA(s *worldSSA)error{")
	}
	for _, v := range vals {
		e.line("var %s %s;_=%s", names[v], v.Type(), names[v])
	}
	if actor {
		e.line("switch f.PC{case 0:goto B0")
		for _, g := range gates[1:] {
			e.line("case %d:", g.pc)
			for _, v := range g.live {
				e.line("%s=f.%s", names[v], names[v])
			}
			e.line("goto G%d", g.pc)
		}
		e.line("};panic(\"invalid continuation\")")
	} else {
		e.line("goto B0")
	}
	arg := func(v ssa.Value) string {
		if c, ok := v.(*ssa.Const); ok && c.Value != nil {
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
			case *ssa.IndexAddr:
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
				if x.Op == token.MUL {
					e.line("%s=%s", arg(x), field(x, x.X, false))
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
				e.line("%s=%s", field(x, x.Addr, true), arg(x.Val))
			case *ssa.If:
				e.line("if %s {", arg(x.Cond))
				jump(block, block.Succs[0])
				e.line("}")
				jump(block, block.Succs[1])
			case *ssa.Jump:
				jump(block, block.Succs[0])
			case *ssa.Call:
				pc++
				g := gates[pc]
				e.line("*f=frameSSA{PC:%d,", pc)
				for _, v := range g.live {
					e.line("%s:%s,", arg(v), arg(v))
				}
				e.line("};return;G%d:", pc)
				if len(x.Call.Args) == 3 {
					e.line("%s=c.Variant", arg(x))
				} else {
					e.line("%s=true", arg(x))
				}
			case *ssa.Return:
				if actor {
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
	if actor {
		e.line("func accessSSA(s *worldSSA,id int)st.Access{switch s.Actors[id].PC{")
		if len(e.types) <= 64 {
			for _, g := range gates {
				e.line("case %d:return st.Access{Read:%d,Write:%d}", g.pc, g.read, g.write)
			}
		}
		e.line("};return st.Access{Unknown:true}}")
	}
}

func (e *emitter) machine() {
	e.line(`func machineSSA() st.Machine[worldSSA] {
 m:=st.Machine[worldSSA]{Actors:len(labelsSSA),Site:siteSSA}
 m.Offer=func(s worldSSA,id int)(string,int){return offerSSA(&s,id)}
 m.Resume=func(s worldSSA,c st.Choice)worldSSA{applySSA(&s,c,nil);return s}
 m.Check=func(s worldSSA)error{return checkSSA(&s)}
 m.BindObservers(st.Observers[worldSSA]{Check:checkSSA})
 m.Mutation=&st.Mutation[worldSSA]{
 Offer:offerSSA, ApplyTracked:applySSA,
 Apply:func(s *worldSSA,c st.Choice){applySSA(s,c,nil)},
 Access:accessSSA,
 Bind:func(j *st.Journal,s *worldSSA){`)
	for i, t := range e.types {
		if _, array := t.(*types.Array); array {
			e.line("st.TrackArray(j,s.W%d[:])", i)
		} else {
			e.line("st.TrackPart(j,&s.W%d)", i)
		}
	}
	e.line(`for i:=range s.Actors{st.TrackPart(j,&s.Actors[i])}
 }}
 return m
 }`)
}
