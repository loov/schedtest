package dynamic

import (
	"os"
	"strings"
	"testing"
)

func observations(t *testing.T) *strings.Builder {
	t.Helper()
	want, err := os.ReadFile("observations.txt")
	if err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	t.Cleanup(func() {
		if !t.Failed() && got.String() != string(want) {
			t.Errorf("dynamic observations changed\n%s", got.String())
		}
	})
	return &got
}
