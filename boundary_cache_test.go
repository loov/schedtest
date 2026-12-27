package schedtest_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run separate go commands so the in-process sync.Once cannot hide a
// stale package binary. Change each input without changing its size.
func TestBoundaryCache(t *testing.T) {
	dir := docModule(t)
	cache := t.TempDir()
	t.Setenv("SCHEDTEST_SSA_CACHE", cache)
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "dep"), 0700); err != nil {
		t.Fatal(err)
	}
	write("dep/dep.go", "package dep\nconst N = 2\n")
	const src = `package example
import (
	"testing"
	"os"
	"strconv"
	"doccheck/dep"
	st "github.com/loov/schedtest"
)
var version string

func TestCount(t *testing.T) {
	st.RunTest(t,func(t *testing.T) {
		stats:=st.Check(t,func(s *st.Scenario) {
			s.Go("count",func(a *st.Actor){a.Choose("n",dep.N+1)})
		},st.Options{})
		if version+strconv.Itoa(stats.Runs)!=os.Getenv("WANT") { t.Fatalf("got %s%d",version,stats.Runs) }
	})
}
`
	write("count_test.go", src)
	const child = "//go:build schedtest_ssa\n\npackage example\nfunc init(){ version = "
	write("version_test.go", child+"\"A\" }\n")
	run := func(want string, hit bool, flags ...string) {
		t.Helper()
		t.Setenv("WANT", want)
		out, err := goTest(dir, append(flags, "-v", ".")...)
		if err != nil || strings.Contains(out, "schedtest: reusing compiled tests") != hit || strings.Contains(out, "schedtest: building compiled tests") == hit {
			t.Fatalf("want %s, cache hit %v: %v\n%s", want, hit, err, out)
		}
	}
	run("A3", false)
	run("A3", true)
	write("count_test.go", strings.Replace(src, "dep.N+1", "dep.N+2", 1))
	run("A4", false)
	write("dep/dep.go", "package dep\nconst N = 3\n")
	run("A5", false)
	// A cached pass from the outer go test could hide a change to an
	// input absent from its own executable. Leave WANT and the parent
	// sources alone. Age the inputs past Go's recent-write cutoff.
	then := time.Now().Add(-time.Minute)
	for _, name := range []string{"count_test.go", "version_test.go", "dep/dep.go"} {
		if err := os.Chtimes(filepath.Join(dir, name), then, then); err != nil {
			t.Fatal(err)
		}
	}
	cached := func() ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), "go", "test", "-v", ".")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off")
		return cmd.CombinedOutput()
	}
	if out, err := cached(); err != nil || !strings.Contains(string(out), "schedtest: reusing compiled tests") {
		t.Fatalf("prime result cache: %v\n%s", err, out)
	}
	write("version_test.go", child+"\"B\" }\n")
	if out, err := cached(); err == nil || !strings.Contains(string(out), "got B5") {
		t.Fatalf("stale test result: %v\n%s", err, out)
	}
	run("B5", true)
	write("z_tag_test.go", "//go:build extra && schedtest_ssa\n\npackage example\nfunc init(){ version += \"X\" }\n")
	run("B5", true)
	run("BX5", false, "-tags=extra")
	run("BX5", true, "-tags=extra")
	t.Setenv("SCHEDTEST_SSA_CACHE", "off")
	run("BX5", false, "-tags=extra")
}
