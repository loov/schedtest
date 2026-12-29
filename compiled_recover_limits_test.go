package schedtest

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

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
				_, err := compileFixedMachine(fn, frame, nil)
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
