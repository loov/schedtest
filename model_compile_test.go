package schedtest

import "testing"

// TestTrimmedPackage checks the import path taken from -trimpath file names,
// including files of a dependency module that carry its version.
func TestTrimmedPackage(t *testing.T) {
	for source, want := range map[string]string{
		"example.com/m/pkg/a_test.go":        "example.com/m/pkg",
		"example.com/dep@v1.2.3/pkg/a.go":    "example.com/dep/pkg",
		"example.com/dep@v1.2.3/a.go":        "example.com/dep",
		"example.com/dep/v2@v2.0.1/sub/a.go": "example.com/dep/v2/sub",
	} {
		if got := trimmedPackage(source); got != want {
			t.Errorf("%s: got %s, want %s", source, got, want)
		}
	}
}
