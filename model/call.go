package model

import (
	"fmt"
	"go/types"
	"strings"

	"golang.org/x/tools/go/ssa"
)

func intrinsic(fn *ssa.Function) string {
	if fn == nil || fn.Pkg == nil {
		return ""
	}
	pkg := fn.Pkg.Pkg.Path()
	if pkg != "testing" && pkg != "sync" && pkg != "time" && pkg != "github.com/loov/schedtest" {
		return ""
	}
	if pkg == "github.com/loov/schedtest" {
		pkg = "schedtest"
	}
	if recv := fn.Signature.Recv(); recv != nil {
		t := recv.Type()
		if ptr, ok := t.(*types.Pointer); ok {
			t = ptr.Elem()
		}
		pkg += "." + t.(*types.Named).Obj().Name()
	}
	return pkg + "." + fn.Name()
}

func (v *vm) sentinel(g *ssa.Global) word {
	if id, ok := v.sentinels[g]; ok {
		return id
	}
	id := word(len(v.sentinels) + 1)
	v.sentinels[g] = id
	return id
}

func isSentinel(g *ssa.Global) bool {
	if !types.Identical(g.Type().Underlying().(*types.Pointer).Elem(), types.Universe.Lookup("error").Type()) {
		return false
	}
	known := g.Pkg.Pkg.Path() == "io" && g.Name() == "EOF"
	if init := g.Pkg.Func("init"); init != nil {
		for _, block := range init.Blocks {
			for _, ins := range block.Instrs {
				if store, ok := ins.(*ssa.Store); ok && store.Addr == g {
					if call, ok := store.Val.(*ssa.Call); ok {
						fn := call.Call.StaticCallee()
						known = fn != nil && fn.Pkg != nil && fn.Pkg.Pkg.Path() == "errors" && fn.Name() == "New"
					}
				}
			}
		}
	}
	return known
}

func (v *vm) builtin(name string, args []ssa.Value) word {
	x := args[0]
	switch name {
	case "len", "cap":
		if b, ok := x.Type().Underlying().(*types.Basic); ok && b.Info()&types.IsString != 0 {
			return word(len(v.text[v.eval(x)]))
		}
		_, n, c, _ := v.slice(x)
		if name == "cap" {
			return c
		}
		return n
	case "clear":
		base, n, _, size := v.slice(x)
		for i := range n * size {
			v.put(base+i, 0)
		}
		return 0
	case "append", "copy":
		dst, n, c, size := v.slice(x)
		src, m, _, _ := v.slice(args[1])
		start := word(0)
		if name == "copy" {
			m = min(n, m)
		} else {
			start = n
			if m > c-n {
				c = max(n+m, 2*c)
				if c > maxWords/size {
					panic("append exceeds model allocation limit")
				}
				a := v.allocate(c*size, x.Type().Underlying().(*types.Slice).Elem())
				for i := range n * size {
					v.put(a+i, v.get(dst+i))
				}
				dst = a
			}
		}
		values := make([]word, m*size)
		for i := range values {
			values[i] = v.get(src + word(i))
		}
		for i, item := range values {
			v.put(dst+start*size+word(i), item)
		}
		if name == "copy" {
			return m
		}
		if m == 0 {
			return v.eval(x)
		}
		return v.pack(dst, n+m, c)
	case "min", "max":
		y := v.eval(x)
		for _, a := range args[1:] {
			if name == "min" {
				y = min(y, v.eval(a))
			} else {
				y = max(y, v.eval(a))
			}
		}
		return y
	}
	panic("unsupported builtin " + name)
}

func (v *vm) lock(addr word) bool {
	if addr == 0 || addr >= stackBase {
		panic("expected shared mutex")
	}
	// Parking records only a local intent. The guard and the resumed
	// acquisition read the mutex, so they conflict with a release.
	if !v.setup && v.park("lock", 1) {
		v.t.mutex = addr
		return true
	}
	if v.get(addr) != 0 {
		panic("mutex already locked")
	}
	v.note("lock", addr)
	v.put(addr, 1)
	return false
}

func (v *vm) unlock(addr word) {
	if v.get(addr) == 0 {
		panic("unlock of unlocked mutex")
	}
	v.note("unlock", addr)
	v.put(addr, 0)
}

func (v *vm) park(label string, n int) bool {
	if v.setup || v.check {
		panic("scheduling point outside actor: " + label)
	}
	if v.resuming {
		v.resuming = false
		return false
	}
	v.t.gate = label
	v.t.variants = n
	return true
}

func (s *image) waiters(cond word) []int {
	if cond == 0 {
		panic("nil condition variable")
	}
	var list []int
	for i, t := range s.actors {
		if t.cond == cond {
			list = append(list, i)
		}
	}
	return list
}

// Leave the caller at the call instruction until a result is available.
// A wait releases the mutex once. Resuming the same instruction takes it.
func (v *vm) call(i *ssa.Call) bool {
	c := &i.Call
	f := v.t.top()
	done := func(x word) bool {
		f.regs[f.ops[f.pc].dst] = x
		f.pc++
		return false
	}
	if b, ok := c.Value.(*ssa.Builtin); ok {
		return done(v.builtin(b.Name(), c.Args))
	}
	if c.IsInvoke() {
		panic("unsupported interface dispatch " + c.String())
	}
	name := f.ops[f.pc].call
	if name == "testing.common.Helper" {
		return done(0)
	}
	if assertion(name) {
		v.failure = fmt.Sprintf("%s: %s", v.t.site(), v.assertionMessage(name, c.Args))
		v.violation = true
		return true
	}
	var buf [6]word
	a := v.arguments(buf[:0], c.Args)
	if v.tracking != nil && strings.HasPrefix(name, "sync.Cond.") {
		// Wait, Signal and Broadcast all change the same waiter set.
		v.tracking.Write |= 1 << (a[0] % 64)
	}
	switch name {
	case "":
		v.invoke(v.eval(c.Value), a...)
		return false
	case "schedtest.Scenario.Go", "schedtest.Scenario.Group":
		if !v.setup {
			panic("register actors during setup")
		}
		count := word(1)
		if len(a) == 4 {
			count = a[2]
		}
		if count <= 0 || count > 1024 {
			panic("invalid group size")
		}
		if count > 1 {
			v.groups = append(v.groups, group{len(v.actors), len(v.actors) + int(count)})
		}
		label := a[1]
		fn := a[len(a)-1]
		if name == "schedtest.Scenario.Go" {
			if fn == 0 {
				fn = label
				label = v.str(fmt.Sprintf("actor%d", len(v.actors)))
			} else {
				base, n, _, _ := v.slice(c.Args[2])
				if n != 1 {
					panic("expected Go(fn) or Go(name, fn)")
				}
				fn = v.get(base)
			}
		}
		if fn == 0 {
			panic("nil actor")
		}
		noArgs := len(v.list[v.values[fn][0]].fn.Params) == 0
		for range count {
			child := vm{image: v.image, t: &thread{gate: v.text[label], variants: 1}}
			if noArgs {
				child.invoke(fn)
			} else {
				child.invoke(fn, word(len(v.actors)+1))
			}
			v.actors = append(v.actors, *child.t)
		}
	case "schedtest.Scenario.Invariant":
		if !v.setup {
			panic("register invariants during setup")
		}
		v.checks = append(v.checks, a[1])
	case "schedtest.Actor.Index":
		return done(a[0] - 1)
	case "schedtest.Actor.Step", "schedtest.Actor.Choose":
		n := 1
		if len(a) == 3 {
			n = int(a[2])
		}
		if n < 1 {
			panic("invalid choice count")
		}
		if v.park(v.text[a[1]], n) {
			return true
		}
		if len(a) == 3 {
			return done(v.variant)
		}
		return done(1)
	case "time.Sleep":
		if a[0] > 0 && v.park("wake", 1) {
			v.t.wake = v.deadline(a[0])
			return true
		}
	case "sync.Mutex.Lock":
		if v.lock(a[0]) {
			return true
		}
	case "sync.Mutex.Unlock":
		v.unlock(a[0])
	case "sync.NewCond":
		cond := v.allocate(1, i.Type().Underlying().(*types.Pointer).Elem())
		v.put(cond, a[0])
		return done(cond)
	case "sync.Cond.Wait":
		mu := v.get(a[0])
		if mu <= 0 || mu >= v.size {
			panic("expected shared condition mutex")
		}
		if v.park("reacquire", 1) {
			v.unlock(mu)
			v.note("wait", a[0])
			v.t.mutex = mu
			v.t.cond = a[0]
			return true
		}
		v.note("lock", mu)
		v.put(mu, 1)
	case "sync.Cond.Signal", "sync.Cond.Broadcast":
		waiters := v.waiters(a[0])
		if name == "sync.Cond.Signal" {
			if v.park("signal", 1) {
				v.t.signal = a[0]
				return true
			}
			if len(waiters) > 0 {
				waiters = waiters[v.variant : v.variant+1]
			}
		}
		if name == "sync.Cond.Signal" {
			v.note("signal", a[0])
		} else {
			v.note("broadcast", a[0])
		}
		for _, id := range waiters {
			if v.log != nil {
				v.log.event.Sync = append(v.log.event.Sync, fmt.Sprintf("wake actor %d", id))
			}
			v.actors[id].cond = 0
		}
	default:
		if strings.HasPrefix(name, "time.") {
			return done(v.clock(name, a))
		}
		panic(fmt.Sprintf("unsupported call %s", name))
	}
	return done(0)
}
