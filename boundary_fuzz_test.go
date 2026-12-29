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
import ("testing"; st "github.com/loov/schedtest")
func TestMain(*testing.M){ st.CompiledTestMain(nil) }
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
