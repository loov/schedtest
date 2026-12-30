package typed

import (
	"go/types"
	"runtime"

	codegen "github.com/loov/schedtest/internal/compiler"

	"golang.org/x/tools/go/ssa"
)

// The interface doesn't escape. Keep a dynamic panic word in the actor
// until its last deferred call has finished, then format it on demand.
func (c *compiler) panicBox(x *ssa.MakeInterface) bool {
	for _, user := range *x.Referrers() {
		if c.omit[user] {
			continue
		}
		switch user.(type) {
		case *ssa.DebugRef, *ssa.Panic:
		default:
			return false
		}
	}
	if !scalar(x.X.Type()) {
		return false
	}
	if n, ok := types.Unalias(x.X.Type()).(*types.Named); ok && (n.NumMethods() != 0 || c.panicType == nil) {
		return false
	}
	return true
}

func (c *compiler) panicFault(x *ssa.Panic) fault {
	prefix := codegen.AssertionPrefix(x.Parent(), x.Pos())
	if codegen.IsNilPanic(x) {
		return fault{text: prefix + new(runtime.PanicNilError).Error(), panicType: "*runtime.PanicNilError"}
	}
	v := x.X.(*ssa.MakeInterface).X
	typ := types.Typ[v.Type().Underlying().(*types.Basic).Kind()]
	f := fault{text: prefix + "panic: ", panicType: typ.Name(), raised: v}
	if c.panicType != nil {
		f.panicType = c.panicType(v.Type())
	}
	if k, ok := v.(*ssa.Const); ok {
		if text, ok := literal(k); ok {
			f.text += text
		} else {
			f.text += normalized(k).Value.ExactString()
		}
	} else {
		f.value = v
	}
	return f
}

func (c *compiler) emitPanic(x *ssa.Panic) {
	f := c.panicFault(x)
	if f.value == nil {
		c.fail(f)
		return
	}
	c.payloadFault(f, f.value, c.expr(f.value))
}

func (c *compiler) payloadFault(f fault, v ssa.Value, expr string) {
	// An address proof can remove the last bounds fault after scanning.
	// Reserve payload storage only for faults that reach emission.
	if textType(v.Type()) {
		c.textPayload = true
	} else {
		c.payload = true
	}
	f.value = v
	c.saveFault(f, func() {
		if textType(v.Type()) {
			c.line("s.text=%s", expr)
		} else if v.Type().Underlying().(*types.Basic).Kind() == types.Bool {
			c.line("if %s{s.payload=1}", expr)
		} else {
			c.line("s.payload=uint64(%s)", expr)
		}
	})
}

func (c *compiler) saveFault(f fault, save func()) {
	if len(c.deferred) == 0 {
		c.recordFault(f)
		save()
		c.line("return")
	} else {
		save()
		c.fail(f)
	}
}

func (c *compiler) payloadMessage(id int, f fault) {
	t := f.value.Type().Underlying().(*types.Basic)
	if t.Kind() == types.String {
		c.line("case %d:return %q+s.text,%q,false", id, f.text, f.panicType)
		return
	}
	if t.Kind() == types.Bool {
		c.line("case %d:if s.payload!=0{return %q,%q,false};return %q,%q,false", id, f.text+"true", f.panicType, f.text+"false", f.panicType)
		return
	}

	c.line(`case %d:
 v:=s.payload
 suffix:=%q
 negative:=%t && int64(v)<0
 if negative{v= -v;suffix=%q}
 var digits [21]byte
 i:=len(digits)
 for {i--;digits[i]='0'+byte(v%%10);v/=10;if v==0{break}}
 if negative{i--;digits[i]='-'}
 return %q+string(digits[i:])+suffix,%q,false`, id, f.suffix, t.Info()&types.IsUnsigned == 0, f.negative, f.text, f.panicType)
}
