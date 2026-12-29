package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

func TestCompiledExpectPanic(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	pkg := loadTestPackage(t, dir)
	t.Run("ExpectOuter", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("ExpectOuter"), 5, 6, 2, 2) })
	t.Run("UnexpectedHelper", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("UnexpectedHelper"), 5, 6, 2, 2) })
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
		t.Run(tc.name, func(t *testing.T) { checkFaultArms(t, dir, pkg.Func(tc.name), tc.bad, "false") })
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
