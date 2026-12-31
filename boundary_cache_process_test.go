//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || windows

package schedtest_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Use one host executable in separate processes so in-process reuse
// cannot mask two builds of the same child. Replace only a child source
// between waves. The second wave must also share its rebuild.
func TestConcurrentBoundaryBuild(t *testing.T) {
	dir := docModule(t)
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	const src = `package example
import (
 "os"
 "testing"
 "github.com/loov/schedtest"
)
var version string

func TestVersion(t *testing.T) {
 schedtest.Run(t,func(t *testing.T) {
  if version!=os.Getenv("WANT") {t.Fatalf("wrong version %q",version)}
 })
}
`
	if err := os.WriteFile(filepath.Join(dir, "example_test.go"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	host := filepath.Join(dir, "host.test.exe")
	if out, err := goTest(dir, "-c", "-o", host, "."); err != nil {
		t.Fatalf("building host: %v\n%s", err, out)
	}
	for _, version := range []string{"a", "b"} {
		t.Setenv("WANT", version)
		src := "//go:build schedtest_ssa\n\npackage example\nfunc init(){ version = \"" + version + "\" }\n"
		if err := os.WriteFile(filepath.Join(dir, "child_test.go"), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var logs [3]string
		for i := range logs {
			wg.Go(func() {
				cmd := exec.CommandContext(t.Context(), host, "-test.v")
				cmd.Dir = dir
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Errorf("%v\n%s", err, out)
				}
				logs[i] = string(out)
			})
		}
		wg.Wait()
		log := strings.Join(logs[:], "\n")
		if strings.Count(log, "schedtest: building compiled tests") != 1 || strings.Count(log, "schedtest: reusing compiled tests") != len(logs)-1 {
			t.Fatalf("want one build for version %s\n%s", version, log)
		}
	}
}
