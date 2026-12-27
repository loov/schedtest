//go:build schedtest_ssa

package schedtest

import (
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

// The private build tag makes the registration API visible only to
// generated test files. All registrations finish before tests start.
type compiledSite struct {
	search func(testing.TB, Options) Stats
	reason string
}

var compiledSites = map[literalSite]compiledSite{}

func init() { compiledCheck = checkCompiled }

func RegisterSSA[S comparable](file string, line int, build func() Machine[S]) {
	addSite(file, line, compiledSite{search: func(t testing.TB, opts Options) Stats {
		t.Helper()
		return build().Search(t, opts)
	}})
}

func RejectSSA(file string, line int, reason string) {
	addSite(file, line, compiledSite{reason: reason})
}

func addSite(file string, line int, s compiledSite) {
	key := literalSite{filepath.Join(startDir, file), line, 1}
	if _, duplicate := compiledSites[key]; duplicate {
		s = compiledSite{reason: "put each scenario on its own line"}
	}
	compiledSites[key] = s
}

func checkCompiled(t testing.TB, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	if setup == nil {
		t.Fatal("schedtest: missing scenario")
	}
	fn := runtime.FuncForPC(reflect.ValueOf(setup).Pointer())
	file, line := fn.FileLine(fn.Entry())
	site, ok := compiledSites[literalSite{filepath.Clean(file), line, 1}]
	if !ok {
		t.Fatalf("schedtest: %s:%d: no compiled scenario", file, line)
	}
	if site.search == nil {
		t.Fatalf("schedtest: %s:%d: %s", file, line, site.reason)
	}
	t.Log("schedtest: compiled SSA runner")
	return site.search(t, opts)
}

type StudyPanic = modelPanic

func NewStudyPanic(text, typ string) StudyPanic { return modelPanic{Fault(text), typ} }
