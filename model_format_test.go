package schedtest

import (
	"errors"
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/modelruntime"
	"golang.org/x/tools/go/ssa"
)

func TestFormatPaddingLimit(t *testing.T) {
	for _, tc := range []struct {
		format string
		args   []any
	}{
		{"%1000000s", []any{"x"}},
		{"%-*s", []any{int32(-1000000), "x"}},
		{"%.*d", []any{uint32(1000000), 1}},
		{"%.1000000d", []any{1}},
		{"%[1]*[2]d", []any{1000000, 1}},
	} {
		t.Run(tc.format, func(t *testing.T) {
			var args []any
			for range 68 {
				args = append(args, tc.args...)
			}
			defer func() {
				if _, ok := recover().(modelruntime.Limitation); !ok {
					t.Fatal("expected a model limit before formatting")
				}
			}()
			checkFormat(strings.Repeat(tc.format, 68), args)
		})
	}
	checkFormat("%-*.3s%% %d", []any{8, "text", 23})
	checkFormat(strings.Repeat("%1000000%", 68), nil)
}

func TestStringConstantLimit(t *testing.T) {
	p := &modelExecution{strings: map[string]int64{}}
	value := strings.Repeat("x", maxText+1)
	literal := func(text string) { p.constant(ssa.NewConst(constant.MakeString(text), types.Typ[types.String])) }
	literal(value[:maxText])
	defer func() {
		if _, ok := recover().(modelruntime.Limitation); !ok || len(p.text) != 1 {
			t.Fatal("expected a model limit before interning the oversized constant")
		}
	}()
	literal(value)
}

func TestFormatOperands(t *testing.T) {
	for format, want := range map[string]string{
		"%**v %w":       "\x00*w",
		"%1*d %w":       "*w",
		"%*.*s %% %w":   "\x00\x00sw",
		"%*% %w":        "\x00w",
		"%99999999v %w": "",
	} {
		plan := parseFormat(format, true)
		if got := plan.verbs(); got != want || plan.wrap != strings.IndexByte(want, 'w') {
			t.Errorf("%q: verbs %q, wrap %d", format, got, plan.wrap)
		}
	}
}

// fmt emits BADINDEX and leaves the value for the next verb. Consuming
// it during preflight would hide the padding of the following field.
func TestFormatInvalidIndex(t *testing.T) {
	for _, format := range []string{"%[1]1s%1000000s", "%[1].1s%1000000s", "%[1]0s%1000000s"} {
		t.Run(format, func(t *testing.T) {
			defer func() {
				if _, ok := recover().(modelruntime.Limitation); !ok {
					t.Fatal("accepted invalid index before padding")
				}
			}()
			checkFormat(strings.Repeat(format, 68), []any{"x"})
		})
	}
	checkFormat("%[1]s %2[1]s %.[2]*[1]s %[2]*.[2]*[1]s", []any{"x", 2})
}

type formattedError int

func (formattedError) Error() string { return "custom" }

type fieldError struct{ called *bool }

func (e fieldError) Error() string { *e.called = true; return "field" }

func TestJoinedFormatOperands(t *testing.T) {
	setup := func(s *Scenario) {
		s.Go("format", func(a *Actor) {
			called := false
			f := "%v"
			joined := errors.Join(errors.New("x"))
			const extra = "custom%!(EXTRA *errors.joinError=x)"
			switch a.Choose("operation", 6) {
			case 0:
				//lint:ignore SA5009 Check the diagnostic for the extra operand.
				if got := fmt.Sprintf(f, formattedError(1), joined); got != extra {
					a.Fatal(got)
				}
			case 1:
				//lint:ignore SA5009 Check the diagnostic for the extra operand.
				if got := fmt.Errorf(f, formattedError(1), joined).Error(); got != extra {
					a.Fatal(got)
				}
			case 2:
				f = "%v %*s"
				if got := fmt.Sprintf(f, formattedError(1), errors.Join(fieldError{&called}), "ok"); got != "custom %!(BADWIDTH)ok" || called {
					a.Fatal(got)
				}
			case 3:
				f = "%v %.*s"
				if got := fmt.Sprintf(f, formattedError(1), errors.Join(fieldError{&called}), "ok"); got != "custom %!(BADPREC)ok" || called {
					a.Fatal(got)
				}
			case 4:
				err := fmt.Errorf("wrapped: %w", formattedError(7))
				if err.Error() != "wrapped: custom" || errors.Unwrap(err) != formattedError(7) {
					a.Fatal(err.Error())
				}
			case 5:
				if got := fmt.Sprintf("%s %q", formattedError(1), formattedError(2)); got != "custom \"custom\"" {
					a.Fatal(got)
				}
			}
		})
	}
	m, err := (ModelConfig{MaxInstructions: 10000}).Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 6 {
		if _, err := m.Explore(Options{Schedule: fmt.Sprintf("0,0.%d", i)}); err != nil {
			t.Error(err)
		}
	}
}

func TestDeepJoinText(t *testing.T) {
	// Keep the leaf and the whole left spine in a flat model heap.
	const depth = 2048
	heap := []int64{0, 1, 0}
	leaf := errorTag - 1
	root := leaf
	for range depth {
		next := errorTag - int64(len(heap))
		heap = append(heap, 0, -2, root, leaf)
		root = next
	}
	v := executor{image: &image{modelExecution: &modelExecution{compiledProgram: new(compiledProgram), text: []string{"", "x"}}, flat: heap, size: int64(len(heap))}}
	want := strings.Repeat("x\n", depth) + "x"
	allocs := testing.AllocsPerRun(3, func() {
		if v.errorText(root) != want {
			t.Fatal("wrong message")
		}
	})
	if allocs > depth/2 {
		t.Fatalf("%.0f allocations for %d joins", allocs, depth)
	}
}

func TestPrintsUnknownCall(t *testing.T) {
	x := ssa.NewConst(nil, types.NewSlice(anyType))
	for _, tt := range []struct {
		pkg, name string
		safe      bool
	}{
		{"fmt", "Appendln", true}, {"fmt", "Fprintf", true}, {"fmt", "Sscan", false}, {"fmt", "Future", false},
		{"log", "Panicf", true}, {"log", "PrintFuture", false},
	} {
		pkg := types.NewPackage(tt.pkg, tt.pkg)
		call := &ssa.CallCommon{Method: types.NewFunc(token.NoPos, pkg, tt.name, nil)}
		if got := prints(call, x, types.Typ[types.Int]); got != tt.safe {
			t.Errorf("%s.%s: got %v", tt.pkg, tt.name, got)
		}
	}
}

// A literal width may have one more digit than a dynamic width. A bad
// index before or after it must not bypass the padding limit.
func TestAssertionPaddingLimit(t *testing.T) {
	wide := strings.Repeat("%9999999d", 7)
	for _, format := range []string{wide, "%[9]d" + wide, wide + "%[9]d"} {
		if got := assertionText(format, []any{1, 2, 3, 4, 5, 6, 7}); got != format {
			t.Errorf("built %d bytes for %q", len(got), format)
		}
	}
}

func TestAssertionIncompleteIndex(t *testing.T) {
	values := []any{2, "b"}
	for _, format := range []string{"got %[1", "%[0]d 123", "%[1]*.[2", "%[1]d %[00000000001"} {
		if got, want := assertionText(format, values), fmt.Sprintf(format, values...); got != want {
			t.Errorf("%q: got %q, want %q", format, got, want)
		}
	}
}

func TestFormatTruncatedOperand(t *testing.T) {
	text := strings.Repeat("α", maxText/2)
	for _, tt := range []struct {
		format string
		values []any
		want   string
	}{
		{"a%.1s", []any{text}, "aα"},
		{"a%.*v", []any{1, text}, "aα"},
		{"a%.s", []any{text}, "a"},
		{"a%.1q", []any{errors.New(text)}, "a\"α\""},
		{"a%.1x", []any{text}, "ace"},
		{"a%.[1]*[2]s %[2]s", []any{1, "αβ"}, "aα αβ"},
		{"a%.*s", []any{-1, "αβ"}, "a%!(BADPREC)αβ"},
	} {
		t.Run(tt.format, func(t *testing.T) {
			var got string
			if !withinLimits(func() { got = checkedSprintf(tt.format, tt.values) }) || got != tt.want {
				t.Fatalf("got %.60q, want %q", got, tt.want)
			}
		})
	}
}

func TestFormatExpansionLimit(t *testing.T) {
	// Test the preflight alone. Letting fmt produce these strings and
	// rejecting them afterwards would pass a test of checkedSprintf.
	text := strings.Repeat("\x00", maxText/4+1)
	for _, tt := range []struct {
		name, format string
		values       []any
	}{
		{"hex", "%# x", []any{text}},
		{"quote", "%q", []any{text}},
		{"error", "%+q", []any{errors.New(text)}},
		{"reuse", "%X%[1]X", []any{text}},
		{"complex width", strings.Repeat("%1000000[1]f", 34), []any{1i}},
		{"complex precision", strings.Repeat("%.1000000[1]f", 34), []any{complex64(1i)}},
		{"missing", strings.Repeat("%v", maxText/12+1), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if withinLimits(func() { checkFormat(tt.format, tt.values) }) {
				t.Fatal("expected a model limit before formatting")
			}
		})
	}
	checkFormat("%# .1x%.[2]*[1]q", []any{text, 2})
	checkFormat("%X%[1]X", []any{text[:maxText/4]})
}

func TestTextFieldSize(t *testing.T) {
	for _, s := range []string{"", "\x00\xffβ", "abc", strings.Repeat("α\\", 67) + "\n"} {
		for _, flags := range []string{"", "#", " ", "# ", "+", "+#"} {
			for _, verb := range []byte("svqXx") {
				for _, prec := range []int64{-1, 0, 3} {
					format := "%" + flags + "20"
					if prec >= 0 {
						format += fmt.Sprintf(".%d", prec)
					}
					format += string(verb)
					got := textFieldSize(s, flags, verb, 20, prec)
					if want := len(fmt.Sprintf(format, s)); got != int64(want) {
						t.Errorf("%s on %.10q: got %d bytes, want %d", format, s, got, want)
					}
				}
			}
		}
	}
}
