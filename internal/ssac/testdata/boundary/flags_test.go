package boundary

import (
	"flag"
	"os"
	"runtime"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

var values []string
var enabled = flag.Bool("enabled", false, "test toggle")

func init() {
	flag.Func("value", "add a value", func(v string) error {
		values = append(values, v)
		return nil
	})
}

func TestArguments(t *testing.T) {
	if os.Getenv("BOUNDARY_ARGS") == "" {
		t.Skip()
	}
	st.RunTest(t, func(t *testing.T) {
		if !*enabled || !slices.Equal(values, []string{"first", "-test.run=other"}) || !slices.Equal(flag.Args(), []string{"plain", "-test.run=last"}) || runtime.GOMAXPROCS(0) != 2 {
			t.Fatal(*enabled, values, flag.Args(), runtime.GOMAXPROCS(0))
		}
	})
}
