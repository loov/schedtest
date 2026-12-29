package schedtest

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestCompiledDeferredDivide(t *testing.T) {
	runStructCase(t, fixturePackage(structDir), "DeferredDivide", "divideResult", "")
}

func TestCompiledDeferredBounds(t *testing.T) {
	runStructCase(t, fixturePackage(structDir), "DeferredBounds", "deferredBounds", resultField)
}

func TestCompiledDeferPanic(t *testing.T) {
	runStructCase(t, fixturePackage(structDir), "DeferPanic", "deferredExit", resultField)
}

func TestCompiledDeferredReceive(t *testing.T) {
	pkg := fixturePackage(structDir)
	t.Run("DeferredReceive", func(t *testing.T) {
		p := pkg(t)
		fn := p.Func("DeferredReceive")
		for _, code := range [][]byte{fixedWithModel(t, fn), frameCode(t, fn, p.Func("receiveResult"))} {
			checkCompiledGraph(t, structDir, fn, code, 15, 23, 9, 18, 0)
		}
	})
	t.Run("DeferredReceivePanic", func(t *testing.T) { runStructCase(t, pkg, "DeferredReceivePanic", "receiveResult", "") })
}

func TestFixedDeferredClose(t *testing.T) {
	pkg := fixturePackage(selectDir)
	for _, name := range []string{"DeferredEarly", "DeferredOther", "DeferredLater", "DeferredTwice", "DeferredMix", "DeferredLoop", "DeferredNil", "DeferredRebind", "DeferredPointer", "DeferredClosure"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "deferred.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("DeferredProbe", func(t *testing.T) { checkFixedGraph(t, selectDir, pkg(t).Func("DeferredProbe"), 17, 26, 10, 16) })
	t.Run("DeferredOrder", func(t *testing.T) { checkFixedGraph(t, selectDir, pkg(t).Func("DeferredOrder"), 2, 2, 1, 1) })
	t.Run("DeferredOnly", func(t *testing.T) { checkFixedGraph(t, selectDir, pkg(t).Func("DeferredOnly"), 4, 5, 2, 2) })
	t.Run("DeferredHelper", func(t *testing.T) { checkFixedGraph(t, selectDir, pkg(t).Func("DeferredHelper"), 12, 18, 7, 11) })
	t.Run("DeferredPanic", func(t *testing.T) {
		compareFixedFixture(t, selectDir, "_checks/close_panic.go", fixedWithModel(t, pkg(t).Func("DeferredPanic")), pkg(t).Func("DeferredPanic"))
	})
	t.Run("Run", func(t *testing.T) {
		runGoTests(t, selectDir, "TestCaseDeferredClose", "TestDeferredCloseShared")
	})
	m := fixturePackage(modelDir)
	t.Run("TestDeferredClose", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, m(t).Func("TestDeferredClose"), ""), 9, 12, 4, 6)
	})
	t.Run("fusedDeferredClose", func(t *testing.T) { checkFixedGraph(t, modelDir, m(t).Func("fusedDeferredClose"), 16, 24, 9, 16) })
}

func TestFixedAtomicClose(t *testing.T) {
	pkg := fixturePackage(selectDir)
	t.Run("ReverseClose", func(t *testing.T) { checkFixedGraph(t, selectDir, pkg(t).Func("ReverseClose"), 2, 2, 1, 1) })
	t.Run("OptionalStore", func(t *testing.T) {
		if _, err := compileFixedSetup(pkg(t).Func("OptionalStore")); err == nil || !strings.Contains(err.Error(), "atomicclose.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	t.Run("AtomicClose", func(t *testing.T) { checkFixedGraph(t, selectDir, pkg(t).Func("AtomicClose"), 18, 26, 9, 16) })
}

func TestCompiledSharedClose(t *testing.T) {
	pkg := fixturePackage(selectDir)
	t.Run("DeferredOrder", func(t *testing.T) { checkSharedLoop(t, selectDir, pkg(t).Func("DeferredOrder"), 4, 4, 1, 1) })
	t.Run("DeferredOnly", func(t *testing.T) { checkSharedLoop(t, selectDir, pkg(t).Func("DeferredOnly"), 12, 18, 7, 10) })
	t.Run("DeferredHelper", func(t *testing.T) { checkSharedLoop(t, selectDir, pkg(t).Func("DeferredHelper"), 21, 33, 13, 53) })
	t.Run("AtomicClose", func(t *testing.T) { checkSharedLoop(t, selectDir, pkg(t).Func("AtomicClose"), 28, 43, 16, 47) })
}

func TestCompiledDeferredFrames(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, tc := range []struct {
		setup, helper, fixture   string
		states, steps, runs, all int
	}{
		{"DeferredPair", "deferredPair", "_checks/deferred_pair.go", 61, 61, 16, 16},
		{"DeferredElement", "deferredElement", "_checks/deferred_element.go", 60, 100, 42, 252},
	} {
		t.Run(tc.setup, func(t *testing.T) {
			fn := pkg(t).Func(tc.setup)
			check := func(t *testing.T, code []byte) {
				t.Helper()
				checkFixedFixture(t, structDir, tc.fixture, code)
				checkCompiledGraph(t, structDir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			}
			t.Run("expanded", func(t *testing.T) { check(t, fixedWithModel(t, fn)) })
			t.Run("framed", func(t *testing.T) {
				code := frameCode(t, fn, pkg(t).Func(tc.helper))
				if tc.setup == "DeferredElement" {
					checkFixedFixture(t, structDir, "_checks/defer_stack.go", code)
				}
				check(t, code)
			})
		})
	}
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

func TestCompiledRecoverResult(t *testing.T) {
	runStructCase(t, fixturePackage(structDir), "RecoverBool", "reportFault", "")
}

func TestCompiledRecoveryWrites(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("RecoveryWrites")
	t.Run("inline", func(t *testing.T) {
		checkFixedGraph(t, structDir, fn, 14, 17, 4, 4)
	})
	for _, target := range []string{"reportFault", "assignFault"} {
		t.Run(target, func(t *testing.T) {
			checkCompiledGraph(t, structDir, fn, frameCode(t, fn, pkg.Func(target)), 14, 17, 4, 4, 0)
		})
	}
}

// All four inner exits reach the outer choice. The model retains five
// more states after the inner call. Check every suffix of each merge.
func TestCompiledRecoverNested(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("NestedRecovery")
	t.Run("inline", func(t *testing.T) {
		checkFixedGraphMerges(t, structDir, fn, 11, 15, 5, 8, 5)
	})
	t.Run("frame", func(t *testing.T) {
		checkCompiledGraph(t, structDir, fn, frameCode(t, fn, pkg.Func("outerFault")), 11, 15, 5, 8, 5)
	})
}

func TestCompiledActorRecovery(t *testing.T) {
	t.Run("SharedMemory", func(t *testing.T) {
		runGoTests(t, structDir, "TestFaultSharedMemory")
	})
	runStructCase(t, fixturePackage(structDir), "RecoveredResult", "recoverResult", recoveredFields)
}

func TestCompiledRecoveryLoop(t *testing.T) {
	fn := loadTestPackage(t, structDir).Func("RecoveryLoop")
	compareFixedFixture(t, structDir, "_checks/recovery_loop.go", fixedWithModel(t, fn), fn)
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

func TestCompiledPanicReplacement(t *testing.T) {
	pkg := fixturePackage(selectDir)
	// A replacement on an ordinary return can leave the original
	// return after the new panic or the recovering defer's return.
	// Running the machine alone cannot observe that second exit.
	t.Setenv("GOFLAGS", os.Getenv("GOFLAGS")+" -vet=unreachable")
	for _, name := range []string{"LateEffect", "LateCall", "RepeatedPanic", "LatePointer", "HelperReplacement", "ConditionalReplacement"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "repanic.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("RecoverOnReturn", func(t *testing.T) {
		checkFixedGraph(t, selectDir, pkg(t).Func("RecoverOnReturn"), 2, 2, 1, 1)
	})
	t.Run("RecoverReplacement", func(t *testing.T) {
		checkFixedGraph(t, selectDir, pkg(t).Func("RecoverReplacement"), 1, 1, 1, 1)
	})
	for _, tc := range []struct {
		name     string
		labels   []string
		variants int
		observed string
		stores   []int32
	}{
		{"NonterminalPanic", []string{"run", "must run first"}, 1, "0", nil},
		{"ReplaceRecovery", []string{"run"}, 1, "0", nil},
		{"NestedRecover", []string{"run"}, 1, "0", nil},
		{"NilPanic", []string{"run"}, 1, "0", nil},
		{"NilAfterCleanup", []string{"run", "before", "atomic.StoreInt32"}, 1, "s.W0", []int32{0, 0, 1}},
		{"Replacement", []string{"run", "exit", "atomic.StoreInt32", "atomic.StoreInt32"}, 4, "s.W0", []int32{0, 0, 2, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := fixedWithModel(t, pkg(t).Func(tc.name))
			code = fmt.Appendf(code, "var stepsSSA = %#v\nvar storesSSA = %#v\nconst variantsSSA = %d\nfunc observedSSA(s worldSSA) int32 {return %s}\n", tc.labels, tc.stores, tc.variants, tc.observed)
			compareFixedFixture(t, selectDir, "_checks/repanic.go", code, pkg(t).Func(tc.name))
		})
	}
}
