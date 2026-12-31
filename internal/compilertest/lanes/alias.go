package lanes

import "github.com/loov/schedtest"

func element[T any, I ~int](slots []T, id I) *T { return &slots[id] }

func IndirectIndex(s *schedtest.Scenario) { register(s, indirectIndex) }

func indirectIndex(i worker, slots []int) int {
	id := &i
	p := element(slots, *id)
	*p++
	return *p
}

func CopiedSlot(s *schedtest.Scenario) { register(s, copiedSlot) }

func copiedSlot(i worker, slots []int) int {
	x := struct {
		id  worker
		own *int
	}{i, &slots[i]}
	y := x
	*y.own++
	return slots[y.id]
}

func ChangedIndex(s *schedtest.Scenario) {
	register(s, func(i worker, slots []int) int {
		id := &i
		*id = 0
		return *element(slots, *id)
	})
}

func ChangedField(s *schedtest.Scenario) {
	register(s, func(i worker, slots []int) int {
		x := struct{ id worker }{i}
		p := &x.id
		*p = 0
		return slots[x.id]
	})
}

func ExposedField(s *schedtest.Scenario) {
	register(s, func(i worker, slots []int) int {
		x := struct{ id worker }{i}
		y := x
		return slots[i] + int(y.id)
	})
}

func EscapingField(s *schedtest.Scenario) {
	register(s, func(i worker, slots []int) int {
		x := struct{ own *int }{&slots[i]}
		return read(x.own)
	})
}

func firstElement(slots []int, i worker) *int { return &slots[0] }

func WrongElement(s *schedtest.Scenario) {
	register(s, func(i worker, slots []int) int {
		return *firstElement(slots, i)
	})
}

func changeElement(slots []int, i worker) *int {
	slots[i]++
	return &slots[i]
}

func SideEffect(s *schedtest.Scenario) {
	register(s, func(i worker, slots []int) int {
		return *changeElement(slots, i)
	})
}

func LoopIndex(s *schedtest.Scenario) {
	register(s, func(i worker, slots []int) int {
		p := &i
		for range 2 {
			*p = 0
		}
		return slots[*p]
	})
}

func ClosedIndex(s *schedtest.Scenario) {
	register(s, func(i worker, slots []int) int {
		p := &i
		change := func() { *p = 0 }
		change()
		return slots[*p]
	})
}

// A later store cannot certify the earlier access through p.
func BeforeIndex(s *schedtest.Scenario) {
	register(s, func(i worker, slots []int) int {
		var id worker
		p := &id
		v := slots[*p]
		*p = i
		return v + slots[*p]
	})
}

func AfterCopy(s *schedtest.Scenario) {
	register(s, func(i worker, slots []int) int {
		x := struct{ id worker }{i}
		y := x
		y.id = 0
		return slots[y.id]
	})
}
