package schedtest

import (
	"go/types"
)

// Both schedtest and native export aliases for handles defined here.
const searchPackage = "github.com/loov/schedtest/internal/search"

// special returns the qualified name only for the packages selected below.
func special(t types.Type) string {
	if n, ok := types.Unalias(t).(*types.Named); ok && n.Obj().Pkg() != nil {
		switch path := n.Obj().Pkg().Path(); path {
		case "runtime/trace", "syscall", "sync", "sync/atomic", "testing", "time", "context", "github.com/loov/schedtest", searchPackage:
			return path + "." + n.Obj().Name()
		}
	}
	return ""
}

// isSpecial checks an exact package path and type name in any package.
func isSpecial(t types.Type, path, name string) bool {
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == path && n.Obj().Name() == name
}

// specialKind looks up a named type directly in specialKinds, including
// packages outside special such as runtime. Avoid allocating the key on
// every call to width.
func specialKind(t types.Type) (traceKind, bool) {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || n.Obj().Pkg() == nil {
		return 0, false
	}
	var buf [64]byte
	key := append(append(append(buf[:0], n.Obj().Pkg().Path()...), '.'), n.Obj().Name()...)
	k, ok := specialKinds[string(key)]
	return k, ok
}

// specialKinds lists the types the model keeps in one word and how the
// collector traces that word. Actor and Scenario are handles that the
// scenario only reaches through pointers.
var specialKinds = map[string]traceKind{
	"runtime.TypeAssertionError": traceScalar, // Index into modelExecution.assertions.
	"sync/atomic.Value":          traceBox,

	"sync/atomic.Pointer":     traceAddress,
	"runtime/trace.Task":      traceAddress,
	"sync.copyChecker":        traceAddress, // Cond remembers its address on first use.
	"sync.notifyList":         traceScalar,  // Waiters live on their actors.
	"sync.Map":                traceAddress,
	"sync.Locker":             traceAddress,
	"context.Context":         traceAddress,
	"context.CancelFunc":      traceAddress,
	"context.CancelCauseFunc": traceAddress,

	"sync/atomic.Bool":    traceScalar,
	"sync/atomic.Int32":   traceScalar,
	"sync/atomic.Int64":   traceScalar,
	"sync/atomic.Uint32":  traceScalar,
	"sync/atomic.Uint64":  traceScalar,
	"sync/atomic.Uintptr": traceScalar,
	"testing.T":           traceScalar,
	"sync.Counter":        traceScalar,
	"sync.Mutex":          traceScalar,
	"sync.WaitGroup":      traceScalar,
	"sync.Once":           traceScalar,
	"sync.RWMutex":        traceScalar,
	"time.Time":           traceScalar,

	"github.com/loov/schedtest.History": traceScalar,
	searchPackage + ".Scheduler":        traceScalar,
	searchPackage + ".Actor":            traceHandle,
	searchPackage + ".Scenario":         traceHandle,
}

// opaqueLayout reports whether a value has a private representation.
// Also keep library internals such as the fields of time.Timer hidden.
func opaqueLayout(t types.Type) (traceKind, bool) {
	if k, ok := specialKind(t); ok {
		return k, true
	}
	return traceUnderlying, isSpecial(t, "time", "Timer") || isSpecial(t, "time", "Ticker")
}

func opaqueType(t types.Type) bool {
	_, opaque := opaqueLayout(t)
	return opaque
}

// width counts the words occupied by a value of t in memory.
func width(t types.Type) int64 {
	// Other types take one word, special or not. Skip building the
	// special name for them, since slice operations ask on every step.
	switch u := t.Underlying().(type) {
	case *types.Struct:
		if k, ok := specialKind(t); ok && k != traceHandle {
			return 1
		}
		return max(1, offset(u, u.NumFields()))
	case *types.Array:
		if k, ok := specialKind(t); ok && k != traceHandle {
			return 1
		}
		size := width(u.Elem())
		if u.Len() > maxWords/size {
			panic(limitation("array exceeds model allocation limit"))
		}
		return max(1, u.Len()*size)
	}
	return 1
}

// offset counts the words preceding field in the model's struct layout.
func offset(t *types.Struct, field int) int64 {
	var n int64
	for i := range field {
		n += width(t.Field(i).Type())
		if n > maxWords {
			panic(limitation("struct exceeds model allocation limit"))
		}
	}
	return n
}

// aggregate gives zero-filled memory the same identity as the SSA zero
// constant for its struct or array.
func (v *executor) aggregate(data []int64) int64 {
	for _, x := range data {
		if x != 0 {
			return v.pack(data...)
		}
	}
	return 0
}

// read loads a typed value, packing multiword data into a register.
func (v *executor) read(addr, n int64) int64 {
	if n == 1 {
		return v.Load(addr)
	}
	var buf [16]int64
	data := buf[:]
	if n > int64(len(buf)) {
		data = make([]int64, n)
	}
	data = data[:n]
	for i := range data {
		data[i] = v.Load(addr + int64(i))
	}
	return v.aggregate(data)
}

// write expands a register value into n words at addr.
func (v *executor) write(addr, n, x int64) {
	if n == 1 {
		v.Store(addr, x)
		return
	}
	for i := range n {
		var item int64
		if x != 0 {
			item = v.values[x][i]
		}
		v.Store(addr+i, item)
	}
}

// part extracts a field or element from a packed aggregate.
func (v *executor) part(x, total, start, n int64) int64 {
	if x == 0 || total == 1 {
		return x
	}
	if n == 1 {
		return v.values[x][start]
	}
	return v.aggregate(v.values[x][start : start+n])
}
