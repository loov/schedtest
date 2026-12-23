package modeltest

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// A regression in ReplayNative could kill the process or fail the host
// test directly. Keep that risk inside a child running only this test.
func nativeChild(t *testing.T) bool {
	t.Helper()
	const marker = "SCHEDTEST_REPLAY_CHILD"
	if os.Getenv(marker) == t.Name() {
		return true
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), bin, "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), marker+"="+t.Name())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("replay child: %v\n%s", err, out)
	}
	return false
}

func badUnlock(mu *sync.Mutex) { mu.Unlock() }

func TestNativeFatalUnlock(t *testing.T) {
	if !nativeChild(t) {
		return
	}
	for i := range 5 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			var mu sync.Mutex
			var rw sync.RWMutex
			s.Go("actor", func(*schedtest.Actor) {
				switch i {
				case 0:
					badUnlock(&mu)
				case 1:
					rw.Unlock()
				case 2:
					defer rw.RUnlock()
				case 3:
					sync.NewCond(&mu).Wait()
				case 4:
					panic("sync: unlock of unlocked mutex")
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		if f, ok := errors.AsType[*schedtest.Failure](failure); !ok || !f.Matches(f) {
			t.Fatalf("case %d: %v", i, failure)
		}
		replay, err := m.ReplayNative(t, failure)
		if i == 4 {
			if err != nil || !replay.Reproduced {
				t.Fatalf("ordinary panic: %+v, %v", replay, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "fatal") || replay.Native != nil || replay.Reference == nil {
			t.Errorf("case %d: %+v, %v", i, replay, err)
		}
	}
}
