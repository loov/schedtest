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

func TestHistoryOverlayLayout(t *testing.T) {
	const file = "case_overlay_test.go"
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, fields := range []string{"A, B [1]int", "B, A [1]int", "A, B [1]int8", "A, B [2]int"} {
		code := strings.Replace(string(src), "A, B [1]int", fields, 1)
		cfg := schedtest.ModelConfig{Overlay: map[string][]byte{file: []byte(code)}}
		_, input := schedtest.CompileLinear(cfg, 0,
			func(n int, x overlayCase) (int, int) { return n, int(x.A[0]) },
			func(s *schedtest.Scenario, h *schedtest.History[overlayCase, int]) {
				s.Go("", func(*schedtest.Actor) {
					var x overlayCase
					x.A[0], x.B[0] = 1, 2
					h.End(h.Begin(x), 1)
				})
			})
		_, output := schedtest.CompileLinearCase(cfg, 0,
			func(n, x int) (int, overlayCase) { return n, overlayCase{} }, 1,
			func(s *schedtest.Scenario, h *schedtest.History[int, overlayCase], p *int) {
				s.Go("", func(*schedtest.Actor) { h.End(h.Begin(*p), overlayCase{}) })
			})
		for _, err := range []error{input, output} {
			if fields == "A, B [1]int" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "history") {
				t.Errorf("%s: got %v", fields, err)
			}
		}
	}
}
