package schedtest

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestCompiledExpectPanic(t *testing.T) {
	pkg := fixturePackage(selectDir)
	t.Run("ExpectOuter", func(t *testing.T) { checkFixedGraph(t, selectDir, pkg(t).Func("ExpectOuter"), 5, 6, 2, 2) })
	t.Run("UnexpectedHelper", func(t *testing.T) { checkFixedGraph(t, selectDir, pkg(t).Func("UnexpectedHelper"), 5, 6, 2, 2) })
	for _, tc := range []struct {
		name string
		bad  int
	}{
		{"ExpectActor", 0},
		{"ExpectHelper", 1},
		{"ExpectAfterRecovery", 1},
		{"UnexpectedPanic", 1},
		{"UnexpectedAfterRecovery", 0},
	} {
		t.Run(tc.name, func(t *testing.T) { checkFaultArms(t, selectDir, pkg(t).Func(tc.name), tc.bad, "false") })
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
import st "github.com/loov/schedtest"
type alias = int
func check[T ~int](){if recover()==nil{panic(T(1))}}
func checkIndirect() any{return recover()}
func value() int{return 1}
func consume(){recover()}
`)
	for _, tc := range cases {
		src = fmt.Appendf(src, "func Expect%s(s *st.Scenario){s.Go(\"run\",func(a *st.Actor){%s})}\n", tc.name, tc.body)
	}
	pkg := depthPackage(t, src)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := compileFixedSetup(pkg.Func("Expect" + tc.name))
			if tc.ok {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "depth_bench_test.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedPanicCases(t *testing.T) {
	pkg := fixturePackage(modelDir)
	t.Run("TestNativeAliasPanic", func(t *testing.T) {
		fn := fixtureSetup(t, pkg(t).Func("TestNativeAliasPanic"), "")
		compareFixedFixture(t, modelDir, "_checks/alias_panic.go", fixedWithModel(t, fn), fn)
	})
	for _, tc := range []struct{ name, cases string }{
		{"TestNativeCasePanic", "[]bool{false,true}"},
		{"TestNativeGenericIdentifier", "[]int{0,1,2,3,4,5,6}"},
		{"TestNativeNamedPanic", "[]int{0,1,2,3,4,5}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := fixtureSetup(t, pkg(t).Func(tc.name), "")
			code, err := compileFixedSetup(fn)
			if err != nil {
				t.Fatal(err)
			}
			pos := offsetOf(fn)
			code = fmt.Appendf(code, "\nconst sourceSSA,offsetSSA=%q,%d\nvar casesSSA=%s\n", pos.file, pos.offset, tc.cases)
			compareFixedFixture(t, modelDir, "_checks/panic_cases.go", code, fn)
		})
	}
}

func TestFixedPanicBoundary(t *testing.T) {
	runGoTests(t, selectDir, "TestPanicHelpers")
}

func TestCompiledCallbackPanic(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("CallbackPanic")
	t.Run("inline", func(t *testing.T) {
		checkFaultArms(t, structDir, fn, 1, "s.W0")
	})
	t.Run("frame", func(t *testing.T) {
		code := frameCode(t, fn, pkg.Func("invokeThen"))
		checkFaultCode(t, structDir, fn, code, 1, "s.W0")
	})
}

// TestRecover calls the same helper twice. The first callback panics
// while holding a mutex, and the second returns without taking a lock.
// A later lock by the actor requires the first callback's unlock.
func TestCompiledRecoverCallback(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	fn := fixtureSetup(t, pkg.Func("TestRecover"), "")
	t.Run("inline", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fn, 4, 4, 1, 1)
	})
	t.Run("frame", func(t *testing.T) {
		code := frameCode(t, fn, pkg.Func("safely"))
		checkCompiledGraph(t, modelDir, fn, code, 4, 4, 1, 1, 0)
	})
}

func TestCompiledRecoverPayload(t *testing.T) {
	pkg := fixturePackage(modelDir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"TestRecoverValue", 1, 1, 1, 1},
		{"TestRecoverRepanic", 11, 16, 6, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, modelDir, fixtureSetup(t, pkg(t).Func(tc.name), ""), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
}

// A call may publish a scalar only to a private cell read after the
// call. Aliases, pointer escapes and untracked writes would make those
// reads observe something other than the recovered value.
func TestCompiledRecoverPayloadLimits(t *testing.T) {
	cases := []struct {
		name, body string
		ok         bool
	}{
		{"Alias", `var got box; func(){defer func(){got=recover()}();panic(1)}(); if got!=1{panic("bad")}`, true},
		{"Before", `var got any; if got!=nil{panic("bad")};func(){defer func(){got=recover()}();panic(1)}()`, false},
		{"Conditional", `var got any; if a.Step("take"){func(){defer func(){got=recover()}();panic(1)}()}; if got!=nil{a.Step("read")}`, false},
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
import st "github.com/loov/schedtest"
type box = any
func consumePayload(p *any){*p = nil}
func indirectPayload() any {return recover()}
`)
	for _, tc := range cases {
		src = fmt.Appendf(src, "func Payload%s(s *st.Scenario){s.Go(\"run\",func(a *st.Actor){%s})}\n", tc.name, tc.body)
	}
	pkg := depthPackage(t, src)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := compileFixedSetup(pkg.Func("Payload" + tc.name))
			if tc.ok {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "depth_bench_test.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestCompiledPayloadTypes(t *testing.T) {
	fn := loadTestPackage(t, structDir).Func("PayloadTypes")
	checkFixedGraph(t, structDir, fn, 8, 13, 6, 6)
}

// Neither the helper nor the caller is large on its own. Each return
// adds an incoming value for each later observation of the payload.
func TestCompiledPayloadBudget(t *testing.T) {
	src := []byte(`package structcase
import st "github.com/loov/schedtest"
`)
	for _, n := range []int{4, 257} {
		src = fmt.Appendf(src, `
func Budget%d(s *st.Scenario) {
 s.Go("actor",func(a *st.Actor){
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
	if _, err := compileFixedSetup(pkg.Func("Budget4")); err != nil {
		t.Fatal(err)
	}
	if _, err := compileFixedSetup(pkg.Func("Budget257")); err == nil || !strings.Contains(err.Error(), "helper expansion exceeds budget") {
		t.Fatalf("expected budget diagnostic, got %v", err)
	}
}

func TestCompiledPayloadReplacement(t *testing.T) {
	fn := loadTestPackage(t, structDir).Func("PayloadReplacement")
	checkFixedGraph(t, structDir, fn, 4, 6, 3, 3)
}

func TestCompiledPayloadRuntime(t *testing.T) {
	fn := loadTestPackage(t, structDir).Func("PayloadRuntime")
	checkFixedGraph(t, structDir, fn, 7, 11, 5, 5)
}

// Each actor has a single binary choice. Check the original runtime
// fault on one arm and ordinary completion on the other, including
// ownership after the deferred unlock on both paths.
func checkFaultArms(t *testing.T, dir string, fn *ssa.Function, bad int, locked string) {
	t.Helper()
	checkFaultCode(t, dir, fn, fixedWithModel(t, fn), bad, locked)
}

func checkFaultCode(t *testing.T, dir string, fn *ssa.Function, code []byte, bad int, locked string) {
	t.Helper()
	params := fmt.Sprintf("Bad:%d,Held:func(s worldSSA)bool{return %s}", bad, locked)
	runMachineChecks(t, dir, fn, code, machineCheck{"Fault", "machineSSA", params, true})
}
