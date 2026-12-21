package schedtest

import (
	"fmt"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// laneScan finds actors that visit the lanes one step at a time. Such an actor
// sees some lanes before a step and others after it, so lanes stop being alike
// before it starts. No state shows that, only the code does.
//
// The scan follows the code of each actor from its closure through the calls
// it can resolve. It looks up slices, pointers and closures in the variables
// that hold them after setup. Following a pointer into the data of one lane
// selects that lane like a constant index does.
type laneScan struct {
	*image
	funcs map[scannedCall]*scannedFunc
	found string  // position of the first such visit
	own   laneSet // the lane of the actor being scanned
}

// scannedCall is a function with the packed values of its free variables and
// parameters, as far as setup fixed them, and the lane of the actor that
// calls it.
type scannedCall struct {
	fn     *ssa.Function
	values int64
	own    laneSet
}

// scannedFunc describes the calls of a function.
type scannedFunc struct {
	parks   bool   // the call can reach a scheduling point
	indexes []bool // the parameters that select a lane
}

// findLaneScans records the registers that select a lane and returns the
// position of code that keeps its place among the lanes over a step.
func (s *image) findLaneScans() string {
	s.indexed.indexes = map[*ssa.Function][]int{}
	c := &laneScan{image: s, funcs: map[scannedCall]*scannedFunc{}}
	for i, t := range s.actors {
		c.own = 0
		if i -= s.indexed.first; i >= 0 && i < s.indexed.n {
			c.own = 1 << i
		}
		for _, f := range t.clone().frames {
			c.function(f.fn, f.regs[:len(f.fn.FreeVars)+len(f.fn.Params)])
		}
	}
	return c.found
}

// value returns what x holds after setup, or zero if that is unknown.
func (c *laneScan) value(x ssa.Value, env map[ssa.Value]int64) int64 {
	switch x := x.(type) {
	case *ssa.FreeVar, *ssa.Parameter:
		return env[x]
	case *ssa.UnOp:
		if addr := c.value(x.X, env); x.Op == token.MUL && addr > 0 && addr < c.fixedEnd && width(x.Type()) == 1 {
			return c.load(addr)
		}
	case *ssa.FieldAddr:
		if addr := c.value(x.X, env); addr > 0 {
			return addr + offset(x.X.Type().Underlying().(*types.Pointer).Elem().Underlying().(*types.Struct), x.Field)
		}
	}
	return 0
}

// arguments returns the values of args, followed by unknown ones.
func (c *laneScan) arguments(args []ssa.Value, unknown int, env map[ssa.Value]int64) []int64 {
	values := make([]int64, len(args)+unknown)
	for i, v := range args {
		values[i] = c.value(v, env)
	}
	return values
}

// lane reports whether a selects data of one lane.
func (c *laneScan) lane(a *ssa.IndexAddr, env map[ssa.Value]int64) bool {
	base, n := c.value(a.X, env), int64(0)
	elem := width(a.Type().Underlying().(*types.Pointer).Elem())
	switch t := a.X.Type().Underlying().(type) {
	case *types.Slice:
		if base == 0 {
			return false
		}
		base, n = c.values[base][0], c.values[base][1]
	case *types.Pointer:
		n = t.Elem().Underlying().(*types.Array).Len()
	}
	if i, ok := a.Index.(*ssa.Const); ok {
		base, n = base+i.Int64()*elem, 1
	}
	if base <= 0 || base >= c.fixedEnd {
		return false
	}
	return slices.ContainsFunc(c.indexed.names[base:min(base+n*elem, c.fixedEnd)], func(set laneSet) bool { return set != 0 })
}

// other reports whether setup fixed addr in the data of lanes other than the
// scanned actor's. Following such a pointer selects a lane, like a constant
// index does.
func (c *laneScan) other(addr int64) bool {
	if addr <= 0 || addr >= c.fixedEnd {
		return false
	}
	set := c.indexed.names[addr]
	return set != 0 && set != c.indexed.all && set&c.own == 0
}

// ordered reports whether an index visits the lanes in a fixed order, like a
// constant or a loop counter.
func ordered(x ssa.Value) bool {
	switch x := x.(type) {
	case *ssa.Const, *ssa.Phi:
		return true
	case *ssa.BinOp:
		return ordered(x.X) && ordered(x.Y)
	case *ssa.Convert:
		return ordered(x.X)
	case *ssa.ChangeType:
		return ordered(x.X)
	}
	return false
}

// function scans fn, given the values of its free variables and parameters or
// zero for those that setup did not fix.
func (c *laneScan) function(fn *ssa.Function, values []int64) *scannedFunc {
	call := scannedCall{fn, c.pack(values...), c.own}
	if r := c.funcs[call]; r != nil {
		return r
	}
	r := &scannedFunc{indexes: make([]bool, len(fn.Params))}
	c.funcs[call] = r
	env := map[ssa.Value]int64{}
	for i, v := range fn.FreeVars {
		env[v] = values[i]
	}
	for i, v := range fn.Params {
		env[v] = values[len(fn.FreeVars)+i]
	}
	f := c.program.function(fn)
	// kept holds the values that tell lanes apart, and roles the registers
	// that select one.
	kept := map[ssa.Value]bool{}
	roles := map[int]bool{}
	var role func(x ssa.Value, inOrder bool)
	role = func(x ssa.Value, inOrder bool) {
		if _, ok := x.(*ssa.Const); ok {
			return
		}
		if i, ok := x.(*ssa.Parameter); ok {
			r.indexes[slices.Index(fn.Params, i)] = true
		}
		if roles[f.slots[x]] {
			return
		}
		roles[f.slots[x]] = true
		kept[x] = kept[x] || inOrder
		switch x := x.(type) {
		case *ssa.BinOp:
			role(x.X, inOrder)
			role(x.Y, inOrder)
		case *ssa.Convert:
			role(x.X, inOrder)
		case *ssa.ChangeType:
			role(x.X, inOrder)
		}
	}
	var parks []int
	for pc, ins := range f.code {
		stop := false
		switch x := ins.(type) {
		case *ssa.IndexAddr:
			if c.lane(x, env) {
				role(x.Index, ordered(x.Index))
				kept[x] = ordered(x.Index)
			}
		case *ssa.Send, *ssa.Select:
			stop = true
		case *ssa.FieldAddr:
			kept[x] = c.other(c.value(x.X, env))
		case *ssa.UnOp:
			stop = x.Op == token.ARROW || x.Op == token.MUL && c.sharedMemory
			kept[x] = x.Op == token.MUL && c.other(c.value(x.X, env))
		case *ssa.Store:
			stop = c.sharedMemory
		case *ssa.MakeClosure:
			if callee := x.Fn.(*ssa.Function); intrinsic(callee) == "" && len(callee.Blocks) > 0 {
				c.function(callee, c.arguments(x.Bindings, len(callee.Params), env))
			}
		case *ssa.Call:
			callee := x.Call.StaticCallee()
			var free []int64
			if closure, ok := x.Call.Value.(*ssa.MakeClosure); ok {
				free = c.arguments(closure.Bindings, 0, env)
			} else if id := c.value(x.Call.Value, env); callee == nil && !x.Call.IsInvoke() && !cancelFunc(x.Call.Value.Type()) && id > 0 && c.values[id][0] != stopCallback {
				callee, free = c.list[c.values[id][0]].fn, c.values[id][1:]
			}
			if _, ok := x.Call.Value.(*ssa.Builtin); ok {
				break
			}
			if impl := c.replacements[callee]; impl != nil {
				callee = impl
			}
			name := intrinsic(callee)
			if name != "" || callee == nil || len(callee.Blocks) == 0 {
				stop = name == "" || c.yields[callee] || canPark(name)
				break
			}
			called := c.function(callee, slices.Concat(free, c.arguments(x.Call.Args, 0, env)))
			stop = called.parks
			for i, v := range x.Call.Args {
				if called.indexes[i] {
					role(v, ordered(v))
					kept[x] = kept[x] || ordered(v)
				}
			}
		}
		if stop {
			parks = append(parks, pc)
		}
	}
	r.parks = len(parks) > 0
	for i := range roles {
		if !slices.Contains(c.indexed.indexes[f.fn], i) {
			c.indexed.indexes[f.fn] = append(c.indexed.indexes[f.fn], i)
		}
	}
	for changed := true; changed; {
		changed = false
		for _, ins := range f.code {
			v, ok := ins.(ssa.Value)
			if !ok || kept[v] {
				continue
			}
			switch x := ins.(type) {
			case *ssa.BinOp:
				// A sum over several lanes treats them alike.
				kept[v] = kept[x.X] != kept[x.Y]
			case *ssa.UnOp, *ssa.FieldAddr, *ssa.Field, *ssa.Convert, *ssa.ChangeType, *ssa.MakeInterface, *ssa.Extract:
				kept[v] = kept[*ins.Operands(nil)[0]]
			}
			changed = changed || kept[v]
		}
	}
	for _, pc := range parks {
		for v, ok := range kept {
			i, reg := f.slots[v]
			if ok && reg && f.live[pc][i/64]>>(i%64)&1 != 0 && c.found == "" {
				pos := fn.Prog.Fset.Position(f.code[pc].Pos())
				c.found = fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
			}
		}
	}
	return r
}

// canPark reports whether an actor can suspend in a modeled call.
func canPark(name string) bool {
	for _, prefix := range []string{"sync.", "atomic.", "context.", "runtime.", "time.Sleep", "time.Timer.", "time.Ticker.", "libmodel.yield", "libmodel.cond", "schedtest.Actor."} {
		if strings.HasPrefix(name, prefix) {
			return name != "schedtest.Actor.Index"
		}
	}
	return false
}
