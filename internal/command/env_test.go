package command

import "testing"

// TestFuzzing checks the spellings of -test.fuzz that the flag package
// accepts.
func TestFuzzing(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"test.fuzz=FuzzX"}, false},
		{[]string{"---test.fuzz=FuzzX"}, false},
		{[]string{"--", "-test.fuzz=FuzzX"}, false},
		{[]string{"file", "-test.fuzz=FuzzX"}, false},
		{[]string{"-test.run", "-test.fuzz=FuzzX"}, false},
		{[]string{"-test.run", "X", "-test.fuzz=FuzzX"}, true},
		{[]string{"-custom", "value", "-test.fuzz=FuzzX"}, true},
		{[]string{"--test.custom", "value", "-test.fuzz=FuzzX"}, true},
		{[]string{"-custom=foo", "file", "-test.fuzz=FuzzX"}, false},
		{[]string{"-custom", "--", "-test.fuzz=FuzzX"}, false},
		{[]string{"-test.v", "file", "-test.fuzz=FuzzX"}, false},
		{[]string{"-custom", "-test.fuzz=FuzzX"}, true},
		{[]string{"-test.fuzz=FuzzX"}, true},
		{[]string{"--test.fuzz=FuzzX"}, true},
		{[]string{"-test.v", "-test.fuzz", "FuzzX"}, true},
		{[]string{"-test.fuzz="}, false},
		{[]string{"-test.fuzz", "", "-test.v"}, false},
		{[]string{"-test.fuzz=FuzzX", "-test.fuzz="}, false},
		{[]string{"-test.fuzztime=1s"}, false},
		{[]string{"-test.run=FuzzX"}, false},
	} {
		if got := fuzzing(tt.args); got != tt.want {
			t.Errorf("%q: got %v", tt.args, got)
		}
	}
}
