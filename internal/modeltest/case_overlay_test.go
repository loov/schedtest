package modeltest

import (
	"os"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

type overlayCase struct{ A, B [1]int }

func checkCaseLayout(s *schedtest.Scenario, x overlayCase) {
	s.Go("check", func(*schedtest.Actor) {
		if x.A[0] != 1 {
			panic("wrong input")
		}
	})
}

func checkLinearLayout(s *schedtest.Scenario, _ *schedtest.History[int, result], x *overlayCase) {
	checkCaseLayout(s, *x)
}

func TestCaseOverlayLayout(t *testing.T) {
	const file = "case_overlay_test.go"
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, fields := range []string{"A, B [1]int", "B, A [1]int", "A, B [1]int8", "A, B [2]int"} {
		code := strings.Replace(string(src), "A, B [1]int", fields, 1)
		cfg := schedtest.ModelConfig{Overlay: map[string][]byte{file: []byte(code)}}
		x := overlayCase{}
		x.A[0], x.B[0] = 1, 2
		_, ordinary := schedtest.CompileCaseWithConfig(cfg, x, checkCaseLayout)
		_, linear := schedtest.CompileLinearCase(cfg, 0, queueStep, x, checkLinearLayout)
		for _, err := range []error{ordinary, linear} {
			if fields == "A, B [1]int" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "case input") {
				t.Errorf("%s: got %v", fields, err)
			}
		}
	}
}
