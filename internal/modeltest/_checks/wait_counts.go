package modeltest

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	// These scenarios contain a single int32, the WaitGroup counter.
	// Locate it once without depending on the generated field names.
	var fields [][]int
	var visit func(reflect.Type, []int)
	visit = func(typ reflect.Type, path []int) {
		switch typ.Kind() {
		case reflect.Int32:
			fields = append(fields, append([]int(nil), path...))
		case reflect.Struct:
			for i := range typ.NumField() {
				visit(typ.Field(i).Type, append(path, i))
			}
		}
	}
	visit(reflect.TypeOf(m.Initial), nil)
	if len(fields) != 1 {
		t.Fatalf("want a single counter, got %v", fields)
	}
	checkCount := func(s worldSSA, want int) {
		t.Helper()
		if n := reflect.ValueOf(s).FieldByIndex(fields[0]).Int(); n != int64(want) {
			t.Fatalf("want counter %d, got %d", want, n)
		}
	}
	checkCount(m.Initial, 2)
	access := m.Access(m.Initial, 0)
	if access.Unknown || (access.Write != 0) != (remainingSSA == 1) {
		t.Fatal(access)
	}
	for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}, {Reduction: schedtest.ReductionDynamicOrder, Verify: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
		checkCount(blockedState(t, m, opts), remainingSSA)
	}
}

func checkCompare(t *testing.T) {
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelReference}, {SharedMemory: true}, {Mode: schedtest.ModelCompare}} {
		m, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		blockedState(t, m, schedtest.Options{})
	}
}

func blockedState[S comparable](t *testing.T, m schedtest.Machine[S], opts schedtest.Options) S {
	t.Helper()
	_, err := m.Explore(opts)
	var f *schedtest.Failure
	if !errors.As(err, &f) || f.Cause != schedtest.Deadlock(0) || len(f.Path) != 1 {
		t.Fatal(opts, err)
	}
	if len(f.WaitFor) != 1 || f.WaitFor[0].Actor != 0 || f.WaitFor[0].Reason != fmt.Sprintf("counter is %d", remainingSSA) {
		t.Fatal(opts, f.WaitFor)
	}
	s := m.Resume(m.Initial, f.Path[0])
	if _, n := m.Offer(s, 0); n != 0 || m.Terminal(s) != f.Cause {
		t.Fatal(opts, s)
	}
	return s
}
