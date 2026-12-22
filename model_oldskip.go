package schedtest

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// The contract rewrite saves the value of old at the start of a call and
// after each lock that the call takes. Each value splits states that differ
// only in it, so the interpreter leaves out those that no assert can use:
//
//   - The value from the start, when every path to the assert holds a lock
//     that the call took. Any other call or actor could have released it, so
//     every unlock of that lock in the program has to release one that its
//     own call took, or the caller, see findGiven. The unlock of another
//     field is of another lock.
//   - The value from a lock, when each path to the assert unlocks the same
//     address first.
//
// Both compare addresses, not names. Two addresses are equal when they lead
// through the same fields from one SSA register that was not computed again
// in between. A load counts as computed again, except from a variable or a
// field that the program sets only while it creates it.
//
// A value that is left out by mistake stops the run with a limitation when
// an assert needs it, see loadOld. No other value takes its place.

// lockAddr is the address of a lock: the fields that lead there from a
// register. A read lock has a path of its own.
type lockAddr struct {
	base ssa.Value
	path string
}

// lockField is the struct field that holds a lock, or empty for a lock that
// can be anywhere.
type lockField struct {
	in   *types.Struct
	at   int
	read bool
}

// fieldOf returns the field that x is the address of.
func fieldOf(x *ssa.FieldAddr) lockField {
	return lockField{in: x.X.Type().Underlying().(*types.Pointer).Elem().Underlying().(*types.Struct), at: x.Field}
}

// lockFieldOf returns the field that the lock at x is in.
func lockFieldOf(x ssa.Value) lockField {
	for {
		switch v := x.(type) {
		case *ssa.ChangeType:
			x = v.X
		case *ssa.MakeInterface:
			x = v.X
		case *ssa.FieldAddr:
			return fieldOf(v)
		default:
			return lockField{}
		}
	}
}

// meets reports whether locks of both fields can be one.
func (f lockField) meets(g lockField) bool {
	return f.in == nil || g.in == nil || f.at == g.at && f.read == g.read && types.IdenticalIgnoreTags(f.in, g.in)
}

// oldSkips holds the calls of contract.oldStart and contract.oldTaken that
// need no value.
type oldSkips struct {
	calls map[ssa.Instruction]bool
	once  map[ssa.Value]ssa.Value // see assignedOnce
	// waits holds the functions that can call Cond.Wait. It releases a lock
	// that a caller can hold.
	waits map[*ssa.Function]bool
	// values holds the functions that the program does more with than call
	// them, and invoked the names of the interface methods that it calls.
	values  map[*ssa.Function]bool
	invoked map[string]bool
	// closures holds the places that make a function literal or method value.
	closures map[*ssa.Function][]*ssa.MakeClosure
	written  map[*ssa.Global]bool // variables that the program can set
	// changing holds the fields that the program can set later, see fixed.
	changing []lockField
	// given holds the locks that a function releases for its callers.
	given map[*ssa.Function][]ownLock
	// missing gets each unlock of a lock that the call did not take.
	missing func(lockOperation)
	// replaced maps library functions to the code that runs in their place.
	replaced map[*ssa.Function]*ssa.Function
}

// lockOperation is what an instruction does to a lock.
type lockOperation struct {
	name  string // Lock, TryLock, Unlock, their read versions, Wait, or empty
	addr  lockAddr
	field lockField
	// direct says that the lock is a sync.Mutex or sync.RWMutex for sure.
	direct bool
}

func (k *oldSkips) operation(c *ssa.CallCommon) lockOperation {
	at := func(name string, x ssa.Value, read, direct bool) lockOperation {
		op := lockOperation{name: name, direct: direct, field: lockFieldOf(x)}
		op.field.read = read
		more := ""
		if read {
			more = " read"
		}
		op.addr = k.address(x, more)
		return op
	}
	if c.IsInvoke() {
		switch name := c.Method.Name(); name {
		case "Lock", "Unlock":
			if sig := c.Signature(); sig.Params().Len()+sig.Results().Len() == 0 {
				return at(name, c.Value, false, false)
			}
		}
		return lockOperation{}
	}
	switch full := intrinsic(c.StaticCallee()); full {
	case "sync.Cond.Wait":
		return lockOperation{name: "Wait"}
	case "sync.Mutex.Lock", "sync.Mutex.TryLock", "sync.Mutex.Unlock", "sync.RWMutex.Lock", "sync.RWMutex.TryLock", "sync.RWMutex.Unlock":
		return at(full[strings.LastIndexByte(full, '.')+1:], c.Args[0], false, true)
	case "sync.RWMutex.RLock", "sync.RWMutex.TryRLock", "sync.RWMutex.RUnlock":
		return at(full[strings.LastIndexByte(full, '.')+1:], c.Args[0], true, true)
	}
	return lockOperation{}
}

// address returns the address in x, with more after its path.
func (k *oldSkips) address(x ssa.Value, more string) lockAddr {
	for {
		switch v := x.(type) {
		case *ssa.FieldAddr:
			x, more = v.X, fmt.Sprintf(".%d%s", v.Field, more)
		case *ssa.ChangeType:
			x = v.X
		case *ssa.MakeInterface:
			x = v.X
		case *ssa.UnOp:
			if f, ok := v.X.(*ssa.FieldAddr); ok && v.Op == token.MUL && k.fixed(f) {
				x, more = f, "*"+more
				continue
			}
			if v.Op == token.MUL {
				if root := k.assignedOnce(v.X); root != nil {
					return lockAddr{root, "*" + more}
				}
			}
			return lockAddr{x, more}
		default:
			return lockAddr{x, more}
		}
	}
}

// assignedOnce returns the variable that the address x stands for, when only
// one store in the program writes it, or nil. x is a local variable or one
// that a function literal captured.
func (k *oldSkips) assignedOnce(x ssa.Value) ssa.Value {
	if root, ok := k.once[x]; ok {
		return root
	}
	k.once[x] = nil // for a literal that captures its own variable
	var root ssa.Value
	switch x := x.(type) {
	case *ssa.FreeVar:
		fn := x.Parent()
		i := slices.Index(fn.FreeVars, x)
		if fn.Parent() == nil || i < 0 {
			return nil // the wrapper of a method value
		}
		for _, block := range fn.Parent().Blocks {
			for _, ins := range block.Instrs {
				if c, ok := ins.(*ssa.MakeClosure); ok && c.Fn == fn {
					root = k.assignedOnce(c.Bindings[i])
				}
			}
		}
	case *ssa.Alloc:
		// A store in the block of the variable runs once for each of them.
		if stores, ok := storesTo(x); ok && len(stores) == 1 && stores[0].Block() == x.Block() {
			root = x
		}
	case *ssa.Global:
		if !k.written[x] {
			root = x
		}
	}
	k.once[x] = root
	return root
}

// fixed reports whether the field at x keeps the value that it got when the
// struct was created.
func (k *oldSkips) fixed(x *ssa.FieldAddr) bool {
	return !slices.ContainsFunc(k.changing, fieldOf(x).meets)
}

// findChanges fills changing and written.
func (k *oldSkips) findChanges(fns []*ssa.Function) {
	change := func(f lockField) {
		if !slices.ContainsFunc(k.changing, func(g lockField) bool { return g.in != nil && g.meets(f) }) {
			k.changing = append(k.changing, f)
		}
	}
	// whole notes a write of a value of type t. A field deeper inside t only
	// has a value when a store that onlySet refuses gave it one.
	whole := func(t types.Type) {
		if u, ok := t.Underlying().(*types.Struct); ok {
			for i := range u.NumFields() {
				change(lockField{in: u, at: i})
			}
		}
	}
	for _, fn := range fns {
		for ins := range instructions(fn) {
			if x, ok := ins.(*ssa.FieldAddr); ok && !onlySet(x) {
				change(fieldOf(x))
			}
			if x, ok := ins.(*ssa.Store); ok {
				if g, ok := x.Addr.(*ssa.Global); ok {
					k.written[g] = true
				}
				if a, ok := x.Addr.(*ssa.Alloc); !ok || !creates(a, x) {
					whole(x.Val.Type())
				}
				continue
			}
			for _, op := range ins.Operands(nil) {
				if x, ok := (*op).(*ssa.Global); ok {
					if load, ok := ins.(*ssa.UnOp); !ok || load.Op != token.MUL {
						k.written[x] = true
					}
				}
			}
			// errors.As writes through a pointer that it gets in an interface.
			// No other intrinsic writes a struct, and a copy to a slice only
			// has fields that a store to an element set before.
			if x, ok := ins.(*ssa.MakeInterface); ok {
				if ptr, ok := x.X.Type().Underlying().(*types.Pointer); ok && types.NewMethodSet(ptr.Elem()).Lookup(nil, "Error") != nil {
					whole(ptr.Elem())
				}
			}
		}
	}
}

// onlySet reports whether the program uses the field address x to load the
// field, to reach into it, or to set it while it creates the struct.
func onlySet(x *ssa.FieldAddr) bool {
	for _, ins := range *x.Referrers() {
		switch ins := ins.(type) {
		case *ssa.DebugRef, *ssa.UnOp, *ssa.FieldAddr, *ssa.IndexAddr:
		case *ssa.Store:
			a, ok := x.X.(*ssa.Alloc)
			if !ok || ins.Val == x || !creates(a, ins) {
				return false
			}
		default:
			t := x.Type().Underlying().(*types.Pointer).Elem()
			if _, ok := t.Underlying().(*types.Struct); !ok {
				return false
			}
		}
	}
	return true
}

// creates reports whether nothing but a set of another field uses the memory
// at a before the store.
func creates(a *ssa.Alloc, store *ssa.Store) bool {
	block := a.Block()
	if store.Block() != block {
		return false
	}
	from, to := slices.Index(block.Instrs, ssa.Instruction(a)), slices.Index(block.Instrs, ssa.Instruction(store))
	for _, ins := range block.Instrs[from+1 : max(from+1, to)] {
		if _, ok := ins.(*ssa.DebugRef); ok {
			continue
		}
		for _, op := range ins.Operands(nil) {
			switch x := (*op).(type) {
			case *ssa.Alloc:
				if x != a {
					continue
				}
				if _, ok := ins.(*ssa.FieldAddr); ok {
					continue
				}
				if s, ok := ins.(*ssa.Store); ok && s.Addr == a {
					continue
				}
				return false
			case *ssa.FieldAddr:
				if x.X != a {
					continue
				}
				if s, ok := ins.(*ssa.Store); !ok || s.Addr != x {
					return false
				}
			}
		}
	}
	return from < to
}

// storesTo returns the stores to the variable at x, also those in function
// literals. It reports false when something else can write the variable.
func storesTo(x ssa.Value) ([]*ssa.Store, bool) {
	var stores []*ssa.Store
	for _, ins := range *x.Referrers() {
		switch ins := ins.(type) {
		case *ssa.DebugRef, *ssa.UnOp:
		case *ssa.Store:
			if ins.Val == x {
				return nil, false
			}
			stores = append(stores, ins)
		case *ssa.MakeClosure:
			for i, b := range ins.Bindings {
				if b == x {
					more, ok := storesTo(ins.Fn.(*ssa.Function).FreeVars[i])
					if !ok {
						return nil, false
					}
					stores = append(stores, more...)
				}
			}
		default:
			return nil, false
		}
	}
	return stores, true
}

// ownLock is a lock that a call took on every path.
type ownLock struct {
	addr  lockAddr
	field lockField
	// deferred says that a deferred unlock releases it when the call ends.
	deferred bool
	// given says that a caller took it and lets the call release it.
	given bool
	// lost says that a Wait in a called function can have released it.
	lost bool
}

// ownLocks is what a call holds on every path to an instruction. other says
// that it holds a lock whose address nothing in the function has any more,
// or another one on each path. A nil *ownLocks stands for no path.
type ownLocks struct {
	locks []ownLock
	other bool
}

func (o *ownLocks) holds() bool {
	return o.other || slices.ContainsFunc(o.locks, func(l ownLock) bool { return !l.lost && !l.given })
}

// drop removes the locks for which match returns true, but not from the ones
// that the call holds.
func (o *ownLocks) drop(match func(l ownLock) bool) {
	o.locks = slices.DeleteFunc(slices.Clone(o.locks), func(l ownLock) bool {
		if !match(l) {
			return false
		}
		o.other = o.other || !l.lost && !l.given
		return true
	})
}

// meet returns what holds on the paths of both a and b.
func meet(a, b *ownLocks) *ownLocks {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	out := &ownLocks{}
	rest := slices.Clone(b.locks)
	for _, l := range a.locks {
		i := slices.IndexFunc(rest, func(m ownLock) bool { return m.addr == l.addr && m.deferred == l.deferred && m.given == l.given })
		if i >= 0 {
			l.lost = l.lost || rest[i].lost
			out.locks = append(out.locks, l)
			rest = slices.Delete(rest, i, i+1)
		}
	}
	out.other = !out.holds() && a.holds() && b.holds()
	return out
}

func (o *ownLocks) equal(p *ownLocks) bool {
	return p != nil && o.other == p.other && slices.Equal(o.locks, p.locks)
}

// step returns what the call holds after ins.
func (k *oldSkips) step(in ownLocks, ins ssa.Instruction) ownLocks {
	// find returns the index of the lock that an unlock releases, or -1. For
	// a read lock that is the one taken last.
	find := func(op lockOperation) int {
		for i, l := range slices.Backward(in.locks) {
			if l.addr == op.addr && !l.deferred {
				return i
			}
		}
		k.missing(op)
		return -1
	}
	switch ins := ins.(type) {
	case *ssa.Go:
		if op := k.operation(&ins.Call); strings.HasSuffix(op.name, "Unlock") {
			k.missing(op)
		}
	case *ssa.Defer:
		for _, op := range k.unlocks(&ins.Call) {
			if i := find(op); i >= 0 {
				in.locks = slices.Clone(in.locks)
				in.locks[i].deferred = true
			}
		}
	case *ssa.Call:
		if op := k.operation(&ins.Call); op.name == "Lock" || op.name == "RLock" {
			in.locks = append(slices.Clip(in.locks), ownLock{addr: op.addr, field: op.field})
			break
		}
		for _, op := range k.unlocks(&ins.Call) {
			if i := find(op); i >= 0 {
				in.locks = slices.Delete(slices.Clone(in.locks), i, i+1)
			}
		}
		if k.canWait(&ins.Call) {
			in.locks, in.other = slices.Clone(in.locks), false
			for i := range in.locks {
				in.locks[i].lost = true
			}
		}
	}
	return in
}

// unlocks returns the unlock that c is, or the ones that the called function
// makes for its caller.
func (k *oldSkips) unlocks(c *ssa.CallCommon) []lockOperation {
	if op := k.operation(c); strings.HasSuffix(op.name, "Unlock") {
		return []lockOperation{op}
	}
	fn := c.StaticCallee()
	var ops []lockOperation
	for _, l := range k.given[fn] {
		op := lockOperation{name: "Unlock", addr: l.addr, field: l.field}
		switch x := l.addr.base.(type) {
		case *ssa.Parameter:
			op.addr = k.address(c.Args[slices.Index(fn.Params, x)], l.addr.path)
		case *ssa.FreeVar:
			op.addr = k.address(c.Value.(*ssa.MakeClosure).Bindings[slices.Index(fn.FreeVars, x)], l.addr.path)
		}
		ops = append(ops, op)
	}
	return ops
}

// findValues fills values, invoked and closures.
func (k *oldSkips) findValues(fns []*ssa.Function) {
	for _, fn := range k.replaced {
		k.values[fn] = true
	}
	for _, fn := range fns {
		for ins := range instructions(fn) {
			var call *ssa.CallCommon
			if c, ok := ins.(*ssa.MakeClosure); ok {
				k.closures[c.Fn.(*ssa.Function)] = append(k.closures[c.Fn.(*ssa.Function)], c)
			}
			switch ins := ins.(type) {
			case *ssa.Call:
				call = &ins.Call
			case *ssa.Defer:
				call = &ins.Call
			case *ssa.DebugRef:
				continue
			}
			if c, ok := ins.(ssa.CallInstruction); ok && c.Common().IsInvoke() {
				k.invoked[c.Common().Method.Name()] = true
			}
			for _, op := range ins.Operands(nil) {
				if call != nil && op == &call.Value {
					continue
				}
				switch x := (*op).(type) {
				case *ssa.Function:
					if _, ok := ins.(*ssa.MakeClosure); !ok {
						k.values[x] = true
					}
				case *ssa.MakeClosure:
					k.values[x.Fn.(*ssa.Function)] = true
				}
			}
		}
	}
}

// findGiven fills given. A function can release a lock for its caller when
// the program only calls it by name, so that step sees each call and checks
// that the caller took the lock.
func (k *oldSkips) findGiven(fns []*ssa.Function) {
	given := map[*ssa.Function][]ownLock{}
	for _, fn := range fns {
		if len(fn.Blocks) == 0 || k.values[fn] || inModel(fn) || fn.Signature.Recv() != nil && k.invoked[fn.Name()] {
			continue
		}
		k.scan(fn, func(op lockOperation) {
			switch x := op.addr.base.(type) {
			case *ssa.Parameter, *ssa.FreeVar:
			case *ssa.Alloc:
				if x.Parent() == fn {
					return
				}
			default:
				return
			}
			l := ownLock{addr: op.addr, field: op.field, given: true}
			if !slices.Contains(given[fn], l) {
				given[fn] = append(given[fn], l)
			}
		}, func(ssa.Instruction, ownLocks) {})
	}
	k.given = given
}

// inModel reports whether fn belongs to the model of the standard library.
// It locks through an interface or for a Wait, which counts where the
// program calls it.
func inModel(fn *ssa.Function) bool {
	return fn.Pkg != nil && fn.Pkg.Pkg.Path() == libModelPath
}

// scan calls visit with what a call of fn holds before each instruction that
// it can reach, and missing for each unlock of a lock that it does not hold.
func (k *oldSkips) scan(fn *ssa.Function, missing func(lockOperation), visit func(ssa.Instruction, ownLocks)) {
	k.missing = func(lockOperation) {}
	states := k.own(fn)
	k.missing = missing
	for i, in := range states {
		if in == nil {
			continue
		}
		held := *in
		for _, ins := range fn.Blocks[i].Instrs {
			visit(ins, held)
			if _, ok := ins.(*ssa.Phi); !ok {
				held = k.step(held, ins)
			}
		}
	}
}

// along returns what the call holds at the start of next after block.
func (k *oldSkips) along(out ownLocks, block *ssa.BasicBlock, branch int) *ownLocks {
	next := block.Succs[branch]
	if cond, ok := block.Instrs[len(block.Instrs)-1].(*ssa.If); ok && branch == 0 {
		if call, ok := cond.Cond.(*ssa.Call); ok && call.Block() == block {
			if op := k.operation(&call.Call); strings.HasPrefix(op.name, "Try") {
				out.locks = append(slices.Clip(out.locks), ownLock{addr: op.addr, field: op.field})
			}
		}
	}
	// A phi takes over the locks that its operand leads to.
	edge := slices.Index(next.Preds, block)
	in := out
	in.drop(func(l ownLock) bool {
		phi, ok := l.addr.base.(*ssa.Phi)
		return ok && phi.Block() == next
	})
	for i, l := range in.locks {
		for _, ins := range next.Instrs {
			if phi, ok := ins.(*ssa.Phi); ok && phi.Edges[edge] == l.addr.base {
				in.locks = slices.Clone(in.locks)
				in.locks[i].addr.base = phi
				break
			}
		}
	}
	return &in
}

// own returns what each block of fn holds at its start. No lock in it has an
// address whose register the block can compute again. The paths that get there
// for the first time do not hold such a lock, and meet drops it.
func (k *oldSkips) own(fn *ssa.Function) []*ownLocks {
	in := make([]*ownLocks, len(fn.Blocks))
	in[0] = &ownLocks{locks: k.given[fn]}
	for work := []*ssa.BasicBlock{fn.Blocks[0]}; len(work) > 0; {
		block := work[len(work)-1]
		work = work[:len(work)-1]
		out := *in[block.Index]
		for _, ins := range block.Instrs {
			if _, ok := ins.(*ssa.Phi); !ok {
				out = k.step(out, ins)
			}
		}
		for i, next := range block.Succs {
			if held := meet(in[next.Index], k.along(out, block, i)); !held.equal(in[next.Index]) {
				in[next.Index] = held
				work = append(work, next)
			}
		}
	}
	return in
}

// canWait reports whether a call can run Cond.Wait. A nil map says that the
// program has none.
func (k *oldSkips) canWait(c *ssa.CallCommon) bool {
	if _, ok := c.Value.(*ssa.Builtin); ok || k.waits == nil {
		return false
	}
	// value reports whether a function value of type t can wait.
	value := func(t types.Type) bool {
		sig, ok := t.Underlying().(*types.Signature)
		if !ok {
			return false
		}
		for fn := range k.waits {
			if k.values[fn] && types.Identical(sig, fn.Signature) {
				return true
			}
		}
		return false
	}
	if c.IsInvoke() {
		for fn := range k.waits {
			if fn.Signature.Recv() != nil && fn.Name() == c.Method.Name() {
				return true
			}
		}
		return false
	}
	fn := c.StaticCallee()
	if fn == nil {
		return value(c.Value.Type())
	}
	if impl := k.replaced[fn]; impl != nil {
		fn = impl
	}
	if intrinsic(fn) != "" {
		return slices.ContainsFunc(c.Args, func(x ssa.Value) bool { return value(x.Type()) })
	}
	return k.waits[fn]
}

// skipOlds finds the values of old that no assert can use.
func (a *analysis) skipOlds() {
	k := &oldSkips{calls: map[ssa.Instruction]bool{}, once: map[ssa.Value]ssa.Value{}, written: map[*ssa.Global]bool{}, values: map[*ssa.Function]bool{}, closures: map[*ssa.Function][]*ssa.MakeClosure{}, invoked: map[string]bool{}, replaced: a.replacements}
	a.oldSkips = k.calls
	k.findChanges(a.functions)
	k.findValues(a.functions)
	k.findWaits(a.functions)
	k.findGiven(a.functions)
	type olds struct {
		starts []ssa.Instruction
		loads  []ownLocks // what the call holds at each load
	}
	var all []*olds
	// foreign holds the locks that another call than the one that took them
	// can release.
	var foreign []lockField
	for _, fn := range a.functions {
		if len(fn.Blocks) == 0 || inModel(fn) {
			continue
		}
		numbers := map[int64]*olds{}
		number := func(n int64) *olds {
			if numbers[n] == nil {
				numbers[n] = &olds{}
				all = append(all, numbers[n])
			}
			return numbers[n]
		}
		k.scan(fn, func(op lockOperation) {
			fields := []lockField{op.field}
			if x, ok := op.addr.base.(*ssa.FreeVar); ok && op.field.in == nil {
				// A method value has the address from where it was made.
				fields = nil
				for _, c := range k.closures[fn] {
					f := lockFieldOf(c.Bindings[slices.Index(fn.FreeVars, x)])
					f.read = op.field.read
					fields = append(fields, f)
				}
			}
			for _, f := range fields {
				if !slices.Contains(foreign, f) {
					foreign = append(foreign, f)
				}
			}
		}, func(ins ssa.Instruction, held ownLocks) {
			if n := oldNumber(ins, "contract.oldStart"); n != 0 {
				number(n).starts = append(number(n).starts, ins)
			}
			if n := oldNumber(ins, "contract.oldLoad"); n != 0 {
				number(n).loads = append(number(n).loads, held)
			}
			if n := oldNumber(ins, "contract.oldTaken"); n != 0 && k.released(ins, n) {
				k.calls[ins] = true
			}
		})
	}
	keeps := func(l ownLock) bool { return !l.lost && !l.given && !slices.ContainsFunc(foreign, l.field.meets) }
	for _, o := range all {
		if slices.ContainsFunc(o.loads, func(h ownLocks) bool {
			return !slices.ContainsFunc(h.locks, keeps) && (!h.other || len(foreign) > 0)
		}) {
			continue
		}
		for _, ins := range o.starts {
			k.calls[ins] = true
		}
	}
}

// findWaits fills waits.
func (k *oldSkips) findWaits(fns []*ssa.Function) {
	found := map[*ssa.Function]bool{}
	waits := false
	for _, fn := range fns {
		for ins := range instructions(fn) {
			if c, ok := ins.(ssa.CallInstruction); ok && k.operation(c.Common()).name == "Wait" {
				found[fn], waits = true, true
			}
		}
	}
	if !waits {
		return
	}
	k.waits = found
	for changed := true; changed; {
		changed = false
		for _, fn := range fns {
			for ins := range instructions(fn) {
				if c, ok := ins.(ssa.CallInstruction); ok && !found[fn] && k.canWait(c.Common()) {
					found[fn], changed = true, true
				}
			}
		}
	}
}

func instructions(fn *ssa.Function) func(func(ssa.Instruction) bool) {
	return func(yield func(ssa.Instruction) bool) {
		for _, block := range fn.Blocks {
			for _, ins := range block.Instrs {
				if !yield(ins) {
					return
				}
			}
		}
	}
}

// released reports whether no assert can use the value of the numbered old
// that the call at saves, because an unlock of the same address comes first
// on every path. An RUnlock can be for another read lock of the address, and
// the Unlock of a Locker need not release what its Lock took. The answer is
// false when nothing tells which lock was taken before at.
func (k *oldSkips) released(at ssa.Instruction, n int64) bool {
	taken, ok := k.takenBefore(at)
	if !ok {
		return false
	}
	type visit struct {
		block *ssa.BasicBlock
		from  int
		// moved says that the register in the address got another value.
		moved bool
	}
	seen := map[visit]bool{}
	work := []visit{{at.Block(), slices.Index(at.Block().Instrs, at) + 1, false}}
paths:
	for len(work) > 0 {
		v := work[len(work)-1]
		work = work[:len(work)-1]
		if seen[v] {
			continue
		}
		seen[v] = true
		for _, ins := range v.block.Instrs[v.from:] {
			if oldNumber(ins, "contract.oldLoad") == n {
				return false
			}
			if c, ok := ins.(*ssa.Call); ok && !v.moved {
				if op := k.operation(&c.Call); op.direct && op.name == "Unlock" && op.addr == taken {
					continue paths
				}
			}
			if x, ok := ins.(ssa.Value); ok && x == taken.base {
				v.moved = true
			}
		}
		for _, next := range v.block.Succs {
			work = append(work, visit{next, 0, v.moved})
		}
	}
	return true
}

// takenBefore returns the address of the mutex that the statement before the
// save at took. It reports false when it cannot tell.
func (k *oldSkips) takenBefore(at ssa.Instruction) (lockAddr, bool) {
	var taken lockAddr
	found, sure := false, true
	seen := map[*ssa.BasicBlock]bool{}
	var back func(block *ssa.BasicBlock, instrs []ssa.Instruction)
	back = func(block *ssa.BasicBlock, instrs []ssa.Instruction) {
		for _, ins := range slices.Backward(instrs) {
			c, ok := ins.(*ssa.Call)
			if !ok || strings.HasPrefix(intrinsic(c.Call.StaticCallee()), "contract.") {
				continue
			}
			op := k.operation(&c.Call)
			sure = sure && (!found || op.addr == taken)
			taken, found = op.addr, true
			return
		}
		sure = sure && len(block.Preds) > 0
		for _, p := range block.Preds {
			if !seen[p] {
				seen[p] = true
				back(p, p.Instrs)
			}
		}
	}
	block := at.Block()
	back(block, block.Instrs[:slices.Index(block.Instrs, at)])
	return taken, found && sure
}
