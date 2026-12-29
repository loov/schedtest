package modeltest

import (
	"os"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/snapshotprogram"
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
	src, err := os.ReadFile("case_overlay_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for fields, cfg := range layoutConfigs(src) {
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
	src, err := os.ReadFile("case_overlay_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for fields, cfg := range layoutConfigs(src) {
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

func TestNamedSetupSignature(t *testing.T) {
	src, err := os.ReadFile("testdata/snapshotprogram/program.go")
	if err != nil {
		t.Fatal(err)
	}
	signatureConfigs(src, func(sig string, cfg schedtest.ModelConfig) {
		_, err := schedtest.CompileCaseWithConfig(cfg, 1, snapshotprogram.SetupCase)
		if sig == validSignature && err != nil || sig != validSignature && (err == nil || !strings.Contains(err.Error(), "cannot locate scenario")) {
			t.Errorf("%s: %v", sig, err)
		}
	})
}

const validSignature = "(s *scenarioAlias, n int)"

func signatureConfigs(src []byte, yield func(string, schedtest.ModelConfig)) {
	for _, sig := range []string{validSignature, "[T any](s *scenarioAlias, n int)", "(s *scenarioAlias)", "(s *scenarioAlias, n, m int)", "(s *scenarioAlias, n ...int)", "(s *scenarioAlias, n int) (x int)", "(_ *int, n int)"} {
		body := "{s.Go(\"actor\",func(*schedtest.Actor){});return}"
		if strings.Contains(sig, "_ *int") {
			body = "{panic(\"wrong signature\")}"
		}
		code := strings.Replace(string(src), "(*schedtest.Scenario, int) {}", sig+body+"\ntype scenarioAlias = schedtest.Scenario", 1)
		cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"program.go": []byte(code)}}
		yield(sig, cfg)
	}
}

func layoutConfigs(src []byte) func(func(string, schedtest.ModelConfig) bool) {
	return func(yield func(string, schedtest.ModelConfig) bool) {
		for _, fields := range []string{"A, B [1]int", "B, A [1]int", "A, B [1]int8", "A, B [2]int"} {
			code := strings.Replace(string(src), "A, B [1]int", fields, 1)
			cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"case_overlay_test.go": []byte(code)}}
			if !yield(fields, cfg) {
				return
			}
		}
	}
}
