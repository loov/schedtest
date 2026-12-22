package schedtest

import (
	"go/constant"
	"slices"

	"github.com/loov/schedtest/internal/contract"
	"golang.org/x/tools/go/ssa"
)

// An assert compares old(x) with the value x had when its call took the most
// recent lock that it still holds, or when the call started. The contract
// rewrite computes x at both places, and the interpreter keeps the values
// from a lock with that lock, so they go away when somebody releases it.

// A mark is the ID of a tuple that says which call took a lock. It starts
// with the depth of the call. Each value takes three words: the number of the
// old, the kind of value, and the value or the ID of a text that says why
// there is none. Values copy completely, so no mark refers to the heap. The
// mark is 0 when no running call has the lock as its own.
const (
	savedOld = iota
	failedOld
	missingOld
)

// marksOf returns the marks of the locks that t holds, in the order of
// heldBy.
func (s *image) marksOf(t *thread) []int64 {
	if t.held == 0 || !s.olds {
		return nil
	}
	held := s.values[t.held]
	return held[len(held)/2:]
}

// remark replaces each mark of t that is not 0 with the tuple that edit
// returns. edit can use the buffer for it.
func (v *Executor) remark(t *thread, edit func(mark, buf []int64) []int64) {
	marks := v.marksOf(t)
	if len(marks) == 0 {
		return
	}
	changed := false
	for i, id := range marks {
		if id == 0 {
			continue
		}
		mark := v.values[id]
		edited := edit(mark, v.markBuf[:0])
		if slices.Equal(edited, mark) {
			continue
		}
		if !changed {
			v.heldBuf, changed = append(v.heldBuf[:0], v.values[t.held]...), true
		}
		id = 0
		if len(edited) > 0 {
			v.markBuf = edited
			id = v.pack(edited...)
		}
		v.heldBuf[len(marks)+i] = id
	}
	if changed {
		t.held = v.pack(v.heldBuf...)
	}
}

// returned gives up the locks of the top frame of t, which is about to
// return. The caller of a Lock method takes them over, since the call is its
// way to take a lock.
func (v *Executor) returned() {
	if !v.olds || v.check {
		return
	}
	n := int64(len(v.t.frames))
	if v.taken == n {
		v.taken = 0
	}
	if v.t.held == 0 {
		return
	}
	passes := n > 1 && v.t.top().passesLocks
	if passes && wrapper(v.t.top().fn) {
		// A library function that gets a method value is the one to call it.
		caller := &v.t.frames[n-2]
		passes = caller.ops[caller.pc].call == ""
	}
	v.remark(v.t, func(mark, buf []int64) []int64 {
		switch {
		case mark[0] < n:
			return mark
		case passes:
			v.taken = n - 1
			return append(buf, n-1)
		}
		return nil
	})
}

// passesLocks reports whether a lock that fn takes belongs to its caller.
// That goes for the wrapper of a method value, for the methods of a type that
// can be locked like a sync.Mutex, and for the model of Cond.Wait.
func passesLocks(fn *ssa.Function) bool {
	if wrapper(fn) {
		return true
	}
	recv := fn.Signature.Recv()
	if fn.Pkg != nil && fn.Pkg.Pkg.Path() == libModelPath {
		return recv != nil && fn.Name() == "Lock" || slices.Contains([]string{"mutexLock", "rwMutexLock", "condLock", "condWait"}, fn.Name())
	}
	return recv != nil && fn.Object() != nil && contract.TakesLock(recv.Type(), fn.Object())
}

// startOld starts the save of an old value at the start of a call. It
// reports false in the contract of a caller.
func (v *Executor) startOld() bool {
	if !v.beginContract() {
		return false
	}
	v.saving = true
	return true
}

// takenOld is startOld after a call that can have taken a lock. where is the
// place of the call when it must have. last says that no other old follows
// for the same call.
func (v *Executor) takenOld(number int64, where string, last bool) bool {
	if v.check {
		return false
	}
	n := int64(len(v.t.frames))
	taken := v.taken == n
	if last {
		v.taken = 0
	}
	if !taken && where != "" {
		panic(limitation("old needs a sync.Mutex or sync.RWMutex, but the lock at " + where + " holds none"))
	}
	return taken && slices.ContainsFunc(v.marksOf(v.t), func(id int64) bool {
		return id != 0 && v.values[id][0] == n && valueOf(v.values[id], number) == nil
	}) && v.startOld()
}

// valueOf returns the kind and the value of the numbered old in mark, or nil.
func valueOf(mark []int64, number int64) []int64 {
	for i := 1; i < len(mark); i += 3 {
		if mark[i] == number {
			return mark[i+1 : i+3]
		}
	}
	return nil
}

// saveOld stores a value of the numbered old with the lock that the statement
// before took.
func (v *Executor) saveOld(number int64, kind, value int64) {
	n := int64(len(v.t.frames))
	v.remark(v.t, func(mark, buf []int64) []int64 {
		if mark[0] != n || valueOf(mark, number) != nil {
			return mark
		}
		return append(append(buf, mark...), number, kind, value)
	})
}

// endSave ends the contract that computed an old value.
func (v *Executor) endSave() {
	if v.saving {
		if v.log != nil {
			v.log.saveOld(v.t)
		}
		v.saving = false
		v.endContract(true)
	}
}

// failSave goes on after the save of an old value whose expression panicked.
// The run fails only if an assert uses the value.
func (v *Executor) failSave(text string) {
	if n := v.contractDepth; len(v.t.frames) > n {
		v.t.stack = v.t.stack[:v.t.frames[n].base]
		v.t.frames = v.t.frames[:n]
	}
	f := v.t.top()
	for {
		// Every way through the expression leads to the save.
		switch ins := f.code[f.pc].(type) {
		case *ssa.If, *ssa.Jump:
			f.pc = f.start[ins.Block().Succs[0]]
			continue
		case *ssa.Call:
			switch f.ops[f.pc].call {
			case "contract.oldSave":
				v.saveOld(f.ops[f.pc].old.number, failedOld, v.str(text))
				f.regs[f.ops[f.pc].dst] = 1
			case "contract.oldEntry":
				f.regs[f.ops[f.pc].dst] = v.pack(0, v.str(text))
			default:
				f.pc++
				continue
			}
			f.pc++
			v.endSave()
			return
		}
		f.pc++
	}
}

// loadOld returns the value of the numbered old at the most recent lock that
// the current call took and still holds. Without one it returns entry, the
// value from the start of the call. failed is the text of the panic that left
// none, and missing says why there can be none.
func (v *Executor) loadOld(number int64, missing string, failed, entry int64) int64 {
	n, from := int64(len(v.t.frames)), "start of the function"
	v.ownLocks() // another actor can release them
	for _, id := range slices.Backward(v.marksOf(v.t)) {
		if id == 0 || v.values[id][0] != n {
			continue
		}
		value := valueOf(v.values[id], number)
		if value == nil {
			panic(limitation("internal error: the last lock has no value for old"))
		}
		missing, failed, entry, from = "", 0, value[1], "last lock"
		switch value[0] {
		case failedOld:
			failed = value[1]
		case missingOld:
			missing = v.text[value[1]]
		}
		break
	}
	if missing == "" && v.text[failed] == contract.NoStart {
		missing = contract.NoStart
	}
	if missing != "" {
		panic(limitation(missing))
	}
	if text := v.text[failed]; text != "" {
		panic("old has no value from the " + from + ": " + text)
	}
	return entry
}

// dropOlds forgets the values that no assert can use any more, so that they
// do not tell states apart.
func (v *Executor) dropOlds() {
	v.taken = 0
	if !v.olds {
		return
	}
	v.remark(v.t, func(mark, buf []int64) []int64 {
		f := &v.t.frames[mark[0]-1]
		live := f.olds[f.pc]
		if len(live) == 0 && !f.passesLocks {
			return nil
		}
		buf = append(buf, mark[0])
		for i := 1; i < len(mark); i += 3 {
			if slices.Contains(live, mark[i]) {
				buf = append(buf, mark[i:i+3]...)
			}
		}
		return buf
	})
}

// liveOlds finds the numbers of the olds that each instruction can still lead
// to.
func (f *function) liveOlds() {
	f.olds = make([][]int64, len(f.code))
	for changed := true; changed; {
		changed = false
		for pc := len(f.code) - 1; pc >= 0; pc-- {
			var live []int64
			switch ins := f.code[pc].(type) {
			case *ssa.If, *ssa.Jump:
				for _, b := range ins.Block().Succs {
					live = append(slices.Clip(live), f.olds[f.start[b]]...)
				}
			case *ssa.Return, *ssa.Panic:
			default:
				live = f.olds[pc+1]
				if n := oldNumber(ins, "contract.oldLoad"); n != 0 {
					live = append(slices.Clip(live), n)
				}
			}
			slices.Sort(live)
			live = slices.Compact(live)
			if !slices.Equal(live, f.olds[pc]) {
				f.olds[pc], changed = live, true
			}
		}
	}
}

// oldNumber returns the number of the old that a call of a contract
// operation is about, or 0 when c calls something else.
func oldNumber(ins ssa.Instruction, name string) int64 {
	if c, ok := ins.(*ssa.Call); ok && intrinsic(c.Call.StaticCallee()) == name {
		return c.Call.Args[0].(*ssa.Const).Int64()
	}
	return 0
}

// oldCall holds the constant arguments of a call that the contract rewrite
// made for old.
type oldCall struct {
	number int64
	text   int64
	last   bool
}

// compileOld fills in the constant arguments of a call.
func (p *program) compileOld(op *operands, args []ssa.Value) {
	for _, x := range args {
		c, ok := x.(*ssa.Const)
		if !ok || c.Value == nil {
			continue
		}
		switch c.Value.Kind() {
		case constant.String:
			op.old.text = p.constant(c)
		case constant.Bool:
			op.old.last = constant.BoolVal(c.Value)
		}
	}
	if op.call != "contract.oldEntry" {
		op.old.number = args[0].(*ssa.Const).Int64()
	}
}

// oldOperation runs a call that the contract rewrite made for old.
func (v *Executor) oldOperation(name string, op *operands, args []ssa.Value) int64 {
	old := op.old
	switch name {
	case "contract.oldSkip":
		// skipOlds left out an oldStart or oldTaken.
		if old.last {
			v.taken = 0
		}
		return 0
	case "contract.oldStart":
		return boolWord(v.startOld())
	case "contract.oldEntry":
		x := v.eval(args[0])
		v.endSave()
		return v.pack(x, v.str(""))
	case "contract.oldTaken":
		return boolWord(v.takenOld(old.number, v.text[old.text], old.last))
	case "contract.oldSave":
		v.saveOld(old.number, savedOld, v.eval(args[1]))
		v.endSave()
	case "contract.oldMissing":
		v.saveOld(old.number, missingOld, old.text)
		v.endSave()
	case "contract.oldLoad":
		if text := v.text[old.text]; text != "" && text != contract.NoStart {
			return v.loadOld(old.number, text, old.text, v.eval(args[2]))
		}
		return v.loadOld(old.number, "", v.eval(args[1]), v.eval(args[2]))
	}
	return 1
}
