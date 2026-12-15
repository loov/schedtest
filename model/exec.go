package model

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"path/filepath"

	"golang.org/x/tools/go/ssa"
)

const (
	deferredLock   word = -1
	deferredUnlock word = -2
)

type vm struct {
	*image
	t                      *thread
	setup, check, resuming bool
	variant                word
	result                 word
}

func (t *thread) top() *frame { return &t.frames[len(t.frames)-1] }

func (t *thread) site() string {
	if len(t.frames) == 0 {
		return t.gate
	}
	return t.top().site()
}

func (f *frame) site() string {
	pos := f.fn.Prog.Fset.Position(f.fn.Pos())
	if f.pc < len(f.code) && f.code[f.pc].Pos().IsValid() {
		pos = f.fn.Prog.Fset.Position(f.code[f.pc].Pos())
	}
	return fmt.Sprintf("%s:%d %s", filepath.Base(pos.Filename), pos.Line, f.fn.Name())
}

func (v *vm) push(f *function, args []word) {
	if len(v.t.frames) > 128 {
		panic("model call depth exceeded")
	}
	if len(args) != len(f.fn.Params)+len(f.fn.FreeVars) {
		panic("invalid argument count for " + f.fn.String())
	}
	regs := make([]word, len(f.slots))
	copy(regs, args)
	v.t.frames = append(v.t.frames, frame{function: f, regs: regs, base: len(v.t.stack)})
}

func (v *vm) invoke(fn word, args ...word) {
	if fn == 0 {
		panic("nil function")
	}
	closure := v.values[fn]
	v.push(v.list[closure[0]], append(closure[1:len(closure):len(closure)], args...))
}

func (v *vm) args(xs []ssa.Value) []word {
	data := make([]word, len(xs))
	for i, x := range xs {
		data[i] = v.eval(x)
	}
	return data
}

func (v *vm) eval(x ssa.Value) word {
	switch x := x.(type) {
	case *ssa.Const:
		if x.IsNil() || x.Value == nil {
			return 0
		}
		switch x.Value.Kind() {
		case constant.Bool:
			return flag(constant.BoolVal(x.Value))
		case constant.String:
			return v.str(constant.StringVal(x.Value))
		case constant.Int:
			if n, ok := constant.Int64Val(x.Value); ok {
				return n
			}
			if n, ok := constant.Uint64Val(x.Value); ok {
				return word(n)
			}
		}
		panic("unsupported constant " + x.String())
	case *ssa.Function:
		return v.pack(v.function(x).id)
	case *ssa.Global:
		panic("unsupported mutable global " + x.String())
	}
	f := v.t.top()
	i, ok := f.slots[x]
	if !ok {
		panic("unknown operand " + x.String())
	}
	return f.regs[i]
}

func flag(b bool) word {
	if b {
		return 1
	}
	return 0
}

func narrow(x word, t types.Type) word {
	if b, ok := t.Underlying().(*types.Basic); ok {
		switch b.Kind() {
		case types.Int8:
			return word(int8(x))
		case types.Int16:
			return word(int16(x))
		case types.Int32:
			return word(int32(x))
		case types.Uint8:
			return word(uint8(x))
		case types.Uint16:
			return word(uint16(x))
		case types.Uint32:
			return word(uint32(x))
		}
	}
	return x
}

func (v *vm) binary(i *ssa.BinOp) word {
	x, y := v.eval(i.X), v.eval(i.Y)
	switch i.Op {
	case token.EQL:
		return flag(x == y)
	case token.NEQ:
		return flag(x != y)
	}
	if b, ok := i.X.Type().Underlying().(*types.Basic); ok {
		if b.Info()&types.IsString != 0 {
			switch i.Op {
			case token.ADD:
				return v.str(v.text[x] + v.text[y])
			case token.LSS:
				return flag(v.text[x] < v.text[y])
			case token.GTR:
				return flag(v.text[x] > v.text[y])
			case token.LEQ:
				return flag(v.text[x] <= v.text[y])
			case token.GEQ:
				return flag(v.text[x] >= v.text[y])
			}
		}
		if b.Info()&types.IsUnsigned != 0 {
			switch i.Op {
			case token.LSS:
				return flag(uint64(x) < uint64(y))
			case token.GTR:
				return flag(uint64(x) > uint64(y))
			case token.LEQ:
				return flag(uint64(x) <= uint64(y))
			case token.GEQ:
				return flag(uint64(x) >= uint64(y))
			case token.QUO:
				return word(uint64(x) / uint64(y))
			case token.REM:
				return word(uint64(x) % uint64(y))
			case token.SHR:
				return word(uint64(x) >> y)
			}
		}
	}
	switch i.Op {
	case token.LSS:
		return flag(x < y)
	case token.GTR:
		return flag(x > y)
	case token.LEQ:
		return flag(x <= y)
	case token.GEQ:
		return flag(x >= y)
	case token.ADD:
		return x + y
	case token.SUB:
		return x - y
	case token.MUL:
		return x * y
	case token.QUO:
		return x / y
	case token.REM:
		return x % y
	case token.AND:
		return x & y
	case token.OR:
		return x | y
	case token.XOR:
		return x ^ y
	case token.AND_NOT:
		return x &^ y
	case token.SHL:
		return x << y
	case token.SHR:
		return x >> y
	}
	panic("unsupported operator " + i.Op.String())
}

// A branch assigns all phi values simultaneously, including loop-carried
// values that swap registers.
func (v *vm) branch(from, to *ssa.BasicBlock) {
	f := v.t.top()
	pred := 0
	for to.Preds[pred] != from {
		pred++
	}
	var values []word
	for _, ins := range to.Instrs {
		phi, ok := ins.(*ssa.Phi)
		if !ok {
			break
		}
		values = append(values, v.eval(phi.Edges[pred]))
	}
	for j, x := range values {
		f.regs[f.slots[to.Instrs[j].(*ssa.Phi)]] = x
	}
	f.pc = f.start[to] + len(values)
}

func (v *vm) run() {
	defer func() {
		if e := recover(); e != nil {
			v.failure = fmt.Sprintf("%s: %v", v.t.site(), e)
		}
	}()
	for steps := 0; len(v.t.frames) > 0; steps++ {
		if steps > 1<<20 {
			panic("no scheduling point within 1048576 instructions")
		}
		f := v.t.top()
		ins := f.code[f.pc]
		switch i := ins.(type) {
		case *ssa.Jump:
			v.branch(i.Block(), i.Block().Succs[0])
		case *ssa.If:
			j := 0
			if v.eval(i.Cond) == 0 {
				j = 1
			}
			v.branch(i.Block(), i.Block().Succs[j])
		case *ssa.Store:
			v.write(v.eval(i.Addr), i.Val.Type(), v.eval(i.Val))
			f.pc++
		case *ssa.Call:
			if v.call(i) {
				return
			}
		case *ssa.Defer:
			fn := i.Call.StaticCallee()
			switch intrinsic(fn) {
			case "sync.Mutex.Unlock":
				f.defers = append(f.defers, v.pack(deferredUnlock, v.eval(i.Call.Args[0])))
			case "sync.Mutex.Lock":
				f.defers = append(f.defers, v.pack(deferredLock, v.eval(i.Call.Args[0])))
			default:
				f.defers = append(f.defers, v.pack(append([]word{v.eval(i.Call.Value)}, v.args(i.Call.Args)...)...))
			}
			f.pc++
		case *ssa.RunDefers:
			n := len(f.defers)
			if n == 0 {
				f.pc++
				continue
			}
			d := v.values[f.defers[n-1]]
			switch d[0] {
			case deferredLock:
				if v.lock(d[1]) {
					return
				}
			case deferredUnlock:
				v.unlock(d[1])
			default:
				f.defers = f.defers[:n-1]
				v.invoke(d[0], d[1:]...)
				continue
			}
			f.defers = f.defers[:n-1]
		case *ssa.Return:
			results := v.args(i.Results)
			var x word
			if len(results) == 1 {
				x = results[0]
			} else if len(results) > 1 {
				x = v.pack(results...)
			}
			v.t.stack = v.t.stack[:f.base]
			v.t.frames = v.t.frames[:len(v.t.frames)-1]
			if len(v.t.frames) == 0 {
				v.result = x
				return
			}
			caller := v.t.top()
			if call, ok := caller.code[caller.pc].(*ssa.Call); ok {
				caller.regs[caller.slots[call]] = x
				caller.pc++
			}
		case *ssa.Panic:
			if boxed, ok := i.X.(*ssa.MakeInterface); ok {
				if basic, ok := boxed.X.Type().Underlying().(*types.Basic); ok && basic.Info()&types.IsString != 0 {
					panic("panic: " + v.text[v.eval(i.X)])
				}
			}
			panic("panic: " + i.X.String())
		default:
			value, ok := ins.(ssa.Value)
			if !ok {
				panic("unsupported instruction " + ins.String())
			}
			f.regs[f.slots[value]] = v.value(value)
			f.pc++
		}
	}
}

func (v *vm) value(x ssa.Value) word {
	switch i := x.(type) {
	case *ssa.Alloc:
		elem := i.Type().Underlying().(*types.Pointer).Elem()
		n := width(elem)
		if i.Heap {
			addr := v.allocate(n, elem)
			if v.setup {
				v.labels[addr] = i.Comment
			}
			return addr
		}
		base := word(len(v.t.stack))
		if n < 0 || base+n > maxWords {
			panic("stack allocation limit")
		}
		v.t.stack = append(v.t.stack, make([]word, n)...)
		f := v.t.top()
		f.locals = append(f.locals, object{base, n, elem})
		return stackBase + base
	case *ssa.MakeClosure:
		return v.pack(append([]word{v.function(i.Fn.(*ssa.Function)).id}, v.args(i.Bindings)...)...)
	case *ssa.MakeInterface:
		if ptr, ok := i.X.Type().Underlying().(*types.Pointer); ok && special(ptr.Elem()) == "sync.Mutex" && special(i.Type()) == "sync.Locker" {
			return v.eval(i.X)
		}
		var uses []ssa.Instruction
		for _, ref := range *i.Referrers() {
			if _, debug := ref.(*ssa.DebugRef); !debug {
				uses = append(uses, ref)
			}
		}
		if len(uses) == 1 {
			if call, ok := uses[0].(*ssa.Call); ok {
				switch intrinsic(call.Call.StaticCallee()) {
				case "schedtest.Scenario.Go", "schedtest.Scenario.Group":
					if sig, ok := i.X.Type().(*types.Signature); ok && sig.Results().Len() == 0 && (sig.Params().Len() == 0 || sig.Params().Len() == 1 && sig.Params().At(0).Type().String() == "*github.com/loov/schedtest.Actor") {
						return v.eval(i.X)
					}
					panic("expected func() or func(*schedtest.Actor)")
				}
			}
			if _, ok := uses[0].(*ssa.Panic); ok {
				return v.eval(i.X)
			}
		}
		panic("unsupported interface conversion " + i.String())
	case *ssa.ChangeType:
		return v.eval(i.X)
	case *ssa.Convert:
		from, ok := i.X.Type().Underlying().(*types.Basic)
		to, ok2 := i.Type().Underlying().(*types.Basic)
		if !ok || !ok2 || from.Info()&types.IsInteger == 0 || to.Info()&types.IsInteger == 0 {
			panic("unsupported conversion " + i.String())
		}
		return narrow(v.eval(i.X), i.Type())
	case *ssa.UnOp:
		if g, ok := i.X.(*ssa.Global); ok && i.Op == token.MUL {
			return v.sentinel(g)
		}
		a := v.eval(i.X)
		switch i.Op {
		case token.MUL:
			return v.read(a, i.Type())
		case token.NOT:
			return flag(a == 0)
		case token.SUB:
			return narrow(-a, i.Type())
		case token.XOR:
			return narrow(^a, i.Type())
		}
	case *ssa.BinOp:
		return narrow(v.binary(i), i.Type())
	case *ssa.Extract:
		return v.values[v.eval(i.Tuple)][i.Index]
	case *ssa.FieldAddr:
		base := v.eval(i.X)
		if base == 0 {
			panic("nil field address")
		}
		elem := i.X.Type().Underlying().(*types.Pointer).Elem()
		st := elem.Underlying().(*types.Struct)
		if special(elem) == "sync.Cond" && st.Field(i.Field).Name() == "L" {
			return base
		}
		return base + offset(st, i.Field)
	case *ssa.Field:
		st := i.X.Type().Underlying().(*types.Struct)
		return v.part(v.eval(i.X), i.X.Type(), offset(st, i.Field), width(i.Type()))
	case *ssa.IndexAddr:
		a, n, _, size := v.slice(i.X)
		j := v.eval(i.Index)
		if j < 0 || j >= n {
			panic("index out of range")
		}
		return a + j*size
	case *ssa.Index:
		t, ok := i.X.Type().Underlying().(*types.Array)
		if !ok {
			panic("expected array")
		}
		j := v.eval(i.Index)
		if j < 0 || j >= t.Len() {
			panic("index out of range")
		}
		return v.part(v.eval(i.X), i.X.Type(), j*width(t.Elem()), width(t.Elem()))
	case *ssa.MakeSlice:
		n, c := v.eval(i.Len), v.eval(i.Cap)
		size := width(i.Type().Underlying().(*types.Slice).Elem())
		if n < 0 || n > c || c > maxWords/size {
			panic("invalid slice size")
		}
		return v.pack(v.allocate(c*size, i.Type().Underlying().(*types.Slice).Elem()), n, c)
	case *ssa.Slice:
		a, n, c, size := v.slice(i.X)
		var low word
		if i.Low != nil {
			low = v.eval(i.Low)
		}
		if i.High != nil {
			n = v.eval(i.High)
		}
		if i.Max != nil {
			m := v.eval(i.Max)
			if m > c {
				panic("slice capacity exceeded")
			}
			c = m
		}
		if low < 0 || low > n || n > c {
			panic("slice bounds out of range")
		}
		if a == 0 {
			return 0
		}
		return v.pack(a+low*size, n-low, c-low)
	}
	panic(fmt.Sprintf("unsupported %T: %s", x, x))
}

func (v *vm) slice(x ssa.Value) (base, n, c, size word) {
	id := v.eval(x)
	switch t := x.Type().Underlying().(type) {
	case *types.Pointer:
		arr := t.Elem().Underlying().(*types.Array)
		if id == 0 {
			panic("nil array")
		}
		return id, arr.Len(), arr.Len(), width(arr.Elem())
	case *types.Slice:
		size = width(t.Elem())
		if id == 0 {
			return
		}
		d := v.values[id]
		return d[0], d[1], d[2], size
	}
	panic("expected slice or pointer to array")
}
