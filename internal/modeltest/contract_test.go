package modeltest

import (
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

type boundedQueue struct {
	mu    sync.Mutex
	items []int
	limit int
}

//schedtest:requires v >= 0
//schedtest:ensures ok == (n < q.limit)
func (q *boundedQueue) put(v int) (n int, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	n = len(q.items)
	if n >= q.limit {
		return n, false
	}
	q.items = append(q.items, v)
	return n, true
}

// putBroken claims room it does not check.
//
//schedtest:ensures ok
func (q *boundedQueue) putBroken(v int) (ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) >= q.limit {
		return false
	}
	q.items = append(q.items, v)
	return true
}

// clamp checks a parameter at entry even though the body reassigns it.
//
//schedtest:ensures v >= 0
func clamp(v int) int {
	if v < 0 {
		v = 0
	}
	return v
}

//schedtest:ensures false
func mustPanic() { panic("boom") }

// TestContracts checks that requires and ensures hold in every schedule
// of a queue that keeps them.
func TestContracts(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		q := &boundedQueue{limit: 1}
		s.Go("a", func(*schedtest.Actor) { q.put(1) })
		s.Go("b", func(*schedtest.Actor) { q.put(2) })
	}, schedtest.Options{})
}

// TestContractFailures checks which side each failed contract blames.
func TestContractFailures(t *testing.T) {
	for name, tt := range map[string]struct {
		setup func(*schedtest.Scenario)
		want  []string
	}{
		"requires": {
			func(s *schedtest.Scenario) {
				q := &boundedQueue{limit: 1}
				s.Go("a", func(*schedtest.Actor) { q.put(-1) })
			},
			[]string{"contract_test.go:18: boundedQueue.put requires v >= 0", "called from contract_test.go:"},
		},
		"ensures": {
			func(s *schedtest.Scenario) {
				q := &boundedQueue{limit: 1}
				s.Go("a", func(*schedtest.Actor) { q.putBroken(1) })
				s.Go("b", func(*schedtest.Actor) { q.putBroken(2) })
			},
			[]string{"contract_test.go:33: boundedQueue.putBroken ensures ok"},
		},
		"entry value": {
			func(s *schedtest.Scenario) {
				s.Go("a", func(*schedtest.Actor) { clamp(-1) })
			},
			[]string{"contract_test.go:46: clamp ensures v >= 0"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, err := schedtest.Compile(tt.setup)
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(schedtest.Options{})
			for _, want := range tt.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("want %q, got %v", want, err)
				}
			}
		})
	}
}

// TestEnsuresSkippedOnPanic checks that a panicking call does not check
// its postcondition.
func TestEnsuresSkippedOnPanic(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) {
			defer func() { _ = recover() }()
			mustPanic()
		})
	}, schedtest.Options{})
}

// TestContractLoadErrors checks the directives the loader rejects, by
// editing this file in an overlay.
func TestContractLoadErrors(t *testing.T) {
	src, err := os.ReadFile("contract_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ before, after, want string }{
		{"//schedtest:ensures v >= 0\n", "//schedtest:ensures v >= \n", "contract_test.go:46:25: ensures: expected operand"},
		{"//schedtest:ensures v >= 0\n", "//schedtest:ensures w >= 0\n", "contract_test.go:46:21: undefined: w"},
		{"//schedtest:ensures v >= 0\n", "//schedtest:ensures v\n", "contract_test.go:46:21: cannot use v"},
		{"func clamp(v int) int {\n", "func clamp(v int) int {\n//schedtest:requires v > 0\n", "contract_test.go:48:1: schedtest:requires belongs in the doc comment of a function"},
		{"func (q *boundedQueue) putBroken(", "func (*boundedQueue) putBroken(", "name the receiver of boundedQueue.putBroken"},
	} {
		changed := strings.Replace(string(src), tt.before, tt.after, 1)
		cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"contract_test.go": []byte(changed)}}
		_, err := cfg.Compile(func(s *schedtest.Scenario) {
			s.Go("a", func(*schedtest.Actor) { clamp(1) })
		})
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: want %q, got %v", tt.after, tt.want, err)
		}
	}
}
