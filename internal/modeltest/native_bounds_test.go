package modeltest

import (
	"runtime"
	"testing"

	"github.com/loov/schedtest"
)

func nativeBound(which, index int) {
	xs := []int{1, 2}
	switch which {
	case 0, 1:
		_ = xs[index]
	case 2:
		_ = xs[:index]
	case 3:
		_ = xs[uint(index)]
	}
}

func otherBound(which, index int) {
	switch which {
	case 0:
		_ = []int{1}[index]
	case 1:
		_ = []int{1, 2}[uint(index)]
	case 2:
		_ = "ab"[:index]
	case 3:
		_ = []int{1, 2}[index]
	}
}

// Go omits the limit for negative indices, the signedness of a
// positive index and the kind of bound for negative slice bounds.
func TestNativeBoundsPanic(t *testing.T) {
	type input struct {
		Which, Index int
		Rethrow      bool
	}
	for which, index := range []int{-1, 3, -1, 3} {
		for _, rethrow := range []bool{false, true} {
			for _, replace := range []bool{false, true} {
				cfg := schedtest.ModelConfig{Interpret: useInterpreter}
				if replace {
					cfg.Replace = map[string]string{"modeltest.nativeBound": "otherBound"}
				}
				in := input{which, index, rethrow}
				m, err := schedtest.CompileCaseWithConfig(cfg, in, func(s *schedtest.Scenario, in input) {
					s.Go("actor", func(a *schedtest.Actor) {
						if in.Rethrow {
							defer func() { panic(recover()) }()
						}
						nativeBound(in.Which, in.Index)
					})
				})
				if err != nil {
					t.Fatal(err)
				}
				_, failure := m.Explore(schedtest.Options{})
				replay, err := m.ReplayNative(t, failure)
				if err != nil || replay.Native == nil || replay.Reproduced == replace {
					t.Errorf("%+v, replace %t, reproduced %t, failure %.140v, native %.140v, err %v", in, replace, replay.Reproduced, failure, replay.Native, err)
				}
			}
		}
	}
}

func TestNativeAssertionPayload(t *testing.T) {
	for which := range 3 {
		m, err := schedtest.CompileCase(which, func(s *schedtest.Scenario, which int) {
			s.Go("actor", func(*schedtest.Actor) {
				switch which {
				case 0:
					panic((*runtime.TypeAssertionError)(nil))
				case 1:
					panic(new(runtime.TypeAssertionError))
				case 2:
					defer func() { panic(recover()) }()
					_ = any(1).(string)
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		replay, err := m.ReplayNative(t, failure)
		if err != nil || !replay.Reproduced {
			t.Errorf("case %d, failure %.140v, native %.140v, err %v", which, failure, replay.Native, err)
		}
	}
}

func firstNativeFault(i int) {
	type X int
	type V []int
	var m map[any]int
	switch i {
	case 0:
		_ = any(X(1)).(string)
	case 1:
		_ = m[V{}]
	case 2:
		_ = any(1).(string)
	case 3:
		_ = m[[]int{}]
	}
}

func otherNativeFault(i int) {
	type X int
	type V []int
	var m map[any]int
	switch i {
	case 0:
		_ = any(X(1)).(string)
	case 1:
		_ = m[V{}]
	case 2:
		_ = any(int8(1)).(string)
	case 3:
		_ = m[[]byte{}]
	}
}

func TestNativeFaultIdentity(t *testing.T) {
	for i := range 4 {
		for _, rethrow := range []bool{false, true} {
			for _, replace := range []bool{false, true} {
				cfg := schedtest.ModelConfig{Interpret: useInterpreter}
				if replace {
					cfg.Replace = map[string]string{"modeltest.firstNativeFault": "otherNativeFault"}
				}
				type input struct {
					Which   int
					Rethrow bool
				}
				m, err := schedtest.CompileCaseWithConfig(cfg, input{i, rethrow}, func(s *schedtest.Scenario, in input) {
					s.Go("actor", func(a *schedtest.Actor) {
						if in.Rethrow {
							defer func() { panic(recover()) }()
						}
						firstNativeFault(in.Which)
					})
				})
				if err != nil {
					t.Fatal(err)
				}
				_, f := m.Explore(schedtest.Options{})
				r, err := m.ReplayNative(t, f)
				if i < 2 {
					if err == nil || r.Reproduced || r.Native != nil {
						t.Errorf("ambiguous %d rethrow=%t replace=%t: reproduced=%t err=%v", i, rethrow, replace, r.Reproduced, err)
					}
				} else if err != nil || r.Reproduced == replace {
					t.Errorf("case %d rethrow=%t replace=%t: reproduced=%t err=%v", i, rethrow, replace, r.Reproduced, err)
				}
			}
		}
	}
}
