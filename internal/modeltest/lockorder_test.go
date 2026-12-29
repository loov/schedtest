package modeltest

import (
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

//schedtest:lockorder ledger.mu < account.mu
//schedtest:lockorder account.mu by id

type ledger struct {
	mu    sync.Mutex
	moves int
}

type account struct {
	id      int
	mu      sync.Mutex
	balance int
}

// move takes the ledger first and the accounts by id.
func move(l *ledger, from, to *account, n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	first, second := from, to
	if second.id < first.id {
		first, second = second, first
	}
	first.mu.Lock()
	second.mu.Lock()
	from.balance -= n
	to.balance += n
	second.mu.Unlock()
	first.mu.Unlock()
	l.moves++
}

// moveUnordered takes the accounts in argument order.
func moveUnordered(from, to *account, n int) {
	from.mu.Lock()
	to.mu.Lock()
	from.balance -= n
	to.balance += n
	to.mu.Unlock()
	from.mu.Unlock()
}

// audit takes an account before the ledger.
func audit(l *ledger, a *account) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	l.mu.Lock()
	defer l.mu.Unlock()
	return a.balance + l.moves
}

// TestLockOrder checks transfers that follow the declared order in both
// directions.
func TestLockOrder(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		l := &ledger{}
		a, b := &account{id: 1}, &account{id: 2}
		s.Go("a", func(*schedtest.Actor) { move(l, a, b, 1) })
		s.Go("b", func(*schedtest.Actor) { move(l, b, a, 1) })
	}, schedtest.Options{})
}

// TestLockOrderFailures checks both kinds of declared order. Each fails
// with one actor, before any schedule could deadlock.
func TestLockOrderFailures(t *testing.T) {
	for name, tt := range map[string]struct {
		setup func(*schedtest.Scenario)
		want  string
	}{
		"before": {
			func(s *schedtest.Scenario) {
				l, a := &ledger{}, &account{id: 1}
				s.Go("a", func(*schedtest.Actor) { audit(l, a) })
			},
			"lockorder_test.go:57: took modeltest.ledger.mu while holding modeltest.account.mu, but the lock order at lockorder_test.go:12 takes modeltest.ledger.mu first",
		},
		"by": {
			func(s *schedtest.Scenario) {
				a, b := &account{id: 1}, &account{id: 2}
				s.Go("a", func(*schedtest.Actor) { moveUnordered(b, a, 1) })
			},
			"lockorder_test.go:46: took modeltest.account.mu with id 1 while holding one with id 2, but the lock order at lockorder_test.go:13 takes them by increasing id",
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, err := schedtest.Compile(tt.setup)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("want %q, got %v", tt.want, err)
			}
		})
	}
}

// TestLockOrderLoadErrors checks the directives the loader rejects.
func TestLockOrderLoadErrors(t *testing.T) {
	src, err := os.ReadFile("lockorder_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range lockOrderLoadErrorsCases() {
		changed := strings.Replace(string(src), tt.before, tt.after, 1)
		cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"lockorder_test.go": []byte(changed)}}
		_, err := cfg.Compile(func(s *schedtest.Scenario) {
			s.Go("a", func(*schedtest.Actor) {})
		})
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: want %q, got %v", tt.after, tt.want, err)
		}
	}
}

func lockOrderLoadErrorsCases() []sourceEdit {
	const order = "//schedtest:lockorder ledger.mu < " + "account.mu\n"
	return []sourceEdit{
		{order, "//schedtest:lockorder bank.mu < account.mu\n", `"bank.mu" is not Type.field of a type in this package`},
		{order, "//schedtest:lockorder ledger.moves < account.mu\n", "ledger has no sync.Mutex or sync.RWMutex field moves"},
		{order, "//schedtest:lockorder account.mu by balanc\n", "account has no integer field balanc"},
		{order, "//schedtest:lockorder ledger.mu\n", "write A.f < B.g or A.f by key"},
		{order, "//schedtest:lockorder ledger.mu < account.mu < ledger.mu\n", "lockorder_test.go:12 puts modeltest."},
	}
}

//schedtest:lockorder shard.mu by hash

type shard struct {
	hash uint64
	mu   sync.Mutex
}

// TestLockOrderUnsigned orders keys that do not fit in an int64.
func TestLockOrderUnsigned(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		a, b := &shard{hash: 1}, &shard{hash: 1 << 63}
		s.Go("a", func(*schedtest.Actor) {
			a.mu.Lock()
			b.mu.Lock()
		})
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		a, b := &shard{hash: 1}, &shard{hash: 1 << 63}
		s.Go("a", func(*schedtest.Actor) {
			b.mu.Lock()
			a.mu.Lock()
		})
	}, "took modeltest.shard.mu with hash 1 while holding one with hash 9223372036854775808,")
}

//schedtest:lockorder outer.mu < inner.mu
//schedtest:lockorder outer.rw < inner.mu

type outer struct {
	mu sync.Mutex
	rw sync.RWMutex
}

type inner struct{ mu sync.Mutex }

// TestLockOrderTryLock takes locks against the order with TryLock, which
// never blocks. A Lock after it still has to follow the order.
func TestLockOrderTryLock(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		var o outer
		var i inner
		s.Go("a", func(a *schedtest.Actor) {
			i.mu.Lock()
			if !o.mu.TryLock() || !o.rw.TryLock() {
				a.Fatal("busy")
			}
			o.rw.Unlock()
			if !o.rw.TryRLock() {
				a.Fatal("busy")
			}
		})
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		var o outer
		var i inner
		s.Go("a", func(*schedtest.Actor) {
			if i.mu.TryLock() {
				o.mu.Lock()
			}
		})
	}, "took modeltest.outer.mu while holding modeltest.inner.mu")
	checkRun(t, func(s *schedtest.Scenario) {
		var o outer
		var i inner
		s.Go("a", func(*schedtest.Actor) {
			if o.rw.TryRLock() {
				i.mu.Lock()
				o.rw.RUnlock()
				o.rw.RLock()
			}
		})
	}, "took modeltest.outer.rw while holding modeltest.inner.mu")
}

//schedtest:lockorder crate.mu < sealed.mu
//schedtest:lockorder crate.mu by id

type crate[T any] struct {
	mu sync.Mutex
	v  T
	id int
}

type sealed = seal

type seal struct{ mu sync.Mutex }

// TestLockOrderTypes checks an order that names a generic type and an
// alias.
func TestLockOrderTypes(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		small, large := &crate[int]{id: 1}, &crate[[3]int]{id: 2}
		var last seal
		s.Go("a", func(*schedtest.Actor) {
			small.mu.Lock()
			large.mu.Lock()
			last.mu.Lock()
		})
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		var b crate[int]
		var last seal
		s.Go("a", func(*schedtest.Actor) {
			last.mu.Lock()
			b.mu.Lock()
		})
	}, "took modeltest.crate.mu while holding modeltest.seal.mu, but")
	checkRun(t, func(s *schedtest.Scenario) {
		small, large := &crate[int]{id: 1}, &crate[[3]int]{id: 2}
		s.Go("a", func(*schedtest.Actor) {
			large.mu.Lock()
			small.mu.Lock()
		})
	}, "took modeltest.crate.mu with id 1 while holding one with id 2")
}

// TestLockOrderLocalType gives no class to a type declared in a function,
// although it has the name of an ordered type.
func TestLockOrderLocalType(t *testing.T) {
	type account struct{ mu sync.Mutex }
	checkRun(t, func(s *schedtest.Scenario) {
		var l ledger
		var a account
		s.Go("a", func(*schedtest.Actor) {
			a.mu.Lock()
			l.mu.Lock()
		})
	}, "")
}

// TestLockOrderClasses rejects a class that no lock can have.
func TestLockOrderClasses(t *testing.T) {
	checkLoad(t, lockOrderClassesCases())
}

func lockOrderClassesCases() []loadCase {
	const slashes = "//"
	return []loadCase{
		{"type boxes = crate[int]\n\n" + slashes + "schedtest:lockorder boxes.mu < ledger.mu\n", "boxes is one instance of the generic type crate"},
		{"type plain = struct{ mu sync.Mutex }\n\n" + slashes + "schedtest:lockorder plain.mu < ledger.mu\n", "plain is an alias of a type without a name"},
		{"type held struct{ crate[int] }\n\n" + slashes + "schedtest:lockorder held.mu < ledger.mu\n", "held has no sync.Mutex or sync.RWMutex field mu"},
		{"type twoKeys struct{ mu sync.Mutex; id, seq int }\n\n" + slashes + "schedtest:lockorder twoKeys.mu by id\n" + slashes + "schedtest:lockorder ledger.mu < twoKeys.mu\n" + slashes + "schedtest:lockorder twoKeys.mu by id\n", ""},
		{"type twoKeys struct{ mu sync.Mutex; id, seq int }\n\n" + slashes + "schedtest:lockorder twoKeys.mu by id\n" + slashes + "schedtest:lockorder twoKeys.mu by seq\n", "takes modeltest.twoKeys.mu by id, but the one at contract_test.go:"},
		{"type embeds struct{ sync.Mutex }\n\n" + slashes + "schedtest:lockorder embeds.Mutex < ledger.mu\n", ""},
	}
}
