package typed

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"strconv"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

func nonnegative(v ssa.Value, fallback int) int {
	if v == nil {
		return fallback
	}
	if k, ok := v.(*ssa.Const); ok {
		if i, ok := constant.Int64Val(k.Value); ok && i >= 0 && int64(int(i)) == i {
			return int(i)
		}
	}
	return -1
}

func (c *compiler) bound(v ssa.Value, fallback int) int {
	if call, ok := v.(*ssa.Call); ok {
		if n, ok := c.size(call); ok {
			return n
		}
	}
	if v != nil {
		if k := c.known(v); k != nil {
			return nonnegative(k, -1)
		}
	}
	return nonnegative(v, fallback)
}

// A fixed view borrows the backing's members. Capacity matters even
// when a subsequent slice extends beyond the end of the current view.
func (c *compiler) view(x *ssa.Slice) bool {
	base := c.cells[x.X]
	if base == nil || !base.array || base.length != nil {
		return false
	}
	lo, hi, end := c.bound(x.Low, 0), c.bound(x.High, len(base.members)), c.bound(x.Max, cap(base.members))
	if lo < 0 || lo > hi || hi > end || end > cap(base.members) {
		return false
	}
	c.cells[x] = &cell{typ: x.Type(), array: true, field: base.field, offset: base.offset + lo, members: base.members[lo:hi:end]}
	return true
}

func (c *compiler) size(x *ssa.Call) (int, bool) {
	op, ok := x.Call.Value.(*ssa.Builtin)
	if !ok || len(x.Call.Args) != 1 {
		return 0, false
	}
	v := c.cells[x.Call.Args[0]]
	if v == nil || !v.array {
		return 0, false
	}
	switch op.Object() {
	case types.Universe.Lookup("len"):
		if v.length != nil {
			return 0, false
		}
		return len(v.members), true
	case types.Universe.Lookup("cap"):
		return cap(v.members), true
	}
	return 0, false
}

func (c *compiler) within(v ssa.Value, n int) bool {
	if i := nonnegative(v, -1); i >= 0 {
		return i < n
	}
	switch x := v.(type) {
	case *ssa.Call:
		if fn := x.Call.StaticCallee(); fn != nil {
			switch fn.Object() {
			case c.index:
				return len(c.entries) <= n
			case c.choose:
				count := nonnegative(x.Call.Args[2], -1)
				return count > 0 && count <= n
			}
		}
	case *ssa.BinOp:
		if x.Op == token.AND {
			mask := nonnegative(x.Y, -1)
			return mask >= 0 && mask < n
		}
	}
	return false
}

// A dynamic address is a checked offset. Keep the offset live across
// a pause, never a Go pointer into the snapshot being copied.
func (c *compiler) indexAddress(x *ssa.IndexAddr) bool {
	if c.address(x) != nil {
		return true
	}
	base := c.cells[x.X]
	if base == nil || !base.array || base.length != nil || !scalar(x.Index.Type()) || c.observers[x.Parent()] {
		return false
	}
	for _, use := range *x.Referrers() {
		switch u := use.(type) {
		case *ssa.DebugRef:
		case *ssa.Store:
			if u.Addr != x {
				return false
			}
		case *ssa.UnOp:
			if u.Op != token.MUL {
				return false
			}
		default:
			return false
		}
	}
	c.variable(x)
	c.cells[x] = &cell{typ: x.Type().Underlying().(*types.Pointer).Elem(), field: fmt.Sprintf("%s[%s]", base.field, c.vars[x])}
	if !c.within(x.Index, len(base.members)) {
		c.bounds = true
	}
	return true
}

func (c *compiler) emitIndex(x *ssa.IndexAddr) {
	if c.vars[x] == "" {
		return
	}
	base := c.cells[x.X]
	c.line("{")
	i := c.operand(x.Index, "index")
	if !c.within(x.Index, len(base.members)) {
		c.line("if uint64(%s)>=%d{", i, len(base.members))
		f := fault{panicType: "runtime.boundsError", text: fixed.AssertionPrefix(x.Parent(), x.Pos()) + "runtime error: index out of range [", index: x}
		if len(c.deferred) == 0 {
			c.recordFault(f)
			c.line("s.badIndex=uint64(%s);return", i)
		} else {
			c.line("s.badIndex=uint64(%s)", i)
			c.fail(f)
		}
		c.line("}")
	}
	c.line("%s=%d+int(%s)", c.vars[x], base.offset, i)
	c.line("}")
}

func (c *compiler) indexMessage(id int, f fault) {
	n := len(c.cells[f.index.X].members)
	signed := f.index.Index.Type().Underlying().(*types.Basic).Info()&types.IsUnsigned == 0
	c.line(`case %d:
 v:=s.badIndex
 suffix:=%q
 negative:=%t && int64(v)<0
 if negative{v= -v;suffix="]"}
 var digits [21]byte
 i:=len(digits)
 for {i--;digits[i]='0'+byte(v%%10);v/=10;if v==0{break}}
 if negative{i--;digits[i]='-'}
 return %q+string(digits[i:])+suffix,%q,false`, id, "] with length "+strconv.Itoa(n), signed, f.text, f.panicType)
}
