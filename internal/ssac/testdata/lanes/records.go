package lanes

import (
	"sync"

	st "github.com/loov/schedtest"
)

type cell[T any] struct{ value T }
type item struct {
	count  cell[int]
	marked bool
}
type recordAlias = item

func Records(s *st.Scenario) {
	rows := make([]recordAlias, 2)
	for id := range worker(2) {
		s.Go("worker", func(a *st.Actor) {
			p := &rows[id].count.value
			*p = a.Choose("value", 2)
			rows[id].marked = a.Choose("mark", 2) == 1
			a.Step("apply")
			if rows[id].marked {
				*p++
			}
		})
	}
	st.Lanes(s, 0, rows)
}

func InitialFields(s *st.Scenario) {
	rows := []item{{count: cell[int]{value: 3}, marked: true}, {count: cell[int]{value: 1}}}
	rows[1].count.value = rows[0].count.value - 1
	added := []int{2, 3}
	var sum int
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) {
			v := rows[i].count.value
			if rows[i].marked {
				v++
			}
			a.Step("add")
			sum += v + added[i]
		})
	}
	s.Invariant(func() bool { return sum == 0 || sum == 5 || sum == 6 || sum == 11 })
	st.Lanes(s, 0, added)
	st.Lanes(s, 0, rows)
}

func InferredFields(s *st.Scenario) {
	rows := make([]item, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) {
			p := &rows[i].count.value
			for range 2 {
				*p++
				a.Step("work")
			}
		})
	}
	st.InferLanes(s, 0, 2)
}

func FieldGroup(s *st.Scenario) {
	rows := make([]struct{ a, b int }, 2)
	s.Group("work", 2, func(a *st.Actor) {
		r := &rows[a.Index()]
		r.a = a.Choose("choose", 2)
		a.Step("use")
		r.b = r.a + 1
	})
	st.Lanes(s, 0, rows)
}

func FieldPointer(s *st.Scenario) {
	rows := make([]item, 2)
	var shared *int
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) { shared = &rows[i].count.value; *shared++ })
	}
	st.Lanes(s, 0, rows)
}

func inc[T ~int](p *T) { *p++ }
func FieldHelper(s *st.Scenario) {
	rows := make([]item, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) { inc(&rows[i].count.value) })
	}
	st.Lanes(s, 0, rows)
}

func FieldObserver(s *st.Scenario) {
	rows := make([]item, 2)
	reader := rows
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) { rows[i].count.value++ })
	}
	s.Invariant(func() bool { return reader[0].count.value == 0 })
	st.Lanes(s, 0, rows)
}

func FieldClosure(s *st.Scenario) {
	rows := make([]item, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) {
			p := &rows[i].count.value
			next := func() { *p++ }
			next()
		})
	}
	st.Lanes(s, 0, rows)
}

func OtherField(s *st.Scenario) {
	rows := make([]item, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) { rows[1-i].count.value++ })
	}
	st.Lanes(s, 0, rows)
}

func PointerRecord(s *st.Scenario) {
	rows := make([]cell[*int], 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) { rows[i].value = nil })
	}
	st.Lanes(s, 0, rows)
}

func WholeRecord(s *st.Scenario) {
	rows := make([]item, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) { tmp := rows[i]; tmp.marked = true; rows[i] = tmp })
	}
	st.Lanes(s, 0, rows)
}

func Undeclared(s *st.Scenario) {
	rows := make([]item, 2)
	s.Go("worker", func(*st.Actor) { rows[0].marked = true })
}

//schedtest:invariant g.n >= 0
type guard struct{ n int }

func CheckedRecord(s *st.Scenario) {
	rows := make([]struct{ inner guard }, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) { rows[i].inner.n-- })
	}
	st.Lanes(s, 0, rows)
}

type localLock = sync.Mutex
type locked struct {
	mu    localLock
	other sync.Mutex
	n     int
}

func PrivateLock(s *st.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) {
			r := &rows[i]
			m := &r.mu
			m.Lock()
			a.Step("held")
			r.n++
			r.mu.Unlock()
		})
	}
	st.Lanes(s, 0, rows)
}

func NestedLocks(s *st.Scenario) {
	rows := make([]locked, 2)
	var shared sync.Mutex
	var total int
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) {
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
	st.InferLanes(s, 0, 2)
}

func WrongUnlock(s *st.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) { rows[i].mu.Lock(); rows[i].other.Unlock() })
	}
	st.Lanes(s, 0, rows)
}

func Relock(s *st.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) { rows[i].mu.Lock(); rows[i].mu.Lock(); rows[i].mu.Unlock() })
	}
	st.Lanes(s, 0, rows)
}

func Unbalanced(s *st.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) {
			for range 2 {
				rows[i].mu.Lock()
			}
		})
	}
	st.Lanes(s, 0, rows)
}

func ConditionalLock(s *st.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) {
			if a.Choose("lock", 2) == 1 {
				rows[i].mu.Lock()
			}
			rows[i].mu.Unlock()
		})
	}
	st.Lanes(s, 0, rows)
}

func LockEscape(s *st.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) {
			lock(&rows[i].mu)
			rows[i].mu.Unlock()
		})
	}
	st.Lanes(s, 0, rows)
}
func lock(mu *sync.Mutex) { mu.Lock() }

func DeferredLock(s *st.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) { rows[i].mu.Lock(); defer rows[i].mu.Unlock() })
	}
	st.Lanes(s, 0, rows)
}

func TryLock(s *st.Scenario) {
	rows := make([]locked, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) {
			if rows[i].mu.TryLock() {
				rows[i].mu.Unlock()
			}
		})
	}
	st.Lanes(s, 0, rows)
}

// LockedCollect uses an uncontended private lock for the pause
// between choosing a contribution and adding it to the shared sum.
func LockedCollect(s *st.Scenario) {
	rows := make([]struct {
		mu   sync.Mutex
		part cell[int]
	}, 4)
	var sum int
	for i := range worker(4) {
		s.Go("worker", func(a *st.Actor) {
			row := &rows[i]
			row.part.value = a.Choose("value", 2)
			row.mu.Lock()
			sum += row.part.value
			row.part.value = 0
			row.mu.Unlock()
		})
	}
	st.Lanes(s, 0, rows)
}
