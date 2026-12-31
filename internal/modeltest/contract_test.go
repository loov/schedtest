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
	//schedtest:snapshot before = len(q.items)
	q.items = append(q.items, v)
	//schedtest:assert len(q.items) == before+1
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
			[]string{"contract_test.go:35: boundedQueue.putBroken ensures ok"},
		},
		"entry value": {
			func(s *schedtest.Scenario) {
				s.Go("a", func(*schedtest.Actor) { clamp(-1) })
			},
			[]string{"contract_test.go:48: clamp ensures v >= 0"},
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
	for _, tt := range contractLoadErrorsCases() {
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

func contractLoadErrorsCases() []sourceEdit {
	return []sourceEdit{
		{"//schedtest:ensures v >= 0\n", "//schedtest:ensures v >= \n", "contract_test.go:48:25: ensures: expected operand"},
		{"//schedtest:ensures v >= 0\n", "//schedtest:ensures w >= 0\n", "contract_test.go:48:21: undefined: w"},
		{"//schedtest:ensures v >= 0\n", "//schedtest:ensures v\n", "contract_test.go:48:21: v is not a bool"},
		{"func clamp(v int) int {\n", "func clamp(v int) int {\n//schedtest:requires v > 0\n", "contract_test.go:50:1: schedtest:requires belongs in the doc comment of a function"},
		{"func (q *boundedQueue) " + "limitOf()", "func (*boundedQueue) limitOf()", "name the receiver of boundedQueue.limitOf"},
	}
}

// limitOf has a contract but does not use its receiver.
//
//schedtest:ensures n >= 0
func (q *boundedQueue) limitOf() (n int) { return 1 }

//schedtest:requires q.mu.Held() && q.mu.Locked()
func (q *boundedQueue) lenLocked() int { return len(q.items) }

//schedtest:requires !q.mu.Held()
//schedtest:ensures !q.mu.Held()
func (q *boundedQueue) length() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.lenLocked()
}

// leak returns with the lock held.
//
//schedtest:ensures !q.mu.Held()
func (q *boundedQueue) leak() { q.mu.Lock() }

type lockStats struct {
	rw   sync.RWMutex
	wg   sync.WaitGroup
	once sync.Once
	cond *sync.Cond
	n    int
}

//schedtest:requires s.rw.RHeld() && !s.rw.Held() && !s.rw.Locked() && s.rw.Readers() >= 1
func (s *lockStats) readLocked() int { return s.n }

//schedtest:requires s.rw.Held() && s.rw.Locked() && s.rw.Readers() == 0
func (s *lockStats) writeLocked() { s.n++ }

//schedtest:ensures s.once.Done()
func (s *lockStats) setup() { s.once.Do(func() { s.n++ }) }

//schedtest:requires s.wg.Count() == want && s.cond.Waiters() == 0
func (s *lockStats) pending(want int) {}

// TestLockStateContracts checks the lock state methods in contracts
// across every schedule.
func TestLockStateContracts(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		q := &boundedQueue{limit: 2}
		st := &lockStats{}
		st.cond = sync.NewCond(&st.rw)
		st.wg.Add(1)
		st.pending(1)
		s.Go("queue", func(*schedtest.Actor) {
			q.put(1)
			q.length()
		})
		s.Go("reader", func(*schedtest.Actor) {
			st.setup()
			st.rw.RLock()
			st.readLocked()
			st.rw.RUnlock()
		})
		s.Go("writer", func(*schedtest.Actor) {
			st.setup()
			st.rw.Lock()
			st.writeLocked()
			st.rw.Unlock()
			q.length()
		})
	}, schedtest.Options{})
}

// TestLockStateFailures checks a helper called without its lock and a
// method that returns with the lock held.
func TestLockStateFailures(t *testing.T) {
	for name, tt := range map[string]struct {
		setup func(*schedtest.Scenario)
		want  string
	}{
		"not held": {
			func(s *schedtest.Scenario) {
				q := &boundedQueue{limit: 1}
				s.Go("a", func(*schedtest.Actor) { q.lenLocked() })
			},
			"boundedQueue.lenLocked requires q.mu.Held() && q.mu.Locked(), called from",
		},
		"held by another actor": {
			func(s *schedtest.Scenario) {
				q := &boundedQueue{limit: 1}
				s.Go("a", func(*schedtest.Actor) { q.mu.Lock() })
				s.Go("b", func(*schedtest.Actor) { q.lenLocked() })
			},
			"boundedQueue.lenLocked requires",
		},
		"leaked": {
			func(s *schedtest.Scenario) {
				q := &boundedQueue{limit: 1}
				s.Go("a", func(*schedtest.Actor) { q.leak() })
			},
			"boundedQueue.leak ensures !q.mu.Held()",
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

// take checks that the queue is not empty before reading from it.
func (q *boundedQueue) take() (v int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	//schedtest:assert len(q.items) > 0 && q.mu.Held()
	v = q.items[0]
	q.items = q.items[1:]
	switch {
	case v < 0:
		//schedtest:assert v == -1
		return 0
	}
	return v
}

// TestAssert checks asserts in a method, a case clause and an actor.
func TestAssert(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		q := &boundedQueue{limit: 2}
		s.Go("a", func(*schedtest.Actor) {
			n, ok := q.put(1)
			//schedtest:assert !ok || n <= 1
			if ok && n >= 0 {
				q.take()
			}
		})
		s.Go("b", func(*schedtest.Actor) { q.put(0) })
	}, schedtest.Options{})

	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		q := &boundedQueue{limit: 1}
		s.Go("a", func(*schedtest.Actor) { q.take() })
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "boundedQueue.take assert len(q.items) > 0 && q.mu.Held()"
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("want %q, got %v", want, err)
	}

	// put requires nonnegative inputs. Seed the queue directly to
	// exercise the case clause with both a sentinel and a bad value.
	for _, value := range []int{-1, -2} {
		m, err := schedtest.CompileCase(value, func(s *schedtest.Scenario, v int) {
			q := &boundedQueue{limit: 1, items: []int{v}}
			s.Go("a", func(*schedtest.Actor) { q.take() })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if value == -1 {
			if err != nil {
				t.Fatal(err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "boundedQueue.take assert v == -1") {
			t.Fatalf("want failed assertion in case clause, got %v", err)
		}
	}
}

// TestAssertLoadErrors checks where an assert cannot stand.
func TestAssertLoadErrors(t *testing.T) {
	src, err := os.ReadFile("contract_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range assertLoadErrorsCases() {
		changed := strings.Replace(string(src), tt.before, tt.after, 1)
		if changed == string(src) {
			t.Fatalf("%q not found", tt.before)
		}
		cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"contract_test.go": []byte(changed)}}
		_, err := cfg.Compile(func(s *schedtest.Scenario) {
			s.Go("a", func(*schedtest.Actor) { clamp(1) })
		})
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: want %q, got %v", tt.after, tt.want, err)
		}
	}
}

func assertLoadErrorsCases() []sourceEdit {
	const take = "\tv = q.items" + "[0]\n"
	return []sourceEdit{
		{take, "\tv = q.items[0] //schedtest:assert v > 0\n", "schedtest:assert must be on its own line"},
		{take, "\tv = q.items[min(0,\n\t//schedtest:assert v > 0\n\t0)]\n", "schedtest:assert must be a statement of its own"},
		{"\t\treturn " + "0\n", "\t\treturn 0\n\t\t//schedtest:assert v > 0\n", "schedtest:assert after return never runs"},
		{"// take checks" + " that", "//schedtest:assert true\n//", "schedtest:assert belongs inside a function body"},
		{"\tswitch " + "{\n", "\tswitch {\n\t//schedtest:assert true\n", "schedtest:assert must be a statement of its own"},
		{"type lockStats" + " struct {", "//schedtest:assert true\n\ntype lockStats struct {", "schedtest:assert belongs inside a function body"},
	}
}

type tally struct{ n int }

//schedtest:ensures t.n == old(t.n)+d
func (t *tally) add(d int) {
	//schedtest:snapshot before = t.n
	t.n += d
	//schedtest:assert t.n == before+d
}

//schedtest:ensures t.n == old(t.n)+d
func (t *tally) addBroken(d int) {
	t.n += d
	if d > 1 {
		t.n--
	}
}

// TestOld checks old values on entry.
func TestOld(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		q := &boundedQueue{limit: 3}
		s.Go("a", func(*schedtest.Actor) {
			q.put(1)
			var c tally
			c.add(2)
		})
		s.Go("b", func(*schedtest.Actor) { q.put(2) })
	}, schedtest.Options{})

	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) {
			var c tally
			c.addBroken(2)
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "tally.addBroken ensures t.n == old(t.n)+d"
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("want %q, got %v", want, err)
	}
}

//schedtest:requires q != nil
//schedtest:ensures q == nil || old(q.limit) == q.limit
func (q *boundedQueue) grow(v int) {
	//schedtest:snapshot before = len(q.items)
	q.items = append(q.items, v)
	//schedtest:assert len(q.items) == before+1
}

// TestOldAfterRequires checks requires before it saves old values on entry,
// so a nil argument blames the caller.
func TestOldAfterRequires(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) {
			var q *boundedQueue
			q.grow(1)
		})
	}, "requires failed at contract_test.go:")
	checkRun(t, func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { new(boundedQueue).grow(1) })
	}, "")
}

//schedtest:ensures len(q.items) == 0 || q.items[0] == old(q.items[0])+1
func (q *boundedQueue) raise() {
	if len(q.items) > 0 {
		q.items[0]++
	}
}

//schedtest:ensures len(q.items) == 0 || q.items[0] == old(q.head())+1
func (q *boundedQueue) raiseSafely() {
	if len(q.items) > 0 {
		q.items[0]++
	}
}

// head returns the first item, or zero without one.
func (q *boundedQueue) head() int {
	if len(q.items) == 0 {
		return 0
	}
	return q.items[0]
}

// TestOldUnreached saves old values for an ensures that does not look at
// them.
func TestOldUnreached(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { new(boundedQueue).raise() })
	}, "raise: runtime error: index out of range [0] with length 0")
	checkRun(t, func(s *schedtest.Scenario) {
		q := &boundedQueue{items: []int{3}}
		s.Go("a", func(*schedtest.Actor) { new(boundedQueue).raiseSafely(); q.raiseSafely() })
	}, "")
}

// TestOldLoadErrors checks the old values the loader rejects. Only ensures
// has old.
func TestOldLoadErrors(t *testing.T) {
	src, err := os.ReadFile("contract_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range oldLoadErrorsCases() {
		changed := strings.Replace(string(src), tt.before, tt.after, 1)
		if changed == string(src) {
			t.Fatalf("%q not found", tt.before)
		}
		cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"contract_test.go": []byte(changed)}}
		_, err := cfg.Compile(func(s *schedtest.Scenario) {
			s.Go("a", func(*schedtest.Actor) { clamp(1) })
		})
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: want %q, got %v", tt.after, tt.want, err)
		}
	}
}

func oldLoadErrorsCases() []sourceEdit {
	return []sourceEdit{
		{"//schedtest:requires v >= " + "0\n", "//schedtest:requires old(v) >= 0\n", "undefined: old"},
		{"//schedtest:assert t.n == before" + "+d\n", "//schedtest:assert t.n == old(t.n)+d\n", "undefined: old"},
		{"//schedtest:snapshot before = t.n" + "\n", "//schedtest:snapshot before = old(t.n)\n", "undefined: old"},
		{"//schedtest:ensures t.n == old(t.n)" + "+d\n", "//schedtest:ensures old(t) != nil\n", "old(t) would share memory"},
		{"//schedtest:ensures t.n == old(t.n)" + "+d\n", "//schedtest:ensures t.n == old(old(t.n))+d\n", "undefined: old"},
	}
}

// TestEnsuresGuardedField checks that an ensures may not read a guarded
// field after its function unlocks, and may when the caller holds the
// lock across the check.
func TestEnsuresGuardedField(t *testing.T) {
	src, err := os.ReadFile("contract_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range ensuresGuardedFieldCases() {
		changed := strings.Replace(string(src), tt.before, tt.after, 1)
		if changed == string(src) {
			t.Fatalf("%q not found", tt.before)
		}
		cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"contract_test.go": []byte(changed)}}
		_, err := cfg.Compile(func(s *schedtest.Scenario) {
			s.Go("a", func(*schedtest.Actor) { clamp(1) })
		})
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%q: want %q, got %v", tt.after, tt.want, err)
		}
	}
}

func ensuresGuardedFieldCases() []sourceEdit {
	return []sourceEdit{
		{"//schedtest:ensures ok == (n < " + "q.limit)\n", "//schedtest:ensures !ok || len(q.items) > n\n", "ensures reads q.items after put unlocks at"},
		{"//schedtest:requires q.mu.Held() && " + "q.mu.Locked()\n", "//schedtest:ensures len(q.items) >= 0\n", ""},
	}
}

// loadWith compiles an empty scenario with code appended to this file.
func loadWith(t *testing.T, code string) error {
	t.Helper()
	src, err := os.ReadFile("contract_test.go")
	if err != nil {
		t.Fatal(err)
	}
	cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"contract_test.go": append(append(src, '\n'), code...)}}
	_, err = cfg.Compile(func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { clamp(1) })
	})
	return err
}

// checkLoad compiles each piece of code and compares the load error. An
// empty want means the code loads.
func checkLoad(t *testing.T, tests []loadCase) {
	t.Helper()
	for _, tt := range tests {
		err := loadWith(t, tt.code)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s\nwant %q, got %v", tt.code, tt.want, err)
		}
	}
}

// TestDirectiveNames checks that no directive goes unread.
func TestDirectiveNames(t *testing.T) {
	checkLoad(t, directiveNamesCases())
}

func directiveNamesCases() []loadCase {
	const slashes = "//"
	return []loadCase{
		{slashes + "schedtest:require v > 0\nfunc f(v int) {}\n", "unknown directive //schedtest:require,"},
		{slashes + " schedtest:requires v > 0\nfunc f(v int) {}\n", "write //schedtest:requires without a space"},
		{slashes + "/schedtest:requires false\nfunc f(v int) {}\n", "write //schedtest:requires with two slashes"},
		{"func f(v int) {\n\t" + slashes + "/schedtest:assert v > 100\n}\n", "write //schedtest:assert with two slashes"},
		{slashes + "schedtest:requires\tw > 0\nfunc f(v int) {}\n", "undefined: w"},
		{slashes + "schedtest:requires\nfunc f(v int) {}\n", "requires: expected operand"},
		{slashes + "schedtest:lockorder\tboundedQueue.mu\n", "write A.f < B.g or A.f by key"},
		{slashes + "schedtest:ensures v > 0\n" + slashes + "schedtest:requires v > 0\nfunc f(v int) {}\n", ""},
		{"func f(v int) {\n\t/*schedtest:assert v > 100*/\n}\n", "write //schedtest:assert as a line comment"},
	}
}

// TestDirectiveText checks the column of an expression whose text also
// occurs in the directive name, and a comment after an expression.
func TestDirectiveText(t *testing.T) {
	checkLoad(t, directiveTextCases())
}

func directiveTextCases() []loadCase {
	const slashes = "//"
	return []loadCase{
		{slashes + "schedtest:requires s\nfunc f(s int) {}\n", ":22: s is not a bool"},
		{slashes + "schedtest:requires v >= 0 // positive\nfunc f(v int) {}\n", ""},
		{slashes + "schedtest:lockorder boundedQueue.mu by limit // smallest first\n", ""},
	}
}

// TestInvariantReceiver names the receiver of a type after its first
// letter, also one that takes two bytes or follows an underscore.
func TestInvariantReceiver(t *testing.T) {
	checkLoad(t, invariantReceiverCases())
}

func invariantReceiverCases() []loadCase {
	const slashes = "//"
	return []loadCase{
		{slashes + "schedtest:invariant ü.n >= 0\ntype Ünit struct{ n int }\n", ""},
		{slashes + "schedtest:invariant y.n >= 0\ntype _yield struct{ n int }\n", ""},
		{"type Aunit struct{ n int }\n\n" + slashes + "schedtest:invariant b.n >= 0\ntype Balias = Aunit\n", ""},
		{slashes + "schedtest:invariant true\ntype _9 struct{ n int }\n", ""},
		{"func z() int { return 1 }\n\n" + slashes + "schedtest:invariant z() == 1\ntype Zcount struct{ n int }\n", "because the receiver z hides func z() int"},
		{"func z() int { return 1 }\n\n" + slashes + "schedtest:invariant z() == 1\ntype Zcount struct{ n int }\n", ":23: invariant: invalid operation"},
		{"var z = 1\n\ntype zpos struct{ x, y int }\n\n" + slashes + "schedtest:invariant z.at != (zpos{1, 2})\ntype Zspot struct{ at zpos }\n\nvar _ = z\n", ""},
		{"var z = 1\n\n" + slashes + "schedtest:invariant z.at >= 0 && z.typo > 0\ntype Ztypo struct{ at int }\n\nvar _ = z\n", ":38: z.typo undefined (type *Ztypo has no field or method typo)"},
		{slashes + "schedtest:invariant old(o.n) >= 0\ntype Oldie struct{ n int }\n", "undefined: old"},
		{"var w = 1\n\n" + slashes + "schedtest:invariant !w.mu.Locked() || w.n >= 0\ntype Wcount struct {\n\tmu sync.Mutex\n\tn  int\n}\n", ""},
	}
}

// TestContractLineDirective checks contracts after a //line comment, as
// generated Go files have.
func TestContractLineDirective(t *testing.T) {
	checkLoad(t, contractLineDirectiveCases())
}

func contractLineDirectiveCases() []loadCase {
	const slashes = "//"
	return []loadCase{
		{slashes + "line gen.y:9000\nfunc f(v int) {\n\tv++\n\t" + slashes + "schedtest:assert v > 0\n\tv++\n}\n", ""},
		{slashes + "line gen.y:9000\nfunc f(v int) {\n\tv++\n\t" + slashes + "schedtest:assert w > 0\n\tv++\n}\n", "gen.y:9002: undefined: w"},
		{slashes + "line gen.y:3\nfunc f(v int) {\n\tv++ " + slashes + "schedtest:assert v > 0\n}\n", "gen.y:4: schedtest:assert must be on its own line"},
		{slashes + "schedtest:requires v > 0\n" + slashes + "line gen.y:9000\nfunc f(v int) {\n\tw++\n}\n", "gen.y:9001: undefined: w"},
	}
}

type turnstile struct{ mu sync.Mutex }

func (t *turnstile) Lock()   { t.mu.Lock() }
func (t *turnstile) Unlock() { t.mu.Unlock() }

type countdown struct {
	mu sync.Mutex
	wg sync.WaitGroup
}

// finish releases one count and leaves the lock as it found it.
//
//schedtest:ensures c.wg.Count() == old(c.wg.Count())-1
//schedtest:ensures c.mu.Locked() == old(c.mu.Locked())
func (c *countdown) finish() { c.wg.Done() }

//schedtest:ensures c.wg.Count() == old(c.wg.Count())
func (c *countdown) finishBroken() { c.wg.Done() }

// TestOldLockState saves lock state with old.
func TestOldLockState(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		var c countdown
		c.wg.Add(1)
		s.Go("a", func(*schedtest.Actor) { c.finish() })
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		var c countdown
		c.wg.Add(1)
		s.Go("a", func(*schedtest.Actor) { c.finishBroken() })
	}, "countdown.finishBroken ensures c.wg.Count() == old(c.wg.Count())")
}

// checkRun explores a scenario in optimized and comparison modes
// with every reduction. An empty want means every schedule
// passes. Both modes share the code that runs contracts, so they agree
// on a contract that never ran. A case that passes needs another one that
// fails in the same place.
func checkRun(t *testing.T, setup func(*schedtest.Scenario), want string) {
	t.Helper()
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		m, err := schedtest.ModelConfig{Mode: mode}.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		checkReductions(t, m, want)
	}
}

// TestEnsuresGuardedForms finds the read of a guarded field in each form
// an ensures can take.
func TestEnsuresGuardedForms(t *testing.T) {
	checkLoad(t, ensuresGuardedFormsCases())
}

func ensuresGuardedFormsCases() []loadCase {
	const (
		slashes = "//"
		meter   = "type meter struct {\n\tmu sync.Mutex\n\tn, limit int\n}\n"
		shop    = "type till struct{ coins, rate int }\ntype slot struct{ left, price int }\ntype ledgered struct{ sales int }\n" +
			"type shop struct {\n\tmu sync.Mutex\n\ttill till\n\tshelf [2]slot\n\tledgered\n}\n"
		sell    = "func (s *shop) sell() {\n\ts.mu.Lock()\n\ts.till.coins++\n\ts.shelf[0].left--\n\ts.sales++\n\ts.mu.Unlock()\n}\n"
		far     = "type ledgered struct{ sales int }\ntype locked struct{ mu sync.Mutex; n int }\ntype depot struct {\n\tmu sync.Mutex\n\t*ledgered\n\t*locked\n}\n"
		farSell = "func (d *depot) sell() {\n\td.mu.Lock()\n\td.sales++\n\td.n++\n\td.mu.Unlock()\n}\n"
		farSwap = "func (d *depot) swap() {\n\td.mu.Lock()\n\td.ledgered = &ledgered{}\n\td.mu.Unlock()\n}\n"
		inc     = "func (m *meter) inc() {\n\tm.mu.Lock()\n\tm.n++\n\tm.mu.Unlock()\n}\n"
	)
	return []loadCase{
		{meter + slashes + "schedtest:ensures m.n == old(m.n)+1\n" + inc, "ensures reads m.n after inc unlocks at"},
		{meter + slashes + "schedtest:ensures m.mu.Locked() || m.n > 0\n" + inc, "ensures reads m.n after inc unlocks at"},
		{meter + slashes + "schedtest:ensures old(m.limit) == m.limit && !m.mu.Held()\n" + inc, ""},
		{meter + slashes + "schedtest:ensures m.n > 0\nfunc (m *meter) inc() {\n\tm.mu.Lock()\n\tdefer func() { m.mu.Unlock() }()\n\tm.n++\n}\n", "ensures reads m.n after inc unlocks at"},
		{meter + slashes + "schedtest:ensures m.n > 0\nfunc (m *meter) inc() {\n\tm.n++\n\tgo func() { m.mu.Lock(); m.mu.Unlock() }()\n}\n", ""},
		// An embedded pointer leads to memory that another lock may guard,
		// whether or not the selector names it. The pointer is a field too.
		{far + slashes + "schedtest:ensures d.sales > 0\n" + farSell, ""},
		{far + slashes + "schedtest:ensures d.ledgered.sales > 0\n" + farSell, ""},
		{far + slashes + "schedtest:ensures d.locked.n > 0\n" + farSell, "ensures reads d.locked.n after sell"},
		{far + slashes + "schedtest:ensures d.n > 0\n" + farSell, "ensures reads d.n after sell"},
		{far + slashes + "schedtest:ensures d.sales > 0\n" + farSwap, "ensures reads d.sales after swap"},
		{far + slashes + "schedtest:ensures d.ledgered.sales > 0\n" + farSwap, "ensures reads d.ledgered after swap"},
		// Only a method that can release a lock counts, whatever its name.
		{meter + "type page struct{}\nfunc (page) Unlock(id int) {}\n" + slashes + "schedtest:ensures m.n > 0\nfunc (m *meter) inc() {\n\tm.n++\n\tpage{}.Unlock(1)\n}\n", ""},
		{meter + slashes + "schedtest:ensures m.n > 0\nfunc (m *meter) inc(l *turnstile) {\n\tl.Lock()\n\tm.n++\n\tl.Unlock()\n}\n", "ensures reads m.n after inc unlocks at"},
		// Only the outer struct has a mutex.
		{shop + slashes + "schedtest:ensures s.till.coins > 0\n" + sell, "ensures reads s.till.coins after sell"},
		{shop + slashes + "schedtest:ensures s.shelf[0].left >= 0\n" + sell, "ensures reads s.shelf[0].left after sell"},
		{shop + slashes + "schedtest:ensures s.sales >= 0\n" + sell, "ensures reads s.sales after sell"},
		{shop + slashes + "schedtest:ensures s.till == (till{})\n" + sell, "ensures reads s.till after sell"},
		{shop + slashes + "schedtest:ensures s.till.rate >= 0 && s.shelf[s.till.rate].price >= 0\n" + sell, ""},
		// Each method of a generic type sees its own copy of the fields.
		{"type cell[T comparable] struct {\n\tmu sync.Mutex\n\tv T\n}\nfunc (c *cell[T]) set(v T) {\n\tc.v = v\n}\n" +
			slashes + "schedtest:ensures c.v == c.v\nfunc (c *cell[U]) get() {\n\tc.mu.Lock()\n\tc.mu.Unlock()\n}\n", "ensures reads c.v after get"},
		{meter + slashes + "schedtest:ensures m.missing\n" + inc, "m.missing undefined"},
	}
}

//schedtest:invariant t.a == t.b
type twins struct {
	mu   sync.Mutex
	a, b int
}

func (p *twins) bump(a *schedtest.Actor) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.a++
	a.Step("between")
	p.b++
}

type twinsPointer struct {
	*twins
	n int
}

type twinsValue struct{ twins }

// TestInvariantEmbedded checks an embedded value at rest, and not the
// struct around it. TestTypeCheckCount counts the checks.
func TestInvariantEmbedded(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		p := &twinsPointer{twins: &twins{}}
		s.Go("a", func(a *schedtest.Actor) { p.bump(a) })
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		p := &twinsPointer{}
		s.Go("a", func(*schedtest.Actor) { p.n++ })
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		p := &twinsValue{}
		s.Go("a", func(a *schedtest.Actor) { p.bump(a) })
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		p := &twinsPointer{twins: &twins{}}
		s.Go("a", func(*schedtest.Actor) { p.a++ })
	}, "twins invariant t.a == t.b, for ")
}

// TestInvariantAccess checks that a step under a held lock depends on the
// release of that lock, which decides whether the step's check runs.
func TestInvariantAccess(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var p twins
		s.Go("holder", func(a *schedtest.Actor) {
			p.mu.Lock()
			a.Step("held")
			p.mu.Unlock()
		})
		s.Go("writer", func(a *schedtest.Actor) {
			a.Step("write")
			p.a = 1
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	state := m.Initial
	for _, actor := range []int{0, 0, 1} {
		state = m.Resume(state, schedtest.Choice{Actor: actor})
	}
	release, write := m.Access(state, 0), m.Access(state, 1)
	if release.Write&write.Read == 0 {
		t.Fatalf("release %+v and write %+v are independent", release, write)
	}
}

// TestAssertUnreachable checks which statements control never gets past.
func TestAssertUnreachable(t *testing.T) {
	checkLoad(t, assertUnreachableCases())
}

func assertUnreachableCases() []loadCase {
	const (
		slashes = "//"
		assert  = "\n" + slashes + "schedtest:assert v > 0\n}\n"
		never   = "control does not get past the statement at"
	)
	return []loadCase{
		{"func f(v int) {\npanic(1)" + assert, never},
		{"func f(v int) {\nreturn\nv++" + assert, "after return never runs"},
		{"func f(v int) {\nfor {\nv++\n}" + assert, never},
		{"func f(v int) {\nfor {\nif v > 1 {\nbreak\n}\n}" + assert, ""},
		{"func f(v int) {\nfor {\nswitch v {\ncase 1:\nbreak\n}\n}" + assert, never},
		{"func f(v int) {\nL:\nfor {\nswitch v {\ncase 1:\nbreak L\n}\n}" + assert, ""},
		{"func f(v int) {\nif v > 1 {\nreturn\n} else {\npanic(1)\n}" + assert, never},
		{"func f(v int) {\nif v > 1 {\nreturn\n}" + assert, ""},
		{"func f(v int) {\nswitch v {\ncase 1:\nreturn\ndefault:\npanic(1)\n}" + assert, never},
		{"func f(v int) {\nswitch v {\ncase 1:\nreturn\n}" + assert, ""},
		{"func f(v int) {\nselect {}" + assert, never},
		{"func f(v int) {\nfor {\n}\nif v > 1 {" + assert + "}\n", never},
		{"func f(v int) {\nif v > 1 {\ngoto L\n}\nreturn\nL:\nv++" + assert, ""},
		{"func f(v int, panic func(int)) {\npanic(1)" + assert, ""},
		// A jump to a label comes back after the statement before it, also
		// for an assert inside the labeled statement.
		{"func f(v int) {\nif v > 1 {\ngoto L\n}\nreturn\nL:\nfor range v {\nv++" + assert + "}\n", ""},
		{"func f(v int) {\nif v > 1 {\ngoto L\n}\nreturn\nL:\nfor range v {\nif v > 2 {\nreturn\n}\nv++" + assert + "}\n", ""},
		{"func f(v int) {\nif v > 1 {\ngoto L\n}\nreturn\nL:\nfor {\nreturn" + assert + "}\n", "after return never runs"},
		{"func f(v int) {\nL:\nfor {\nfor range v {\nif v > 1 {\nbreak L\n}\n}\n}" + assert, ""},
		{"func f(v int) {\nL:\nfor {\nfor {\nif v > 1 {\ncontinue L\n}\n}" + assert + "}\n", never},
		{"func f(v int) {\nL:\nv++\ngoto L" + assert, "after goto never runs"},
		{"func f(v int) {\nswitch v {\ncase 1:\nv++\nfallthrough\ndefault:\nreturn\n}" + assert, never},
		{"func f(v int) {\nswitch v {\ncase 1:\nfallthrough\ncase 2:\nv++" + assert + "}\n", ""},
		{"func f(v int, c chan int) {\nselect {\ncase <-c:\nreturn\ncase c <- 1:\npanic(1)\n}" + assert, never},
		{"func f(v int, c chan int) {\nselect {\ncase <-c:\nbreak\ncase c <- 1:\nreturn\n}" + assert, ""},
		{"func f(v int) {\nfunc() {\nreturn\n}()" + assert, ""},
		{"func f(v int) {\nreturn\n_ = func() {\nv++" + assert + "}\n", ""},
	}
}

type inbox struct {
	sync.Mutex
	cond *sync.Cond
	n    int
}

// add counts items one critical section at a time.
func (b *inbox) add(items int) {
	for range items {
		b.Lock()
		if b.n > 9 {
			b.Unlock()
			continue
		}
		//schedtest:snapshot before = b.n
		b.n++
		//schedtest:assert b.n == before+1
		b.cond.Signal()
		b.Unlock()
	}
}

// take waits for an item. Another actor changes n while it waits.
func (b *inbox) take() {
	b.Lock()
	defer b.Unlock()
	for b.n == 0 {
		b.cond.Wait()
	}
	//schedtest:snapshot before = b.n
	b.n--
	//schedtest:assert b.n == before-1
}

// addTwice claims to add one item.
func (b *inbox) addTwice() {
	b.Lock()
	defer b.Unlock()
	//schedtest:snapshot before = b.n
	b.n += 2
	//schedtest:assert b.n == before+1
	b.cond.Signal()
}

// takeTwice claims to take one item.
func (b *inbox) takeTwice() {
	b.Lock()
	defer b.Unlock()
	for b.n == 0 {
		b.cond.Wait()
	}
	//schedtest:snapshot before = b.n
	b.n -= 2
	//schedtest:assert b.n == before-1
}

// TestSnapshotLocks takes snapshots after a Wait, past an early exit and under an
// embedded mutex.
func TestSnapshotLocks(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		var b inbox
		b.cond = sync.NewCond(&b.Mutex)
		s.Go("take", func(*schedtest.Actor) { b.take() })
		s.Go("add", func(*schedtest.Actor) { b.add(2) })
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		var b inbox
		b.cond = sync.NewCond(&b.Mutex)
		s.Go("take", func(*schedtest.Actor) { b.take() })
		s.Go("add", func(*schedtest.Actor) { b.addTwice() })
	}, "inbox.addTwice assert b.n == before+1")
	checkRun(t, func(s *schedtest.Scenario) {
		var b inbox
		b.cond = sync.NewCond(&b.Mutex)
		s.Go("take", func(*schedtest.Actor) { b.takeTwice() })
		s.Go("add", func(*schedtest.Actor) { b.add(2) })
	}, "inbox.takeTwice assert b.n == before-1")
}

type ring struct {
	mu    sync.Mutex
	rw    sync.RWMutex
	once  sync.Once
	ch    chan int
	items []int
	seen  int
}

func (r *ring) size() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rw.RLock()
	defer r.rw.RUnlock()
	return len(r.items)
}

// sorted allocates and writes its own copy.
func (r *ring) sorted() bool {
	items := make([]int, len(r.items))
	copy(items, r.items)
	for i := range items {
		items[i]++
	}
	return len(items) == r.size()
}

func (r *ring) count() bool { r.seen++; return true }

func (r *ring) notify() bool { r.ch <- 1; return true }

func (r *ring) background() bool { go r.size(); return true }

func (r *ring) prepare() bool { r.once.Do(func() {}); return true }

func (r *ring) first() int { return r.items[0] }

//schedtest:requires r.first() > 0
func (r *ring) checkedFirst() int { return r.first() }

// push has contracts that call helpers with locks, while it holds one of
// them itself.
//
//schedtest:requires r.size() < 9 && r.sorted()
func (r *ring) push(v int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	//schedtest:snapshot before = r.size()
	r.items = append(r.items, v)
	//schedtest:assert r.size() == before+1 && r.mu.Held()
}

// drop claims to push. Its helpers have to see the change.
//
//schedtest:requires r.size() == 1 && r.sorted()
func (r *ring) drop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	//schedtest:snapshot before = r.size()
	r.items = r.items[1:]
	//schedtest:assert r.size() == before+1 && r.mu.Held()
}

//schedtest:requires r.count()
func (r *ring) counted() {}

//schedtest:ensures r.count()
func (r *ring) countedAfter() {}

func (r *ring) countedInside() {
	r.size()
	//schedtest:snapshot counted = r.count()
	//schedtest:assert counted
}

//schedtest:requires r.notify()
func (r *ring) notified() {}

//schedtest:requires r.background()
func (r *ring) spawned() {}

//schedtest:requires r.nothing()
func (r *ring) spawnedNil() {}

func (r *ring) nothing() bool {
	new(sync.WaitGroup).Go(nil)
	return true
}

//schedtest:requires r.prepare()
func (r *ring) prepared() {}

// nested calls a function whose own contract fails. Only the contract of
// nested counts.
//
//schedtest:requires r.nestedOK()
func (r *ring) nested() {}

func (r *ring) nestedOK() bool { clampPositive(0); return true }

//schedtest:requires v > 0
//schedtest:ensures v > 0
func clampPositive(v int) {}

// TestContractReadOnly checks that contract code cannot change the
// program, wait, or make it recover from a panic in the contract.
func TestContractReadOnly(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		r := &ring{}
		s.Go("a", func(*schedtest.Actor) { r.push(1) })
		s.Go("b", func(*schedtest.Actor) { r.push(2) })
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		r := &ring{items: []int{3}}
		s.Go("a", func(*schedtest.Actor) { r.drop() })
	}, "ring.drop assert r.size() == before+1")
	checkRun(t, func(s *schedtest.Scenario) {
		r := &ring{}
		s.Go("a", func(*schedtest.Actor) { r.drop() })
	}, "ring.drop requires r.size() == 1")
	checkRun(t, func(s *schedtest.Scenario) {
		r := &ring{}
		s.Go("a", func(*schedtest.Actor) { r.nested() })
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		r := &ring{}
		s.Go("a", func(*schedtest.Actor) { r.counted() })
	}, "contract changed shared state")
	checkRun(t, func(s *schedtest.Scenario) {
		r := &ring{}
		s.Go("a", func(*schedtest.Actor) { r.countedAfter() })
	}, "contract changed shared state")
	checkRun(t, func(s *schedtest.Scenario) {
		r := &ring{}
		s.Go("a", func(*schedtest.Actor) { r.countedInside() })
	}, "contract changed shared state")
	checkRun(t, func(s *schedtest.Scenario) {
		r := &ring{ch: make(chan int, 1)}
		s.Go("a", func(*schedtest.Actor) { r.notified() })
	}, "scheduling point in contract: channel")
	checkRun(t, func(s *schedtest.Scenario) {
		r := &ring{}
		s.Go("a", func(*schedtest.Actor) { r.spawned() })
	}, "go in contract")
	checkRun(t, func(s *schedtest.Scenario) {
		r := &ring{}
		s.Go("a", func(*schedtest.Actor) { r.spawnedNil() })
	}, "go in contract")
	checkRun(t, func(s *schedtest.Scenario) {
		r := &ring{}
		s.Go("a", func(*schedtest.Actor) { r.prepared() })
	}, "scheduling point in contract: Once.Do")
	checkRun(t, func(s *schedtest.Scenario) {
		r := &ring{}
		s.Go("a", func(*schedtest.Actor) {
			defer func() { _ = recover() }()
			r.checkedFirst()
		})
	}, "index out of range")
}

// nilLocks holds only nil pointers to operate on.
type nilLocks struct {
	mu   *sync.Mutex
	rw   *sync.RWMutex
	wg   *sync.WaitGroup
	once *sync.Once
	cond *sync.Cond
}

// use calls one operation.
func (l *nilLocks) use(op int) bool {
	switch op {
	case 0:
		l.mu.Lock()
	case 1:
		l.mu.Unlock()
	case 2:
		l.mu.TryLock()
	case 3:
		l.rw.Lock()
	case 4:
		l.rw.Unlock()
	case 5:
		l.rw.TryLock()
	case 6:
		l.rw.RLock()
	case 7:
		l.rw.RUnlock()
	case 8:
		l.rw.TryRLock()
	case 9:
		l.wg.Done()
	case 10:
		l.once.Do(func() {})
	case 11:
		defer l.mu.Unlock()
	case 12:
		defer l.rw.Unlock()
	case 13:
		defer l.rw.RUnlock()
	}
	return true
}

// ask calls one lock state method.
func (l *nilLocks) ask(op int) {
	switch op {
	case 14:
		//schedtest:assert !l.mu.Held()
	case 15:
		//schedtest:assert !l.mu.Locked()
	case 16:
		//schedtest:assert !l.rw.Held()
	case 17:
		//schedtest:assert !l.rw.RHeld()
	case 18:
		//schedtest:assert l.rw.Readers() == 0
	case 19:
		//schedtest:assert l.wg.Count() == 0
	case 20:
		//schedtest:assert !l.once.Done()
	case 21:
		//schedtest:assert l.cond.Waiters() == 0
	}
}

//schedtest:requires l.use(op)
func (l *nilLocks) used(op int) {}

// TestContractNil uses nil pointers to locks in contracts. Lock and Unlock
// do nothing there, but Go would still panic.
func TestContractNil(t *testing.T) {
	const ops = 22
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		l := &nilLocks{}
		s.Go("a", func(a *schedtest.Actor) {
			op := a.Choose("case", ops)
			l.used(op)
			l.ask(op)
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	for op := range ops {
		if err := runCase(t, m, map[string]int{"case": op}, ops); err == nil || !strings.Contains(err.Error(), "nil pointer dereference") {
			t.Errorf("operation %d: %v", op, err)
		}
	}
}

// TestContractSharedMemory checks that contract reads are not steps of
// their own, so a contract sees one moment even when the program races.
func TestContractSharedMemory(t *testing.T) {
	m, err := schedtest.ModelConfig{SharedMemory: true}.Compile(func(s *schedtest.Scenario) {
		var c tally
		s.Go("a", func(*schedtest.Actor) { c.same() })
		s.Go("b", func(*schedtest.Actor) { c.n++ })
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err != nil {
		t.Fatal(err)
	}
}

//schedtest:requires t.n == t.n
func (t *tally) same() {}

type parking struct {
	mu   *sync.Mutex
	cond *sync.Cond
	open bool
}

// enter waits for release.
func (p *parking) enter() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for !p.open {
		p.cond.Wait()
	}
}

// release opens the gate and expects want actors to wait at it.
//
//schedtest:requires p.cond.Waiters() == want
//schedtest:ensures p.cond.Waiters() == 0
func (p *parking) release(want int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.open = true
	p.cond.Broadcast()
}

// TestWaiters counts actors parked in Wait.
func TestWaiters(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		mu := new(sync.Mutex)
		p := &parking{mu: mu, cond: sync.NewCond(mu)}
		s.Go("a", func(*schedtest.Actor) { p.enter() })
		s.Go("b", func(*schedtest.Actor) { p.enter() })
		s.Go("release", func(a *schedtest.Actor) { p.release(s.Waiters(p.cond)) })
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		mu := new(sync.Mutex)
		p := &parking{mu: mu, cond: sync.NewCond(mu)}
		s.Go("a", func(*schedtest.Actor) { p.enter() })
		s.Go("release", func(*schedtest.Actor) { p.release(0) })
	}, "parking.release requires p.cond.Waiters() == want, called from")
}

type pile[T any] struct {
	mu    sync.Mutex
	items []T
}

//schedtest:ensures ok || p.capacity() == 0
func (p *pile[T]) add(v T) (ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	//schedtest:snapshot before = len(p.items)
	p.items = append(p.items, v)
	//schedtest:assert len(p.items) == before+1 && p.mu.Held()
	return true
}

func (p *pile[T]) capacity() int { return 4 }

//schedtest:requires n >= 0
//schedtest:ensures len(out) == n && n == old(n)
func repeat[T any](v T, n int) (out []T) {
	for range n % 3 {
		out = append(out, v)
	}
	return out
}

// TestContractGeneric checks contracts on a generic function and on a
// method of a generic type.
func TestContractGeneric(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		var numbers pile[int]
		var names pile[string]
		s.Go("a", func(*schedtest.Actor) { numbers.add(1); names.add("a") })
		s.Go("b", func(*schedtest.Actor) { numbers.add(2); repeat("b", 2) })
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { repeat("a", 3) })
	}, "repeat ensures len(out) == n && n == old(n)")
	checkRun(t, func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { repeat(1, -1) })
	}, "repeat requires n >= 0, called from contract_test.go")
}

// TestContractKinds names the kind of contract that failed.
func TestContractKinds(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { repeat(1, -1) })
	}, ": requires failed at contract_test.go:")
	checkRun(t, func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { clamp(-1) })
	}, ": ensures failed at contract_test.go:48: clamp ensures v >= 0")
	checkRun(t, func(s *schedtest.Scenario) {
		q := &boundedQueue{}
		s.Go("a", func(*schedtest.Actor) { q.take() })
	}, ": assert failed at contract_test.go:")
	checkRun(t, func(s *schedtest.Scenario) {
		var p twins
		s.Go("a", func(*schedtest.Actor) { p.a++ })
	}, ": invariant failed at contract_test.go:")
	checkRun(t, func(s *schedtest.Scenario) {
		a, b := &account{id: 1}, &account{id: 2}
		s.Go("a", func(*schedtest.Actor) { moveUnordered(b, a, 1) })
	}, ": lock order failed at lockorder_test.go:46: took modeltest.account.mu")
}

func (q *boundedQueue) firstKept() bool {
	//schedtest:snapshot first = q.items[0]
	//schedtest:assert len(q.items) == 0 || q.items[0] == first
	return true
}

//schedtest:requires q.firstKept()
func (q *boundedQueue) keep() {}

// TestSnapshotNested leaves out the assert and the snapshot of a function that
// a contract calls.
func TestSnapshotNested(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { new(boundedQueue).keep() })
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { new(boundedQueue).firstKept() })
	}, "index out of range [0] with length 0")
}

// runCase runs the only actor of m to its end or its first failure. picks
// gives the variant of each named choice, and count the number of variants
// the choice "case" must have.
func runCase(t *testing.T, m schedtest.Compiled, picks map[string]int, count int) error {
	t.Helper()
	state := m.Initial
	for m.Check(state) == nil {
		label, n := m.Offer(state, 0)
		if n == 0 {
			break
		}
		if label == "case" && n != count {
			t.Fatalf("%d cases, %d names", n, count)
		}
		state = m.Resume(state, schedtest.Choice{Label: label, Variant: picks[label]})
	}
	return m.Check(state)
}

//schedtest:ensures old(1) << 64 == 0
func constantShift() {}

//schedtest:ensures old(0.1) + 0.2 == 0.3 && old(len(x)) == old(len(y)) && old(n) == n
func constantFraction(x [2]int, n int) (y [2]int) { return x }

func TestOldConstantPrecision(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("exact", func(*schedtest.Actor) { constantFraction([2]int{}, 2) })
	}, schedtest.Options{})
}

func TestOldConstantShift(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("shift", func(*schedtest.Actor) { constantShift() })
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "constantShift ensures") {
		t.Fatalf("want failure of the constant shift, got %v", err)
	}
}

type sourceEdit struct{ before, after, want string }
type loadCase struct{ code, want string }
