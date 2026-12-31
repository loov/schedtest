package lanes

import (
	"sync"

	"github.com/loov/schedtest"
)

type cell[T any] struct{ value T }
type item struct {
	count  cell[int]
	marked bool
}
type recordAlias = item

func Records(s *schedtest.Scenario) {
	rows := make([]recordAlias, 2)
	for id := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			p := &rows[id].count.value
			*p = a.Choose("value", 2)
			rows[id].marked = a.Choose("mark", 2) == 1
			a.Step("apply")
			if rows[id].marked {
				*p++
			}
		})
	}
	s.Lanes(0, rows)
}

func InitialFields(s *schedtest.Scenario) {
	rows := []item{{count: cell[int]{value: 3}, marked: true}, {count: cell[int]{value: 1}}}
	rows[1].count.value = rows[0].count.value - 1
	added := []int{2, 3}
	var sum int
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			v := rows[i].count.value
			if rows[i].marked {
				v++
			}
			a.Step("add")
			sum += v + added[i]
		})
	}
	s.Invariant(func() bool { return sum == 0 || sum == 5 || sum == 6 || sum == 11 })
	s.Lanes(0, added)
	s.Lanes(0, rows)
}

func InferredFields(s *schedtest.Scenario) {
	rows := make([]item, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			p := &rows[i].count.value
			for range 2 {
				*p++
				a.Step("work")
			}
		})
	}
	s.InferLanes(0, 2)
}

func FieldGroup(s *schedtest.Scenario) {
	rows := make([]struct{ a, b int }, 2)
	s.Group("work", 2, func(a *schedtest.Actor) {
		r := &rows[a.Index()]
		r.a = a.Choose("choose", 2)
		a.Step("use")
		r.b = r.a + 1
	})
	s.Lanes(0, rows)
}

func FieldPointer(s *schedtest.Scenario) {
	rows := make([]item, 2)
	var shared *int
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { shared = &rows[i].count.value; *shared++ })
	}
	s.Lanes(0, rows)
}

func inc[T ~int](p *T) { *p++ }
func FieldHelper(s *schedtest.Scenario) {
	rows := make([]item, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { inc(&rows[i].count.value) })
	}
	s.Lanes(0, rows)
}

func FieldObserver(s *schedtest.Scenario) {
	rows := make([]item, 2)
	reader := rows
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { rows[i].count.value++ })
	}
	s.Invariant(func() bool { return reader[0].count.value == 0 })
	s.Lanes(0, rows)
}

func FieldClosure(s *schedtest.Scenario) {
	rows := make([]item, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) {
			p := &rows[i].count.value
			next := func() { *p++ }
			next()
		})
	}
	s.Lanes(0, rows)
}

func OtherField(s *schedtest.Scenario) {
	rows := make([]item, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { rows[1-i].count.value++ })
	}
	s.Lanes(0, rows)
}

func PointerRecord(s *schedtest.Scenario) {
	rows := make([]cell[*int], 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { rows[i].value = nil })
	}
	s.Lanes(0, rows)
}

func WholeRecord(s *schedtest.Scenario) {
	rows := make([]item, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { tmp := rows[i]; tmp.marked = true; rows[i] = tmp })
	}
	s.Lanes(0, rows)
}

func Undeclared(s *schedtest.Scenario) {
	rows := make([]item, 2)
	s.Go("worker", func(*schedtest.Actor) { rows[0].marked = true })
}

//schedtest:invariant g.n >= 0
type guard struct{ n int }

func CheckedRecord(s *schedtest.Scenario) {
	rows := make([]struct{ inner guard }, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { rows[i].inner.n-- })
	}
	s.Lanes(0, rows)
}

type localLock = sync.Mutex
type locked struct {
	mu    localLock
	other sync.Mutex
	n     int
}

func PrivateLock(s *schedtest.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			r := &rows[i]
			m := &r.mu
			m.Lock()
			a.Step("held")
			r.n++
			r.mu.Unlock()
		})
	}
	s.Lanes(0, rows)
}

func NestedLocks(s *schedtest.Scenario) {
	rows := make([]locked, 2)
	var shared sync.Mutex
	var total int
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			rows[i].mu.Lock()
			shared.Lock()
			rows[i].other.Lock()
			rows[i].n++
			total += rows[i].n
			rows[i].other.Unlock()
			shared.Unlock()
			rows[i].mu.Unlock()
		})
	}
	s.Invariant(func() bool { return total <= 2 })
	s.InferLanes(0, 2)
}

func WrongUnlock(s *schedtest.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { rows[i].mu.Lock(); rows[i].other.Unlock() })
	}
	s.Lanes(0, rows)
}

func Relock(s *schedtest.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { rows[i].mu.Lock(); rows[i].mu.Lock(); rows[i].mu.Unlock() })
	}
	s.Lanes(0, rows)
}

func Unbalanced(s *schedtest.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) {
			for range 2 {
				rows[i].mu.Lock()
			}
		})
	}
	s.Lanes(0, rows)
}

func ConditionalLock(s *schedtest.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			if a.Choose("lock", 2) == 1 {
				rows[i].mu.Lock()
			}
			rows[i].mu.Unlock()
		})
	}
	s.Lanes(0, rows)
}

func LockEscape(s *schedtest.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) {
			lock(&rows[i].mu)
			rows[i].mu.Unlock()
		})
	}
	s.Lanes(0, rows)
}
func lock(mu *sync.Mutex) { mu.Lock() }

func DeferredLock(s *schedtest.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { rows[i].mu.Lock(); defer rows[i].mu.Unlock() })
	}
	s.Lanes(0, rows)
}

func TryLock(s *schedtest.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) {
			if rows[i].mu.TryLock() {
				rows[i].mu.Unlock()
			}
		})
	}
	s.Lanes(0, rows)
}

// LockedCollect uses an uncontended private lock for the pause
// between choosing a contribution and adding it to the shared sum.
func LockedCollect(s *schedtest.Scenario) {
	rows := make([]struct {
		mu   sync.Mutex
		part cell[int]
	}, 4)
	var sum int
	for i := range worker(4) {
		s.Go("worker", func(a *schedtest.Actor) {
			row := &rows[i]
			row.part.value = a.Choose("value", 2)
			row.mu.Lock()
			sum += row.part.value
			row.part.value = 0
			row.mu.Unlock()
		})
	}
	s.Lanes(0, rows)
}
