package fixed

import (
	"errors"
	"slices"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func checkFormat[S comparable](t *testing.T, m st.Machine[S], path string) (st.Violation, []st.Choice) {
	t.Helper()
	_, err := m.Explore(st.Options{Schedule: path})
	var f *st.Failure
	var v st.Violation
	if !errors.As(err, &f) || !errors.As(f.Cause, &v) {
		t.Fatal(path, err)
	}
	return v, f.Path
}

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Verify: true}} {
		_, err := m.Explore(opts)
		var v st.Violation
		if !errors.As(err, &v) {
			t.Fatal(opts, err)
		}
	}
	for i, path := range []string{"0,0,0,0", "0,0.1,0,0"} {
		msg, _ := checkFormat(t, m, path)
		want := []string{"0 true \"á🦦\\x00\"", "got 1 true \"á🦦\\x00\" 3"}[i]
		if !strings.HasSuffix(string(msg), ": "+want) {
			t.Fatal(path, msg, want)
		}
	}
}

func checkCompare(t *testing.T) {
	f := machineSSA()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		m, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"0,0,0,0", "0,0.1,0,0"} {
			want, p := checkFormat(t, m, path)
			got, q := checkFormat(t, f, st.Schedule(p))
			if got != want || !slices.Equal(p, q) {
				t.Fatal(got, want, p, q)
			}
		}
	}
}
