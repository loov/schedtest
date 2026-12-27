package schedtest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// TestStudyFixedPackage builds every discovered setup together, then
// runs unmodified tests that use the default configuration. A build per
// setup cannot catch a name collision or a misdirected registration.
func TestStudyFixedPackage(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_PACKAGE") == "" {
		t.Skip("set SCHEDTEST_STUDY_PACKAGE to build the modeltest package overlay")
	}
	const dir = "internal/modeltest"
	b := gosource.Build{Context: t.Context()}
	meta, err := b.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	pkg := studyPackage(t, dir)
	tmp := t.TempDir()
	files := map[string]string{}
	if err := boundaryFiles(pkg, meta, tmp, files); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d setup registrations", len(files))
	// The production builder adds files without replacing any. Supply
	// the runner traps as the input overlay it would get from go test.
	guards := map[string]string{}
	guardRunners(t, guards)
	data, err := json.Marshal(map[string]any{"Replace": guards})
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(tmp, "guards.json")
	studyWrite(t, base, data)
	b.Flags = []string{"-overlay=" + base}
	bin := filepath.Join(tmp, "modeltest.test")
	if err := b.TestBinary(meta.Dir, bin, filepath.Join(tmp, "overlay.json"), boundaryTag, files); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(bin)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d bytes", info.Size())
	for _, name := range []string{
		"TestSelectVariants", "TestDeferredClose", "TestNonblockingSelect",
		"TestSelectCannotPark", "TestBufferedHandoff", "TestEventually",
		"TestMutableGlobalRace", "TestScriptPredicates", "TestScriptGeneratedPredicate",
		"TestLoopFieldChanges", "TestScriptInitialPredicate",
	} {
		t.Run(name, func(t *testing.T) {
			if pkg.Func(name) == nil {
				t.Fatal("missing model test")
			}
			studyRun(t, dir, bin, "-test.run=^"+name+"$")
		})
	}
}
