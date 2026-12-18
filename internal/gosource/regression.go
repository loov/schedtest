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

// minReplaySteps matches schedtest's default MaxSteps, so a replay stops
// where the original search would have.
const minReplaySteps = 1000

// Regression describes a replay test for a named constructor, setup or spec.
type Regression struct {
	Package, Test, Target string
	Import, Body          string
}

// Write validates the test name and writes a formatted Go test that replays
// schedule.
func (r Regression) Write(w io.Writer, schedule string, steps int) error {
	if schedule == "" {
		return fmt.Errorf("missing regression schedule")
	}
	r.Body = fmt.Sprintf("opts:=schedtest.Options{Schedule:%q,MaxSteps:%d}\n%s", schedule, max(minReplaySteps, steps), r.Body)
	return r.WriteBody(w)
}

// WriteBody formats a complete regression body, including its replay options.
func (r Regression) WriteBody(w io.Writer) error {
	for _, name := range []string{r.Package, r.Test, r.Target} {
		if !token.IsIdentifier(name) || name == "_" {
			return fmt.Errorf("invalid Go identifier %q", name)
		}
	}
	suffix, ok := strings.CutPrefix(r.Test, "Test")
	first, _ := utf8.DecodeRuneInString(suffix)
	if !ok || unicode.IsLower(first) {
		return fmt.Errorf("expected a Test name")
	}
	imports := ""
	if r.Import != "" {
		imports = fmt.Sprintf("; %q", r.Import)
	}
	src, err := format.Source([]byte(fmt.Sprintf(`package %s
 import("testing"; "github.com/loov/schedtest"%s)

 // %s replays the saved schedule for %s.
 func %s(t *testing.T){
 %s
 }`, r.Package, imports, r.Test, r.Target, r.Test, r.Body)))
	if err != nil {
		return err
	}
	_, err = w.Write(src)
	return err
}
