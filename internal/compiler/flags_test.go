package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRecordedFlags checks that generated files hold the flags that differ
// from the defaults, and that Recorded reads them back.
func TestRecordedFlags(t *testing.T) {
	state := Options{State: " Box , Other", Omit: "Box.mu, Other.list[].wake", Tests: true}
	for _, tt := range []struct {
		opts    Options
		in, out string
		line    string
	}{
		{Options{Tests: true}, "pkg", "pkg/x_test.go", ""},
		{Options{Tests: true}, "pkg/", "pkg/x_test.go", ""},
		{Options{}, "pkg", "pkg/x.go", "//schedgen:flags -tests=false"},
		{Options{Tests: true}, "pkg/a.go", "pkg/x_test.go", "//schedgen:flags -in=a.go"},
		{Options{Tests: true}, "pkg/a b.go", "pkg/x_test.go", `//schedgen:flags -in="a b.go"`},
		{Options{Tests: true}, "pkg/a\"\n.go", "pkg/x_test.go", `//schedgen:flags -in="a\"\n.go"`},
		{Options{Tests: true}, "pkg", "other/x_test.go", "//schedgen:flags -in=../pkg"},
		{Options{Tests: true, Native: "Box"}, "pkg", "pkg/x_test.go", "//schedgen:flags -native=Box"},
		{state, "pkg/a.go", "pkg/x_test.go", "//schedgen:flags -in=a.go -state=Box,Other -omit=Box.mu,Other.list[].wake"},
	} {
		line := tt.opts.flagsLine(tt.in, tt.out)
		if line != tt.line {
			t.Errorf("%s from %s: got %q, want %q", tt.out, tt.in, line, tt.line)
		}
		for _, eol := range []string{"\n", "\r\n"} {
			out := filepath.Join(t.TempDir(), "x_test.go")
			if err := os.WriteFile(out, []byte(header+eol+line+eol+"package box"+eol), 0600); err != nil {
				t.Fatal(err)
			}
			opts, in, ok := Recorded(out)
			if ok != (line != "") {
				t.Errorf("%q: recorded %v", line, ok)
			}
			if ok && opts.flagsLine(in, out) != line {
				t.Errorf("%q reads as %+v of %s", line, opts, in)
			}
		}
	}
	for _, data := range []string{
		"package box\n//schedgen:flags -state=Box\n",
		header + "\n//schedgen:flags -future=1\n",
		header + "\n//schedgen:flags state=Box\n",
		header + "\n//schedgen:flags -in=\"a\n",
		header + "\n//schedgen:flags\n",
		header + "\n//schedgen:flagship -state=Box\n",
		header,
	} {
		if _, _, ok := parseFlags([]byte(data)); ok {
			t.Errorf("read flags from %q", data)
		}
	}
	if !generatedFile([]byte(header+"\n//schedgen:flags -state=Box\n")) || !strings.HasPrefix(header, "// Code generated ") {
		t.Error("the flags hide the header")
	}
}
