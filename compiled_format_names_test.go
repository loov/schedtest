package schedtest

import "testing"

func TestFixedFormatNames(t *testing.T) {
	const dir = boundaryDir + "/formatnames"
	// A managed fallback would no longer exercise private identifiers
	// in generated formatting expressions.
	roots := setupRoots(loadTestPackage(t, dir))
	if len(roots) == 0 {
		t.Fatal("no formatting setups")
	}
	for _, fn := range roots {
		if _, err := compileFixedSetup(fn); err != nil {
			t.Fatal(err)
		}
	}
	runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^Test(Case)?Names$", ".")
}
