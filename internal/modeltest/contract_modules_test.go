package modeltest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestContractModules runs testdata/modules, where the contracts belong to
// other modules than the scenarios, once joined by replace directives and
// once by a workspace. Other runs vendor them and add a contract with a
// build overlay.
func TestContractModules(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test in separate modules")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	sums, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/modules")); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	modules := []string{"broken", "dep", "mid", "native", "plain"}
	needs := map[string]string{"dep": "require plain v0.0.0\n", "mid": "require dep v0.0.0\nrequire app v0.0.0\n"}
	const header = "module app\n\ngo 1.26.0\n"
	app := header + "require github.com/loov/schedtest v0.0.0\n"
	replace := fmt.Sprintf("replace github.com/loov/schedtest => %q\n", root)
	work := fmt.Sprintf("go 1.26.0\nuse ./app\nuse %q\n", root)
	for _, name := range modules {
		write(name+"/go.mod", "module "+name+"\n\ngo 1.26.0\n"+needs[name])
		app += "require " + name + " v0.0.0\n"
		replace += "replace " + name + " => ../" + name + "\n"
		work += "use ./" + name + "\n"
	}
	write("app/go.sum", string(sums))
	run := func(env []string, want string, args ...string) {
		t.Helper()
		cmd := exec.Command("go", append([]string{"test", "-count=1"}, args...)...)
		cmd.Dir = filepath.Join(dir, "app")
		cmd.Env = append(cmd.Environ(), env...)
		out, err := cmd.CombinedOutput()
		if want != "" {
			if err == nil || !strings.Contains(string(out), want) {
				t.Errorf("%v: go %s: got %v, want %q\n%s", env, strings.Join(args, " "), err, want, out)
			}
			return
		}
		if err != nil {
			t.Errorf("%v: go %s: %v\n%s", env, strings.Join(args, " "), err, out)
		}
	}
	write("app/go.mod", app+replace)
	const broken = "broken.go:6:1: unknown directive //schedtest:invarient"
	const foreign = "native.go:10:1: model: cannot check the contracts of native, which uses cgo"
	modEnv := []string{"GOWORK=off", "GOFLAGS=-mod=mod"}
	run(modEnv, "", ".", "./core", "./late", "./only")
	run(modEnv, broken, "./wrong")
	if _, err := exec.LookPath("cc"); err == nil {
		run([]string{"GOWORK=off", "GOFLAGS=-mod=mod", "CGO_ENABLED=1"}, foreign, "./foreign")
	}

	// A vendored module supplies the contracts, even if the directory it
	// came from has others by now.
	vendor := exec.Command("go", "mod", "vendor")
	vendor.Dir = filepath.Join(dir, "app")
	vendor.Env = append(vendor.Environ(), "GOWORK=off", "GOFLAGS=")
	if out, err := vendor.CombinedOutput(); err != nil {
		t.Fatalf("go mod vendor: %v\n%s", err, out)
	}
	source, err := os.ReadFile(filepath.Join(dir, "dep", "dep.go"))
	if err != nil {
		t.Fatal(err)
	}
	write("dep/dep.go", "package dep\n")
	run([]string{"GOWORK=off", "GOFLAGS=-mod=vendor"}, "", ".", "./late", "./only")
	run([]string{"GOWORK=off", "GOFLAGS=-mod=vendor"}, broken, "./wrong")
	write("dep/dep.go", string(source))
	if err := os.RemoveAll(filepath.Join(dir, "app", "vendor")); err != nil {
		t.Fatal(err)
	}

	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{
		filepath.Join(dir, "plain", "plain.go"): filepath.Join(dir, "plain", "contract.txt"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	write("module overlay.json", string(overlay))
	write("plain/contract.txt", "package plain\n\n//schedtest:invariant p.N >= 0\ntype P struct{ N int }\n\nfunc Double(v int) int { return 2 * v }\n")
	if err := os.Mkdir(filepath.Join(dir, "app", "overlaid"), 0o700); err != nil {
		t.Fatal(err)
	}
	write("app/overlaid/overlaid_test.go", `package overlaid

import (
	"strings"
	"testing"

	"plain"

	"github.com/loov/schedtest"
)

func Test(t *testing.T) { schedtest.Run(t,check) }
func check(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var x plain.P
		s.Go("a", func(*schedtest.Actor) { x.N-- })
	})
	if err == nil {
		_, err = m.Explore(schedtest.Options{})
	}
	if err == nil || !strings.Contains(err.Error(), "P invariant p.N >= 0") {
		t.Error(err)
	}
}
`)
	run([]string{"GOWORK=off", `GOFLAGS=-mod=mod "-overlay=` + filepath.Join(dir, "module overlay.json") + `"`}, "", "./overlaid")

	// The workspace has these modules and schedtest, so nothing requires
	// them. The other requirements are the ones of schedtest.
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	_, requires, _ := bytes.Cut(mod, []byte("require"))
	write("app/go.mod", header+"require"+string(requires))
	for _, name := range modules {
		write(name+"/go.mod", "module "+name+"\n\ngo 1.26.0\n")
	}
	write("go.work", work)
	write("go.work.sum", string(sums))
	run([]string{"GOWORK=" + filepath.Join(dir, "go.work"), "GOFLAGS="}, "", ".", "./late", "./only")
	run([]string{"GOWORK=" + filepath.Join(dir, "go.work"), "GOFLAGS="}, broken, "./wrong")
}
