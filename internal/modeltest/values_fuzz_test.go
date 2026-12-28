package modeltest

import (
	"runtime"
	"testing"

	"github.com/loov/schedtest"
)

type valueResult struct {
	Backing, Appended [8]byte
	Signed            int64
	Unsigned          uint64
	Equal, Returned   bool
	Panic             string
}

// evaluateValues runs unchanged in Go and in the interpreter.
func evaluateValues(x, y int64, op byte) (r valueResult) {
	for i := range r.Backing {
		r.Backing[i] = byte(x>>(8*i)) + byte(i)
	}
	i, j := int(x&3), int(y&3)
	copy(r.Backing[i:i+4], r.Backing[j:j+4])
	// Vary whether append reuses the array containing its source.
	a := r.Backing[: i : i+int(op>>6)+2]
	a = append(a, r.Backing[j:j+4]...)
	a[i]++
	copy(r.Appended[:], a)

	r.Signed = x*y + (x >> uint64(y))
	r.Unsigned = uint64(x) << uint64(y)
	var v any = x
	switch op & 3 {
	case 1:
		v = (*int)(nil)
	case 2:
		v = a
	case 3:
		v = nil
	}
	p := catchPanic(func() {
		switch op >> 2 & 7 {
		case 0:
			r.Signed, r.Unsigned = x/y, uint64(x)%uint64(y)
		case 1:
			r.Signed = x << y
		case 2:
			r.Equal = v == any(y)
		case 3:
			r.Equal = anyBox{v} == anyBox{v}
		case 4:
			r.Signed = v.(int64)
		case 5:
			panic(v)
		case 6:
			panic(catchPanic(func() { panic(v) }))
		case 7:
			r.Signed = int64(a[y])
		}
		r.Returned = true
	})
	switch z := p.(type) {
	case nil:
	case *runtime.PanicNilError:
		r.Panic = "panic(nil)"
	case *runtime.TypeAssertionError:
		r.Panic = "type assertion: " + z.Error()
	case runtime.Error:
		r.Panic = z.Error()
	case *int:
		r.Panic, r.Equal = "pointer", z == nil
	case int64:
		r.Panic, r.Signed = "integer", z
	case []byte:
		r.Panic, r.Equal = "slice", &z[0] == &a[0]
	default:
		r.Panic = "other"
	}
	return r
}

type valueCase struct {
	X, Y int64
	Op   byte
	Want valueResult
}

func compareValues(s *schedtest.Scenario, c valueCase) {
	s.Go("values", func(a *schedtest.Actor) {
		if got := evaluateValues(c.X, c.Y, c.Op); got != c.Want {
			a.Fatalf("interpreter %+v, Go %+v", got, c.Want)
		}
	})
}

// FuzzInterpreterValues changes the case input without rebuilding a Go binary.
func FuzzInterpreterValues(f *testing.F) {
	f.Add(int64(-1<<63), int64(-1), byte(0))
	f.Add(int64(-1), int64(0), byte(0))
	for op := range byte(32) {
		f.Add(int64(3), int64(op)-7, op|((op&3)<<6))
	}
	f.Fuzz(func(t *testing.T, x, y int64, op byte) {
		c := valueCase{x, y, op, evaluateValues(x, y, op)}
		m, err := schedtest.CompileCaseWithConfig(schedtest.ModelConfig{Interpret: useInterpreter}, c, compareValues)
		if err != nil {
			t.Fatal(err)
		}
		if st := m.Search(t, schedtest.Options{}); !st.Complete || st.Runs == 0 {
			t.Fatalf("inconclusive search: %+v", st)
		}
	})
}
