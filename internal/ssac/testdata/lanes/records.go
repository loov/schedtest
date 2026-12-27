package lanes

import st "github.com/loov/schedtest"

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
			for range 2 {
				rows[i].count.value++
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
