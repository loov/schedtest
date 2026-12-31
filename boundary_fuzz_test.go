package schedtest_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const packageHost = `//go:build !schedtest_ssa

package example
import ("testing"; "github.com/loov/schedtest")
func TestMain(*testing.M){ schedtest.CompiledTestMain(nil) }
`

func TestChildFuzzCoverage(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("requires fuzz instrumentation")
	}
	switch runtime.GOOS {
	case "linux", "darwin", "windows", "freebsd":
	default:
		t.Skip("requires fuzz instrumentation")
	}
	dir := docModule(t)
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	for name, src := range map[string]string{
		"host_test.go": packageHost,
		"fuzz_test.go": `package example
import "testing"
func FuzzInput(f *testing.F){ f.Add("x");f.Fuzz(func(t *testing.T,s string){ if len(s)==8 {t.Log(s)} }) }
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Prime the uninstrumented binary.
	if out, err := goTest(dir, "."); err != nil {
		t.Fatal(err, out)
	}
	if out, err := goTest(dir, "-run=^$", "-fuzz=FuzzInput", "-fuzztime=2x", "-parallel=1", "."); err != nil || strings.Contains(out, "without coverage guidance") {
		t.Fatal(err, out)
	}
}

func TestChildCoverage(t *testing.T) {
	dir := docModule(t)
	if err := os.Mkdir(filepath.Join(dir, "dep"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	for name, src := range map[string]string{
		"host_test.go": packageHost,
		"dep/count.go": "package dep\nfunc Count() int { return 1 }\n",
		"value.go":     "package example\nimport \"doccheck/dep\"\nfunc Value() int {return dep.Count()}\n",
		"value_test.go": `package example
import "testing"
func TestValue(t *testing.T){ if Value()!=1 { t.Fatal("wrong value") } }
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Switch instrumentation in both directions with a warm child cache.
	for _, mode := range []string{"", "set", "count", "atomic", ""} {
		var flags []string
		profile := filepath.Join(t.TempDir(), "cover.out")
		if mode != "" {
			flags = append(flags, "-cover")
			if mode != "set" {
				flags = append(flags, "-coverprofile="+profile, "-covermode="+mode)
			}
		}
		out, err := goTest(dir, append(flags, ".")...)
		if err != nil || strings.Contains(out, "coverage: 100.0%") != (mode != "") {
			t.Fatalf("mode %q: %v\n%s", mode, err, out)
		}
		if mode != "" && mode != "set" {
			data, err := os.ReadFile(profile)
			if err != nil || !strings.HasPrefix(string(data), "mode: "+mode+"\n") || !strings.Contains(string(data), "value.go:") {
				t.Fatalf("%v\n%s", err, data)
			}
		}
	}
	// Go passes the same mode for -cover and -coverpkg. A cached binary
	// covering the current package must never stand in for the dependency.
	for _, pattern := range []string{"./dep", "./..."} {
		profile := filepath.Join(t.TempDir(), "cover.out")
		out, err := goTest(dir, "-coverprofile="+profile, "-coverpkg="+pattern, ".")
		if err == nil || !strings.Contains(out, "CompiledTestMain does not support -coverpkg") {
			t.Fatalf("pattern %q: %v\n%s", pattern, err, out)
		}
	}
}
