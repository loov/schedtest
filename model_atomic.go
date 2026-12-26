package schedtest

import (
	"go/types"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// atomicName maps functions and methods to the same operation. The suffix
// tells the interpreter how wide the value is and whether to trace it.
func atomicName(fn *ssa.Function) string {
	name := fn.Name()
	if r := fn.Signature.Recv(); r != nil {
		t, ok := r.Type().(*types.Pointer)
		if !ok {
			return ""
		}
		name += t.Elem().(*types.Named).Obj().Name()
	}
	for _, op := range []string{"Load", "Store", "Swap", "CompareAndSwap", "Add", "And", "Or"} {
		if typ, ok := strings.CutPrefix(name, op); ok {
			switch typ {
			case "Int32", "Uint32", "Int64", "Uint64", "Uintptr", "Bool", "Pointer", "Value":
				return "atomic." + name
			}
		}
	}
	return ""
}

// counterName runs the methods of a sync.Counter over a 64-bit integer as
// an atomic add and load. A narrower one would have to wrap at its own
// width, which the operation does not know. Floating-point counters can
// accumulate in an order other than the order of the calls.
func counterName(fn *ssa.Function) string {
	r := fn.Signature.Recv()
	if r == nil {
		return ""
	}
	t, ok := r.Type().(*types.Pointer)
	if !ok || special(t.Elem()) != "sync.Counter" {
		return ""
	}
	args := types.Unalias(t.Elem()).(*types.Named).TypeArgs()
	if args.Len() != 1 || !hasInfo(args.At(0), types.IsInteger) || gcSizes.Sizeof(args.At(0)) != 8 {
		return ""
	}
	switch fn.Name() {
	case "Add":
		return "atomic.AddCounter"
	case "Value":
		return "atomic.LoadCounter"
	}
	return ""
}

// atomic parks before the operation.
func (v *Executor) atomic(how behavior, name string, a words) (int64, outcome) {
	if how == parks {
		if name == "atomic.CompareAndSwapValue" && v.t.top().cas != 0 {
			return v.commitValue(a)
		}
		if v.park(name, 1) {
			return 0, stopped
		}
	}
	addr := a[0]
	if strings.HasPrefix(name, "atomic.Store") && name != "atomic.StoreValue" {
		v.Store(addr, atomicWord(name, a[1]))
		return 0, finished
	}
	if strings.HasPrefix(name, "atomic.Load") {
		return v.Load(addr), finished
	}
	var old int64
	if strings.HasSuffix(name, "Value") {
		verb := "store"
		switch name {
		case "atomic.SwapValue":
			verb = "swap"
		case "atomic.CompareAndSwapValue":
			verb = "compare and swap"
		}
		newValue := a[1]
		if name == "atomic.CompareAndSwapValue" {
			newValue = a[2]
		}
		if newValue == 0 {
			panic(libraryPanic("sync/atomic: " + verb + " of nil value into Value"))
		}
		typ := v.dynamicType(newValue)
		if name == "atomic.CompareAndSwapValue" && a[1] != 0 && !types.Identical(v.dynamicType(a[1]), typ) {
			panic(libraryPanic("sync/atomic: compare and swap of inconsistently typed values"))
		}
		old = v.Load(addr)
		if old != 0 && !types.Identical(v.dynamicType(old), typ) {
			panic(libraryPanic("sync/atomic: " + verb + " of inconsistently typed value into Value"))
		}
	} else {
		old = v.Load(addr)
	}
	x := a[1]
	result := old
	switch {
	case name == "atomic.CompareAndSwapValue":
		if !v.equalWords(old, x) {
			return 0, finished
		}
		if how == parks && old != 0 {
			v.t.top().cas = old
			return v.commitValue(a)
		}
		x, result = a[2], 1
	case strings.HasPrefix(name, "atomic.CompareAndSwap"):
		if old != x {
			return 0, finished
		}
		x, result = a[2], 1
	case strings.HasPrefix(name, "atomic.Store"):
		result = 0
	case strings.HasPrefix(name, "atomic.Add"):
		x += old
	case strings.HasPrefix(name, "atomic.And"):
		x &= old
	case strings.HasPrefix(name, "atomic.Or"):
		x |= old
	}
	x = atomicWord(name, x)
	if strings.HasPrefix(name, "atomic.Add") {
		result = x
	}
	v.Store(addr, x)
	return result, finished
}

// commitValue models the pointer CAS after Go has compared the values.
// A concurrent store can install an equal value in a different box.
// Keeping the observed word alive also lets a store restore the same box.
func (v *Executor) commitValue(a words) (int64, outcome) {
	if v.park("atomic.CompareAndSwapValue.commit", 1) {
		return 0, stopped
	}
	f := v.t.top()
	seen := f.cas
	f.cas = 0
	if v.Load(a[0]) != seen {
		return 0, finished
	}
	v.Store(a[0], a[2])
	return 1, finished
}

// Only atomic.Value.CompareAndSwap can distinguish two boxes holding
// equal data. Classify conversions once for programs that use it.
type boxStorage uint8

const (
	sharedBox boxStorage = iota // direct pointer or static data
	freshBox
	numberBox
	stringBox
)

func (b boxStorage) cached(x int64) bool {
	// runtime.convT16, convT32 and convT64 use staticuint64s.
	return b == numberBox && uint64(x) < 256 || b == stringBox && x == 0
}

func storageFor(src ssa.Value) boxStorage {
	t := src.Type()
	if _, ok := src.(*ssa.Const); ok || !types.Comparable(t) || gcSizes.Sizeof(t) == 0 {
		return sharedBox
	}
	// SSA builds a composite literal in a temporary and loads it at
	// the opening brace. Go can keep a constant literal in static data.
	if load, ok := src.(*ssa.UnOp); ok {
		if tmp, ok := load.X.(*ssa.Alloc); ok && tmp.Pos() == load.Pos() && constantInit(tmp, load) {
			return sharedBox
		}
	}
	// Single-element wrappers use the storage of their sole component.
	for {
		switch u := t.Underlying().(type) {
		case *types.Array:
			if u.Len() != 1 {
				return freshBox
			}
			t = u.Elem()
		case *types.Struct:
			if u.NumFields() != 1 {
				return freshBox
			}
			t = u.Field(0).Type()
		case *types.Pointer, *types.Chan:
			return sharedBox
		case *types.Basic:
			switch u.Kind() {
			case types.UnsafePointer, types.Bool, types.Int8, types.Uint8:
				return sharedBox
			case types.String:
				return stringBox
			case types.Complex64, types.Complex128:
				// The model word is a pair ID, not the data bits.
				return freshBox
			}
			return numberBox
		default:
			return freshBox
		}
	}
}

// constantInit recognizes a temporary used only to assemble constants
// and read the complete value once.
func constantInit(addr ssa.Value, load *ssa.UnOp) bool {
	for _, ref := range *addr.Referrers() {
		switch r := ref.(type) {
		case *ssa.DebugRef:
		case *ssa.UnOp:
			if r != load {
				return false
			}
		case *ssa.Store:
			if _, ok := r.Val.(*ssa.Const); !ok {
				return false
			}
		case *ssa.FieldAddr, *ssa.IndexAddr:
			if !constantInit(r.(ssa.Value), load) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// atomicWord applies the signed or unsigned truncation required by a 32-bit
// atomic, which Uintptr is on a 32-bit target.
func atomicWord(name string, x int64) int64 {
	if strings.HasSuffix(name, "Int32") {
		return int64(int32(x))
	}
	if strings.HasSuffix(name, "Uint32") {
		return int64(uint32(x))
	}
	if strings.HasSuffix(name, "Uintptr") {
		return int64(uint(x))
	}
	return x
}
