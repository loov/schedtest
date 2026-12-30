package fixturetest

import (
	"go/token"
	"path/filepath"
	"testing"
)

func TestSourceMatches(t *testing.T) {
	file := filepath.Join(t.TempDir(), "setup.go")
	for _, tc := range []struct {
		got  string
		line int
		want bool
	}{
		{file, 1, true},
		{file, 0, false},
		{"", 1, false},
		{filepath.Join(t.TempDir(), "setup.go"), 1, false},
		{"module/pkg/setup.go", 1, true},
		{"module/pkg/other_setup.go", 1, false},
	} {
		if sourceMatches(token.Position{Filename: tc.got, Line: tc.line}, file) != tc.want {
			t.Errorf("%s:%d against %s, want %t", tc.got, tc.line, file, tc.want)
		}
	}
}
