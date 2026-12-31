//go:build release

// Package releasetest tests a module archive from a clean source tree.
// Run it through make package so only tracked files enter the archive.
package releasetest

import (
	"archive/zip"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/module"
	modzip "golang.org/x/mod/zip"
)

// TestModule installs the CLI and runs a compiled scenario outside the
// source tree. A replace directive would bypass Go's module zip rules.
func TestModule(t *testing.T) {
	const path = "github.com/loov/schedtest"
	const version = "v0.0.0"
	tmp := t.TempDir()
	proxy := filepath.Join(tmp, "proxy")
	dir := filepath.Join(proxy, path, "@v")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(dir, version)
	write(base+".mod", string(mod))
	write(base+".info", `{"Version":"v0.0.0","Time":"2000-01-01T00:00:00Z"}`)
	f, err := os.Create(base + ".zip")
	if err != nil {
		t.Fatal(err)
	}
	err = modzip.CreateFromDir(f, module.Version{Path: path, Version: version}, "../..")
	if closeErr := f.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	z, err := zip.OpenReader(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	for _, name := range []string{
		"LICENSE",
		"LICENSE-Go",
		"internal/modeltest/testdata/loading/sync/semaphore/probe.go",
		"internal/modeltest/testdata/loading/sync/go.mod.txt",
	} {
		if _, err := fs.Stat(z, path+"@"+version+"/"+name); err != nil {
			t.Error(name, err)
		}
	}

	// Serve dependencies from the local download cache populated by
	// go mod download. A fresh module cache avoids reusing an old archive.
	cache, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	fileURL := func(dir string) string {
		return (&url.URL{Scheme: "file", Path: filepath.ToSlash(dir)}).String()
	}
	t.Setenv("GOPROXY", fileURL(proxy)+","+fileURL(filepath.Join(strings.TrimSpace(string(cache)), "cache", "download")))
	t.Setenv("GOMODCACHE", filepath.Join(tmp, "modcache"))
	t.Setenv("GOWORK", "off")
	t.Setenv("GONOPROXY", "none")
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOFLAGS", "-modcacherw")
	t.Setenv("GOBIN", filepath.Join(tmp, "bin"))
	write(filepath.Join(tmp, "go.mod"), "module example.test/consumer\n\ngo 1.27.0\nrequire "+path+" "+version+"\n")
	write(filepath.Join(tmp, "example_test.go"), `package consumer
import ("testing"; "github.com/loov/schedtest")
func TestConsumer(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		schedtest.Check(t, func(s *schedtest.Scenario) {
			s.Go("actor", func(a *schedtest.Actor) { a.Step("ready") })
		}, schedtest.Options{})
	})
}
`)
	for _, args := range [][]string{{"install", "-mod=mod", path + "/cmd/schedtest"}, {"test", "-mod=mod", "-count=1", "."}} {
		cmd := exec.CommandContext(t.Context(), "go", args...)
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %v: %v\n%s", args, err, out)
		}
	}
}
