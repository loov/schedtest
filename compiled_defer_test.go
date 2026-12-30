package schedtest

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestFixedDeferredClose(t *testing.T) {
	m := fixturePackage(modelDir)
	t.Run("TestDeferredClose", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, m(t).Func("TestDeferredClose"), ""), 9, 12, 4, 6)
	})
	t.Run("fusedDeferredClose", func(t *testing.T) { checkFixedGraph(t, modelDir, m(t).Func("fusedDeferredClose"), 16, 24, 9, 16) })
}

// The panic path replays only scheduling effects. Reject captures
// that can change after registration, pauses that depend on a result,
// and faults inside the adjustment itself. A fault before the
// adjustment must still run its pauses.
func TestCompiledDeferLimits(t *testing.T) {
	cases := []struct {
		name, body string
		accepted   bool
	}{
		{"Receive", "defer func(){ n += <-in }(); return 1", true},
		{"Reassign", "defer func(){ n += <-in }(); in = nil; return 1", false},
		{"ReplaceActor", `defer func(){ a.Step("wait"); n++ }(); a = nil; return 1`, false},
		{"DynamicCount", `defer func(){ n += a.Choose("delta", n) }(); return 2`, false},
		{"ConditionalPause", `defer func(){ if n != 0 { a.Step("wait") } }(); return 1`, false},
		{"Loop", `for i:=0; i<2; i++ { defer func(){ a.Step("wait"); n++ }() }; return 1`, false},
		{"SafeIndex", `defer func(){ a.Step("wait"); n++ }(); return data[a.Choose("at",2)]`, true},
		{"IndexFault", `defer func(){ a.Step("wait"); n++ }(); return data[a.Choose("at",3)]`, true},
		{"FaultInDefer", `defer func(){ a.Step("wait"); n /= a.Choose("d",2) }(); return 4`, false},
	}
	src := []byte(`package structcase

import st "github.com/loov/schedtest"
`)
	for _, tc := range cases {
		src = fmt.Appendf(src, `
func deferred%[1]s(a *st.Actor, in <-chan int, data []int) (n int) {
	%[2]s
}
func Use%[1]s(s *st.Scenario) {
	in := make(chan int,1)
	in <- 5
	data := []int{1,2}
	s.Go("caller",func(a *st.Actor){deferred%[1]s(a,in,data)})
}
`, tc.name, tc.body)
	}
	pkg := depthPackage(t, src)
	for _, tc := range cases {
		fn, target := pkg.Func("Use"+tc.name), pkg.Func("deferred"+tc.name)
		if fn == nil || target == nil {
			t.Fatal("missing fixture", tc.name)
		}
		t.Run(tc.name, func(t *testing.T) {
			for _, frame := range []*ssa.Function{nil, target} {
				_, err := compileFixedMachine(fn, frame)
				if tc.accepted {
					if err != nil {
						t.Errorf("explicit=%t: %v", frame != nil, err)
					}
				} else if err == nil || !strings.Contains(err.Error(), "depth_bench_test.go:") {
					t.Errorf("explicit=%t: want a source diagnostic, got %v", frame != nil, err)
				}
			}
		})
	}
}

func TestCompiledRecoverAfterPark(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	fn := fixtureSetup(t, pkg.Func("TestRecoverAfterPark"), "")
	t.Run("inline", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fn, 11, 16, 6, 7)
	})
	t.Run("frame", func(t *testing.T) {
		code := frameCode(t, fn, pkg.Func("lockAfterPanic"))
		checkCompiledGraph(t, modelDir, fn, code, 11, 16, 6, 7, 0)
	})
}

func TestCompiledDeferredAcquire(t *testing.T) {
	pkg := loadTestPackage(t, mutexDir)
	fn := pkg.Func("DeferredAcquire")
	t.Run("inline", func(t *testing.T) {
		checkFixedGraph(t, mutexDir, fn, 4, 5, 2, 2)
	})
	t.Run("frame", func(t *testing.T) {
		code := frameCode(t, fn, pkg.Func("acquireAfterRecover"))
		checkCompiledGraph(t, mutexDir, fn, code, 4, 5, 2, 2, 0)
	})
}

// The result can be synthesized only if the deferred closure directly
// consumes the panic, has no other effects and writes the private bool.
// Calling a function named recover does not prove any of those things.
func TestCompiledRecoveryLimits(t *testing.T) {
	cases := []struct {
		name, body string
		accepted   bool
	}{
		{"Conditional", "defer func(){if r:=recover(); r!=nil {failed=true}}()", true},
		{"Assigned", "defer func(){failed=recover()!=nil}()", true},
		{"Shadow", "recover:=func() any{return nil}; defer func(){failed=recover()!=nil}()", false},
		{"Indirect", "defer func(){failed=indirectRecover()!=nil}()", false},
		{"CheckType", "defer func(){_,failed=recover().(string)}()", false},
		{"SideEffect", "defer func(){if recover()!=nil{a.Step(\"extra\");failed=true}}()", false},
		{"Second", "defer func(){failed=recover()!=nil}();defer func(){failed=recover()!=nil}()", false},
		{"Rewrite", "defer func(){failed=false}();defer func(){failed=recover()!=nil}()", false},
		{"AnotherCell", "var other bool; defer func(){other=recover()!=nil}();failed=other", false},
		{"ConditionalRegistration", "if a.Step(\"install\") {defer func(){failed=recover()!=nil}()}", false},
	}
	src := []byte(`package structcase

import st "github.com/loov/schedtest"
func indirectRecover() any { return recover() }
`)
	for _, tc := range cases {
		src = fmt.Appendf(src, `
func recover%[1]s(a *st.Actor) (failed bool) {
	%[2]s
	if a.Step("fail") { panic("failed") }
	return false
}
func Use%[1]s(s *st.Scenario) {
	s.Go("caller",func(a *st.Actor){recover%[1]s(a)})
}
`, tc.name, tc.body)
	}
	pkg := depthPackage(t, src)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fn, helper := pkg.Func("Use"+tc.name), pkg.Func("recover"+tc.name)
			if fn == nil || helper == nil {
				t.Fatal("missing recovery fixture")
			}
			for _, frame := range []*ssa.Function{nil, helper} {
				_, err := compileFixedMachine(fn, frame)
				if tc.accepted {
					if err != nil {
						t.Errorf("explicit=%t: %v", frame != nil, err)
					}
				} else if err == nil || !strings.Contains(err.Error(), "depth_bench_test.go:") {
					t.Errorf("explicit=%t: want a source diagnostic, got %v", frame != nil, err)
				}
			}
		})
	}
}
