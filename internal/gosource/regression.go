package gosource

import (
	"fmt"
	"go/format"
	"go/token"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Regression describes a replay test for a named constructor, setup or spec.
type Regression struct {
	Package, Test, Target string
	Import, Body          string
}

// Write validates the test name and writes a formatted Go test that replays
// schedule.
func (r Regression) Write(w io.Writer, schedule string, steps int) error {
	for _, name := range []string{r.Package, r.Test, r.Target} {
		if !token.IsIdentifier(name) || name == "_" {
			return fmt.Errorf("invalid Go identifier %q", name)
		}
	}
	suffix, ok := strings.CutPrefix(r.Test, "Test")
	first, _ := utf8.DecodeRuneInString(suffix)
	if !ok || unicode.IsLower(first) || schedule == "" {
		return fmt.Errorf("expected a Test name and recorded schedule")
	}
	imports := ""
	if r.Import != "" {
		imports = fmt.Sprintf("; %q", r.Import)
	}
	src, err := format.Source([]byte(fmt.Sprintf(`package %s
 import("testing"; "github.com/loov/schedtest"%s)

 // %s replays the saved schedule for %s.
 func %s(t *testing.T){
 opts:=schedtest.Options{Schedule:%q,MaxSteps:%d}
 %s
 }`, r.Package, imports, r.Test, r.Target, r.Test, schedule, max(1000, steps), r.Body)))
	if err != nil {
		return err
	}
	_, err = w.Write(src)
	return err
}
