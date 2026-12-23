package schedtest

import (
	"strings"
	"testing"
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
