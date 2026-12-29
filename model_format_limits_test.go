package schedtest

import (
	"go/constant"
	"go/types"
	"strings"
	"testing"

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
				if _, ok := recover().(limitation); !ok {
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
	p := &program{strings: map[string]int64{}}
	value := strings.Repeat("x", maxText+1)
	literal := func(text string) { p.constant(ssa.NewConst(constant.MakeString(text), types.Typ[types.String])) }
	literal(value[:maxText])
	defer func() {
		if _, ok := recover().(limitation); !ok || len(p.text) != 1 {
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
				if _, ok := recover().(limitation); !ok {
					t.Fatal("accepted invalid index before padding")
				}
			}()
			checkFormat(strings.Repeat(format, 68), []any{"x"})
		})
	}
	checkFormat("%[1]s %2[1]s %.[2]*[1]s %[2]*.[2]*[1]s", []any{"x", 2})
}
