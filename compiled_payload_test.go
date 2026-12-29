package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

func TestCompiledRecoverPayload(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"TestRecoverValue", 1, 1, 1, 1},
		{"TestRecoverRepanic", 11, 16, 6, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, dir, fixtureSetup(t, pkg.Func(tc.name), ""), tc.states, tc.steps, tc.runs, tc.all)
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
	const dir = "internal/ssac/testdata/structcase"
	fn := loadTestPackage(t, dir).Func("PayloadTypes")
	checkFixedGraph(t, dir, fn, 8, 13, 6, 6)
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
	const dir = "internal/ssac/testdata/structcase"
	fn := loadTestPackage(t, dir).Func("PayloadReplacement")
	checkFixedGraph(t, dir, fn, 4, 6, 3, 3)
}

func TestCompiledPayloadRuntime(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	fn := loadTestPackage(t, dir).Func("PayloadRuntime")
	checkFixedGraph(t, dir, fn, 7, 11, 5, 5)
}
