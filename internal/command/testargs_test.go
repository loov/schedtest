package command

import (
	"strings"
	"testing"
)

func TestChildFilter(t *testing.T) {
	for _, tc := range []struct{ pattern, want string }{
		{"", "^TestGroup$"},
		{"Test/first|TestGroup/second", "^TestGroup$/first|^TestGroup$/second"},
		{"Group/[a|b]/(c/d)|Other/z", "^TestGroup$/[a|b]/(c/d)"},
		{"[T/|]estGroup/x", "^TestGroup$/x"},
		{"Other/z|Group/(a|b)/c", "^TestGroup$/(a|b)/c"},
		{"Other/z|Group/x\\|y", "^TestGroup$/x\\|y"},
		{"TestGro(up|und)/x|Group/y", "^TestGroup$/x|^TestGroup$/y"},
		{"/sub", "^TestGroup$/sub"},
	} {
		got, err := ChildFilter("TestGroup", tc.pattern)
		if err != nil || got != tc.want {
			t.Errorf("%q: got %q, %v, want %q", tc.pattern, got, err, tc.want)
		}
	}
}

func TestChildFilterWhitespace(t *testing.T) {
	for _, name := range []string{"Test_A", "Benchmark_A"} {
		for _, sep := range []string{" ", "\t", "\u2003"} {
			pattern := strings.Replace(name, "_", sep, 1) + "/bad|" + name + "/good"
			want := "^" + name + "$/bad|^" + name + "$/good"
			if got, err := ChildFilter(name, pattern); got != want || err != nil {
				t.Errorf("%q: got %q, %v", pattern, got, err)
			}
		}
	}
}

func TestPackageFlag(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-test.run", "-test.fuzz=X"}, ""},
		{[]string{"-test.v", "--test.fuzz", "X"}, "X"},
		{[]string{"-test.fuzz=X", "-test.fuzz="}, ""},
		{[]string{"--", "-test.fuzz=X"}, ""},
	} {
		if got := PackageFlag(tc.args, "test.fuzz"); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.args, got, tc.want)
		}
	}
}
