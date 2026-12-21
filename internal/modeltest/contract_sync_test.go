package modeltest

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

// shelf holds the synchronization values that TestContractReadOnlySync
// changes from a contract.
type shelf struct {
	mu   sync.Mutex
	rw   sync.RWMutex
	wg   sync.WaitGroup
	cond *sync.Cond
	m    sync.Map
	flag atomic.Bool
	stop context.CancelFunc
	ch   chan int
	off  func() bool // stops an AfterFunc
}

// use calls one operation.
func (s *shelf) use(op int) bool {
	switch op {
	case 0:
		_, ok := s.m.Load(1)
		return ok
	case 1:
		return s.mu.TryLock() && s.mu.TryLock()
	case 2:
		return s.rw.TryLock() && s.rw.TryRLock()
	case 3:
		// Unlocks do nothing, also when they do not match a lock.
		s.mu.Unlock()
		s.rw.Unlock()
		s.rw.RUnlock()
		s.rw.RLock()
		s.rw.Lock()
		return true
	case 4:
		s.mu.Lock()
		return !s.mu.TryLock() || !s.rw.TryLock()
	case 5:
		return s.flag.Load()
	case 6:
		s.m.Store(1, 2)
	case 7:
		s.m.Delete(1)
	case 8:
		s.wg.Add(1)
	case 9:
		s.wg.Done()
	case 10:
		s.flag.Store(true)
	case 11:
		s.flag.CompareAndSwap(false, true)
	case 12:
		s.stop()
	case 13:
		s.cond.Signal()
	case 14:
		s.cond.Wait()
	case 15:
		close(s.ch)
	case 16:
		s.off()
	}
	return true
}

//schedtest:requires s.use(op)
func (s *shelf) used(op int) {}

// TestContractReadOnlySync calls synchronization operations in a contract.
// Each one has no effect or fails the run, and the state after the contract
// shows it.
func TestContractReadOnlySync(t *testing.T) {
	ops := []string{
		0: "", 1: "", 2: "", 3: "", 4: "requires failed", 5: "requires failed",
		6: "contract changed shared state", 7: "contract changed shared state", 8: "contract changed shared state", 9: "contract changed shared state",
		10: "contract changed shared state", 11: "contract changed shared state", 12: "contract", 13: "condition operation in read-only check",
		14: "condition operation in read-only check", 15: "contract",
		16: "context.AfterFunc stop in contract",
	}
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("a", func(a *schedtest.Actor) {
			var v shelf
			v.cond = sync.NewCond(&v.mu)
			v.m.Store(1, 1)
			v.wg.Add(1)
			v.ch = make(chan int)
			ctx, stop := context.WithCancel(context.Background())
			v.stop = stop
			v.off = context.AfterFunc(ctx, func() {})
			v.used(a.Choose("case", 17))
			if x, ok := v.m.Load(1); x != 1 || !ok {
				a.Fatal("map changed")
			}
			if !v.mu.TryLock() || !v.rw.TryLock() {
				a.Fatal("lock taken")
			}
			if v.flag.Load() || ctx.Err() != nil {
				a.Fatal("flag or context changed")
			}
			v.wg.Done()
			v.wg.Wait()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	for op, want := range ops {
		err := runCase(t, m, map[string]int{"case": op}, len(ops))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("operation %d: want %q, got %v", op, want, err)
		}
	}
}
