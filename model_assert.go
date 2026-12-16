package schedtest

import (
	"fmt"
	"go/types"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// testHandle recognizes a testing.T handle even when captured through a
// pointer.
func testHandle(t types.Type) bool {
	if ptr, ok := t.(*types.Pointer); ok {
		if inner, ok := ptr.Elem().(*types.Pointer); ok {
			ptr = inner
		}
		return special(ptr.Elem()) == "testing.T"
	}
	return false
}

// handle stands in for a captured *testing.T so replay can record a failure
// without calling the host test.
func (v *Executor) handle(t types.Type) int64 {
	elem := t.(*types.Pointer).Elem()
	addr := v.allocate(1, elem)
	if _, ok := elem.(*types.Pointer); ok {
		v.Store(addr, v.handle(elem))
	}
	return addr
}

// assertion reports whether a call can fail the current actor through
// testing.T or Actor.
func assertion(name string) bool {
	switch name {
	case "testing.common.Fatal", "testing.common.Fatalf", "testing.common.Error", "testing.common.Errorf",
		"schedtest.Actor.Fatal", "schedtest.Actor.Fatalf":
		return true
	}
	return false
}

// boxed tags an interface value for dispatch or for formatting an assertion.
func (v *Executor) boxed(i *ssa.MakeInterface) int64 {
	x := v.eval(i.X)
	if id := v.box[i]; id != 0 {
		return -stackBase - v.pack(id, x)
	}
	for _, ref := range *i.Referrers() {
		if store, ok := ref.(*ssa.Store); ok && assertion(varargCall(store)) {
			b := i.X.Type().Underlying().(*types.Basic)
			return v.pack(int64(b.Kind()), x)
		}
	}
	return x
}

// assertionMessage formats a failure from the actor's saved arguments.
func (v *Executor) assertionMessage(name string, args []ssa.Value) string {
	base, n, _, _ := v.slice(args[len(args)-1])
	values := make([]any, n)
	for i := range values {
		id := v.Load(base + int64(i))
		if id == 0 {
			continue
		}
		data := v.values[id]
		t := types.Typ[data[0]]
		switch {
		case t.Info()&types.IsString != 0:
			values[i] = v.text[data[1]]
		case t.Info()&types.IsBoolean != 0:
			values[i] = data[1] != 0
		case t.Info()&types.IsUnsigned != 0:
			values[i] = uint64(data[1])
		default:
			values[i] = data[1]
		}
	}
	if strings.HasSuffix(name, "f") {
		return fmt.Sprintf(v.text[v.eval(args[1])], values...)
	}
	return strings.TrimSuffix(fmt.Sprintln(values...), "\n")
}
