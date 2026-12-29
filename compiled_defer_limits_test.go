package schedtest

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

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
