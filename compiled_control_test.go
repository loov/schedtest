package schedtest

import (
	_ "embed"
	"errors"
	"fmt"
	"go/scanner"
	"go/token"
	"path/filepath"
	"slices"
	"testing"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/fixturetest/fixtureargs"
)

func TestSnapshotDeferredClose(t *testing.T) {
	runModelProbes(t, []modelProbe{
		modelGraph("TestDeferredClose", 9, 12, 4, 6),
		modelGraph("fusedDeferredClose", 16, 24, 9, 16),
	})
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

import "github.com/loov/schedtest"
`)
	for _, tc := range cases {
		src = fmt.Appendf(src, `
func deferred%[1]s(a *schedtest.Actor, in <-chan int, data []int) (n int) {
	%[2]s
}
func Use%[1]s(s *schedtest.Scenario) {
	in := make(chan int,1)
	in <- 5
	data := []int{1,2}
	s.Go("caller",func(a *schedtest.Actor){deferred%[1]s(a,in,data)})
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
			_, err := compileSnapshot(fn)
			if tc.accepted {
				if err != nil {
					t.Errorf("%v", err)
				}
			} else if !diagnosticAt(err, "depth_bench_test.go", 0) {
				t.Errorf("want a source diagnostic, got %v", err)
			}
		})
	}
}

func TestCompiledRecoverAfterPark(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	fn := fixtureSetup(t, pkg.Func("TestRecoverAfterPark"), "")
	checkSnapshotGraph(t, modelDir, fn, 11, 16, 6, 7)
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
		{"Rewrite", "defer func(){failed=false}();defer func(){failed=recover()!=nil}()", true},
		{"AnotherCell", "var other bool; defer func(){other=recover()!=nil}();failed=other", false},
		{"ConditionalRegistration", "if a.Step(\"install\") {defer func(){failed=recover()!=nil}()}", false},
	}
	src := []byte(`package structcase

import "github.com/loov/schedtest"
func indirectRecover() any { return recover() }
`)
	for _, tc := range cases {
		src = fmt.Appendf(src, `
func recover%[1]s(a *schedtest.Actor) (failed bool) {
	%[2]s
	if a.Step("fail") { panic("failed") }
	return false
}
func Use%[1]s(s *schedtest.Scenario) {
	s.Go("caller",func(a *schedtest.Actor){recover%[1]s(a)})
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
			_, err := compileSnapshot(fn)
			if tc.accepted {
				if err != nil {
					t.Errorf("%v", err)
				}
			} else if !diagnosticAt(err, "depth_bench_test.go", 0) {
				t.Errorf("want a source diagnostic, got %v", err)
			}
		})
	}
}

// Check the whole deferred function. A wrapper receives nil from
// recover, and a call, captured pointer or other side effect needs
// real execution. An earlier helper defer must see a failed check.
func TestCompiledExpectPanicLimits(t *testing.T) {
	cases := []struct {
		name, body string
		ok         bool
	}{
		{"Alias", "defer check[alias]();panic(1)", true},
		{"Closure", "func(){defer func(){if recover()==nil{panic(1)}}();panic(2)}()", true},
		{"Earlier", "func(){defer consume();defer check[int]()}()", false},
		{"Repeated", "for range 2 {defer check[int]()};panic(2)", false},
		{"Inverse", "defer func(){if recover()!=nil{panic(1)}}();panic(1)", true},
		{"InverseCall", "defer func(){if recover()!=nil{panic(value())}}();panic(1)", false},
		{"Indirect", "defer func(){if checkIndirect()==nil{panic(1)}}();panic(1)", false},
		{"Pointer", "p:=new(int);defer func(){if recover()==nil{panic(*p)}}();panic(1)", false},
		{"TypedNil", "defer func(){if recover()==nil{panic((*int)(nil))}}();panic(1)", false},
		{"Call", "defer func(){if recover()==nil{panic(value())}}();panic(1)", false},
		{"Effect", "defer func(){if recover()==nil{panic(1)};value()}();panic(1)", false},
		{"Shadow", "recover:=checkIndirect;defer func(){if recover()==nil{panic(1)}}();panic(1)", false},
	}
	src := []byte(`package structcase
import "github.com/loov/schedtest"
type alias = int
func check[T ~int](){if recover()==nil{panic(T(1))}}
func checkIndirect() any{return recover()}
func value() int{return 1}
func consume(){recover()}
`)
	for _, tc := range cases {
		src = fmt.Appendf(src, "func Expect%s(s *schedtest.Scenario){s.Go(\"run\",func(a *schedtest.Actor){%s})}\n", tc.name, tc.body)
	}
	pkg := depthPackage(t, src)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := compileSnapshot(pkg.Func("Expect" + tc.name))
			if tc.ok {
				if err != nil {
					t.Fatal(err)
				}
			} else if !diagnosticAt(err, "depth_bench_test.go", 0) {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestSnapshotPanicCases(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"TestNativeAliasPanic", "TestNativeAliasPanic", "", pairedProbe("AliasPanic")},
		{"TestNativeCasePanic", "TestNativeCasePanic", "", pairedProbe("PanicCases", []bool{false, true})},
		{"TestNativeGenericIdentifier", "TestNativeGenericIdentifier", "", pairedProbe("PanicCases", []int{0, 1, 2, 3, 4, 5, 6})},
		{"TestNativeNamedPanic", "TestNativeNamedPanic", "", pairedProbe("PanicCases", []int{0, 1, 2, 3, 4, 5})},
	})
}

// TestRecover calls the same helper twice. The first callback panics
// while holding a mutex, and the second returns without taking a lock.
// A later lock by the actor requires the first callback's unlock.
func TestCompiledRecoverCallback(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	fn := fixtureSetup(t, pkg.Func("TestRecover"), "")
	checkSnapshotGraph(t, modelDir, fn, 4, 4, 1, 1)
}

func TestCompiledRecoverPayload(t *testing.T) {
	runModelProbes(t, []modelProbe{
		modelGraph("TestRecoverValue", 1, 1, 1, 1),
		modelGraph("TestRecoverRepanic", 11, 16, 6, 7),
	})
}

// A private recovery cell starts nil and can be read before the
// call or after a conditional call. Escapes still need managed frames.
func TestCompiledRecoverPayloadLimits(t *testing.T) {
	cases := []struct {
		name, body string
		ok         bool
	}{
		{"Alias", `var got box; func(){defer func(){got=recover()}();panic(1)}(); if got!=1{panic("bad")}`, true},
		{"Before", `var got any; if got!=nil{panic("bad")};func(){defer func(){got=recover()}();panic(1)}()`, true},
		{"Conditional", `var got any; if a.Step("take"){func(){defer func(){got=recover()}();panic(1)}()}; if got!=nil{a.Step("read")}`, true},
		{"Escape", `var got any;func(){defer func(){got=recover()}();panic(1)}(); consumePayload(&got)`, false},
		{"SideEffect", `var got any;func(){defer func(){a.Step("extra");got=recover()}();panic(1)}(); if got==nil{panic(1)}`, false},
		{"Indirect", `var got any;func(){defer func(){got=indirectPayload()}();panic(1)}(); if got==nil{panic(1)}`, false},
		{"Shadow", `var got any; recover:=func()any{return nil};func(){defer func(){got=recover()}();panic(1)}(); if got==nil{panic(1)}`, false},
		{"Reassign", `var got any;func(){defer func(){got=recover()}();panic(1)}();got=2;if got!=2{panic(1)}`, false},
		{"Repeated", `var got any;func(){defer func(){got=recover()}();defer func(){got=recover()}();panic(1)}(); if got==nil{panic(1)}`, false},
		{"ConditionalDefer", `var got any;func(){if a.Step("try"){defer func(){got=recover()}()};panic(1)}();if got!=nil{panic(1)}`, false},
		{"TypedNil", `var got any;func(){defer func(){got=recover()}();panic((*int)(nil))}();if got==nil{panic(1)}`, false},
		{"ReadError", `var got any;func(){defer func(){got=recover()}();panic(nil)}();if e,ok:=got.(error);ok && e==nil{panic(1)}`, false},
		{"Assertion", `var got any;func(){defer func(){got=recover()}();panic(1)}(); _=got.(string)`, false},
	}
	src := []byte(`package structcase
import "github.com/loov/schedtest"
type box = any
func consumePayload(p *any){*p = nil}
func indirectPayload() any {return recover()}
`)
	for _, tc := range cases {
		src = fmt.Appendf(src, "func Payload%s(s *schedtest.Scenario){s.Go(\"run\",func(a *schedtest.Actor){%s})}\n", tc.name, tc.body)
	}
	pkg := depthPackage(t, src)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := compileSnapshot(pkg.Func("Payload" + tc.name))
			if tc.ok {
				if err != nil {
					t.Fatal(err)
				}
			} else if !diagnosticAt(err, "depth_bench_test.go", 0) {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

// A large number of exits used to multiply the work at each read of
// the payload. Check that the generated source still builds.
func TestCompiledPayloadBudget(t *testing.T) {
	src := []byte(`package structcase
import "github.com/loov/schedtest"
`)
	for _, n := range []int{4, 257} {
		src = fmt.Appendf(src, `
func Budget%d(s *schedtest.Scenario) {
 s.Go("actor",func(a *schedtest.Actor){
  var got any
  func(){
   defer func(){got=recover()}()
   switch a.Choose("exit",%d){
`, n, n+1)
		for i := range n {
			src = fmt.Appendf(src, "case %d: return\n", i)
		}
		src = append(src, "}\npanic(1)\n}()\n"...)
		for range n {
			src = append(src, "if got==nil {return}\n"...)
		}
		src = append(src, "})\n}\n"...)
	}
	pkg := depthPackage(t, src)
	for _, name := range []string{"Budget4", "Budget257"} {
		code, err := compileSnapshot(pkg.Func(name))
		if err != nil {
			t.Fatal(err)
		}
		buildMachineTest(t, structDir, code, nil)
	}
}

func TestTypedLoops(t *testing.T) {
	// Reading a slice can add two shared accesses per iteration.
	long := graph(2, 2, 1, 1)
	long.graph.CrosscheckSteps = 8192
	checkTyped(t, loopDir, false, []typedFixture{
		{"capturedGroup", graph(8, 12, 5, 6)},
		{"capturedHelper", graph(2, 3, 2, 2)},
		{"integralConstants", graph(2, 3, 2, 2)},
		{"namedWords", graph(5, 5, 2, 2)},
		{"operandOrder", graph(2, 2, 1, 1)},
		{"arithmetic", graph(3, 3, 1, 1)},
		{"writeHelper", graph(1, 1, 1, 1)},
		{"paired", graph(15, 24, 10, 20)},
		{"updates", graph(71, 118, 52, 140)},
		{"capturedBound", graph(4, 4, 3, 3)},
		{"branch", graph(11, 13, 3, 3)},
		{"reset", graph(6, 7, 2, 2)},
		{"narrow", long},
		{"wraps", long},
		{"pointer", long},
		{"slice", long},
		{"nested", long},
		{"word", long},
		{"helper", long},
	})
}

func TestTypedContinuations(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{
		{"Callback", graph(6, 7, 2, 2)},
		{"CallbackSites", graph(5, 5, 1, 1)},
		{"InterleavedClosures", graph(2, 2, 1, 1)},
		{"ActorCapture", graph(8, 9, 2, 2)},
		{"Loop", graph(3, 3, 1, 1)},
		{"BranchCalls", graph(101, 164, 67, 428)},
		{"Repeat", graph(3, 3, 1, 1)},
		{"StackWrite", graph(10, 13, 5, 5)},
		{"SharedReturns", graph(35, 35, 8, 8)},
		{"StackTreeChoice", graph(47, 68, 25, 27)},
		{"StackCallers", graph(57, 97, 44, 110)},
		{"ActorEntries", graph(17, 33, 17, 30)},
		{"BranchLoop", graph(10, 13, 4, 4)},
		{"FramedCalls", graph(29, 36, 8, 8)},
		{"LocalOutput", graph(2, 2, 1, 1)},
		{"Records", graph(11, 14, 4, 4)}, {"RecordLoop", graph(3, 3, 1, 1)}, {"RecordClosure", graph(4, 5, 2, 2)},
		{"CatchDivision", graph(5, 6, 2, 2)},
		{"Ignored", graph(19, 25, 7, 8)},
		{"GuardedTree", graph(13, 15, 3, 3)},
		{"Recursion", graph(61, 75, 15, 15)},
		{"Trees", graph(5, 5, 1, 1)},
		{"DeepTree", graph(66, 66, 1, 1)},
		{"Multi", graph(20, 23, 4, 4)},
		{"Mutual", graph(1, 1, 1, 1)},
		{"DeepSum", graph(18, 18, 1, 1)},
		{"SwapDepths", graph(5, 5, 1, 1)},
		{"GuardPrefix", graph(3, 3, 1, 1)},
		{"ReturnGuard", graph(3, 3, 1, 1)},
	})
}

func TestTypedRejections(t *testing.T) {
	rejectTyped(t, "internal/compilertest/maps", "Rebound", "Unsupported", "NilWrite", "CheckWrite", "Growing", "TooLarge", "UnknownSize", "MapEscape", "ChangedOperand", "PausedOperand")
	rejectTyped(t, variantsDir, "panicReceiver")
	rejectTyped(t, "internal/compilertest/selectcase", "TypedNilPanic", "DeferredLoop", "DeferredRebind", "DeferredPointer")
	rejectTyped(t, loopDir, "checkRecurse")
	rejectTyped(t, caseDir, "oncePanic", "onceFault", "onceNil", "onceNested", "onceDefer", "onceAlternatives")
	rejectTyped(t, "internal/compilertest/scalars", "Unsupported", "SharedArgs", "LateStore", "AliasArgs", "PointerArg", "DynamicWidth", "NamedError")
	rejectTyped(t, rwDir, "EscapeLocker", "MutableLocker", "ReboundLocker")
	rejectTyped(t, mutexDir, "RebindCond", "ChangeLocker", "ReplaceSignal")
	rejectTyped(t, choicesDir, "Duplicate")
	rejectTyped(t, structDir, "replaceActor", "writeActor", "leakActor", "RepeatedCell")
	rejectTyped(t, structDir, "NilInterface", "PointerInterface", "ReadInterface", "PartialSwitch", "PointerSwitch", "LoopReceiver", "ReadForward", "PointerForward")
	rejectTyped(t, structDir, "RepeatedClosure", "NilCallback", "ReplaceCallback", "EscapeCallback", "RepeatedOutput", "RecordPointer", "ConditionalDefer", "Fields")
	rejectTyped(t, setupCallbackDir, "Mutable", "ActorStore", "Escaped", "Dynamic", "Nil", "Foreign")
	rejectTyped(t, setupHelperDir, "Recursive", "Nil", "CapturedStore", "NilResult")
	rejectTyped(t, waitGroupDir, "Underflow", "Overflow", "DeferredWait", "Indirect", "LoopDefer")
	rejectTyped(t, atomicDir, "LoopDefer", "Pointer", "Box", "Address", "WriteCheck", "Unknown")
}

// Require a diagnostic both here and in the package coverage survey.
var typedRejections = map[string][]string{
	"internal/compilertest/indexmem": {"ShortInitial", "ShortPublication", "ShortDynamicView", "ReplaceBeforeAppend", "DetachedAppend"},
	loopDir:                          {"checkPastEnd", "checkAfterLoop", "checkDifferentCells"},
	sliceDir:                         {"WrongRoot"},
	structDir:                        {"SharedSlots"},
}

func expectedRejections(dir string) []string {
	return typedRejections[filepath.ToSlash(filepath.Clean(dir))]
}

func TestTypedSafety(t *testing.T) {
	for dir, names := range typedRejections {
		t.Run(dir, func(t *testing.T) {
			native := "." + string(filepath.Separator) + filepath.FromSlash(dir)
			if !slices.Equal(expectedRejections(native), names) {
				t.Fatalf("coverage survey missed rejections for %q", native)
			}
			rejectTyped(t, dir, names...)
		})
	}
}

func rejectTyped(t *testing.T, dir string, names ...string) {
	t.Helper()
	pkg := loadTestPackage(t, dir)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			fn := pkg.Func(name)
			src, err := (compiler.Config{Depth: 8}).Machine(fn)
			if outcome := rejectionOutcome(src, err); outcome != "expected-rejection" {
				t.Fatalf("%s: %s (%d source bytes, error %v)", fn, outcome, len(src), err)
			}
		})
	}
}

// Both the direct compiler checks and the coverage survey require a
// source diagnostic without a partial snapshot.
func rejectionOutcome(src compiler.Source, err error) string {
	if err == nil {
		return "unexpected-acceptance"
	}
	d, ok := errors.AsType[*scanner.Error](err)
	if len(src) != 0 || !ok || d == nil || !d.Pos.IsValid() || d.Pos.Filename == "" {
		return "invalid-rejection"
	}
	return "expected-rejection"
}

func TestTypedRejectionOutcome(t *testing.T) {
	located := &scanner.Error{Pos: token.Position{Filename: "setup.go", Line: 5}}
	for _, tt := range []struct {
		src  compiler.Source
		err  error
		want string
	}{
		{nil, errors.Join(located), "expected-rejection"},
		{compiler.Source("package p"), nil, "unexpected-acceptance"},
		{compiler.Source("package p"), located, "invalid-rejection"},
		{nil, errors.New("unrelated failure"), "invalid-rejection"},
		{nil, &scanner.Error{Pos: token.Position{Line: 5}}, "invalid-rejection"},
		{nil, &scanner.Error{Pos: token.Position{Filename: "setup.go"}}, "invalid-rejection"},
	} {
		if got := rejectionOutcome(tt.src, tt.err); got != tt.want {
			t.Errorf("%d source bytes, error %v: got %s, want %s", len(tt.src), tt.err, got, tt.want)
		}
	}
}

func TestTypedDeferredReceives(t *testing.T) {
	faults := func(paths, panics int) machineChecks {
		return machineChecks{graph: &fixtureargs.Graph{Paths: paths, Panics: panics}}
	}
	checkTyped(t, structDir, false, []typedFixture{
		{"DeferredReceive", graph(15, 23, 9, 18)},
		{"DeferredReceivePanic", faults(18, 18)},
		{"DeferredDivide", faults(36, 18)},
	})
	checkTyped(t, structDir, true, []typedFixture{
		{"DeferredReceive", graph(73, 116, 44, 648)},
		{"DeferredReceivePanic", faults(448, 448)},
		{"DeferredDivide", faults(1096, 448)},
	})
}

func TestTypedDeferredResults(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{
		{"RecoverBool", graph(26, 35, 10, 16)},
		{"RecoveredResult", machineChecks{graph: graphCheck(10, 12, 4, 4, 1)}},
		{"DeferredPair", graph(61, 61, 16, 16)},
		{"DeferredElement", graph(60, 100, 42, 252)},
		{"RecoveryWrites", graph(14, 17, 4, 4)},
		{"NestedRecovery", machineChecks{graph: graphCheck(11, 15, 5, 8, 5)}},
	})
	checkTyped(t, structDir, true, []typedFixture{
		{"DeferredPair", graph(483, 483, 16, 16)},
		{"DeferredElement", graph(2055, 3984, 1931, 0)},
		{"RecoveryWrites", graph(79, 82, 4, 4)},
		{"NestedRecovery", machineChecks{graph: graphCheck(46, 50, 5, 8, 22)}},
		{"RecoverBool", machineChecks{graph: graphCheck(116, 125, 10, 16, 6)}},
		{"RecoveredResult", machineChecks{graph: graphCheck(35, 37, 4, 4, 1)}},
	})
}

func TestTypedPanicPayloads(t *testing.T) {
	checkTyped(t, "internal/compilertest/selectcase", false, []typedFixture{{"ExpectOuter", graph(5, 6, 2, 2)}, {"UnexpectedHelper", graph(5, 6, 2, 2)}})
	checkTyped(t, structDir, false, []typedFixture{
		{"PayloadTypes", graph(8, 13, 6, 6)},
		{"PayloadRuntime", graph(7, 11, 5, 5)},
		{"PayloadReplacement", graph(4, 6, 3, 3)},
		{"PayloadPaused", graph(4, 4, 1, 1)},
	})
	checkTyped(t, "internal/compilertest/selectcase", true, []typedFixture{{"ExpectOuter", graph(22, 23, 2, 2)}, {"UnexpectedHelper", graph(22, 23, 2, 2)}})
	checkTyped(t, structDir, true, []typedFixture{
		{"PayloadTypes", graph(108, 113, 6, 6)},
		{"PayloadRuntime", graph(52, 56, 5, 5)},
		{"PayloadReplacement", machineChecks{graph: graphCheck(8, 10, 3, 3, 2)}},
		{"PayloadPaused", graph(10, 10, 1, 1)},
	})
}

func TestTypedRecoveredValues(t *testing.T) {
	for _, shared := range []bool{false, true} {
		checkTyped(t, "internal/compilertest/selectcase", shared, []typedFixture{
			{"ExpectAfterRecovery", machineChecks{graph: &fixtureargs.Graph{Paths: 2, Panics: 1}}},
		})
	}
	pkg := loadTestPackage(t, modelDir)
	for _, row := range []string{"recover panic of a nil error", "recover panic of a zero value"} {
		t.Run(row, func(t *testing.T) {
			fn := fixtureSetup(t, pkg.Func("TestGoBehavior"), row)
			code, err := compileSnapshot(fn)
			if err != nil {
				t.Fatal(err)
			}
			checkCompiledGraph(t, modelDir, fn, appendModelFactory(fn, code), 1, 1, 1, 1, 0)
		})
	}
}

func TestTypedStackedRecovery(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{{"NestedDivision", graph(6, 7, 2, 2)}})
	checkTyped(t, structDir, true, []typedFixture{{"NestedDivision", graph(14, 15, 2, 2)}})
}
