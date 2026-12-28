package modeltest

import (
	"bytes"
	"encoding/json"
	"go/importer"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestXSyncCorpus runs upstream tests from the same module version
// linked into the temporary test binaries.
func TestXSyncCorpus(t *testing.T) {
	t.Parallel()
	dir, write := goCorpusModule(t)
	cmd := exec.CommandContext(t.Context(), "go", "list", "-mod=mod", "-m", "-json", "golang.org/x/sync")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	var mod struct{ Dir, Version string }
	if err := json.Unmarshal(data, &mod); err != nil {
		t.Fatal(err)
	}
	if mod.Version != "v0.25.0" || mod.Dir == "" {
		t.Fatalf("review x/sync selections for %+v", mod)
	}
	imp := importer.Default()
	drivers := map[string][]byte{}
	total := 0
	for _, group := range []struct {
		pkg   string
		tests []string
	}{
		{"errgroup", []string{"TestZeroGroup", "TestWithContext", "TestCancelCause"}},
		{"semaphore", []string{"TestWeightedPanic", "TestWeightedNegativeSizePanic",
			"TestWeightedZeroSize", "TestWeightedNegativeWeightPanic", "TestWeightedTryAcquire", "TestWeightedAcquireCanceled"}},
	} {
		pkg := group.pkg
		code := loadStdlib(t, imp, mod.Dir, pkg+"/"+pkg)
		code.extract(t, pkg, group.tests, write)
		b := bytes.NewBuffer(bytes.Clone(goCorpusDriver))
		if pkg == "semaphore" {
			// Each model search runs just one test. Leave the upstream
			// call to t.Parallel intact for native Go.
			b.WriteString(`
func serialTest(cfg *schedtest.ModelConfig) {
	cfg.Replace = map[string]string{"testing.T.Parallel": schedtest.Replacement(parallel)}
}
func parallel(*testing.T) {}
`)
		}
		for _, name := range group.tests {
			options := ""
			if pkg == "semaphore" && name != "TestWeightedAcquireCanceled" {
				options = ", serialTest"
			}
			addCorpusTest(b, name, false, options)
			total++
		}
		drivers[pkg] = b.Bytes()
	}
	native := runGoCorpus(t, dir, "^Test", total, false, "")
	for pkg, src := range drivers {
		write(filepath.Join(pkg, "schedtest_driver_test.go"), src)
	}
	compareGoCorpus(t, dir, "^TestModel_", native, false)
}
