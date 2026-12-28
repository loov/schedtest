package amount

import st "github.com/loov/schedtest"

type amount int8
type account struct{ balance amount }

func (a *account) credit(x amount) (amount, bool) {
	a.balance += x
	return a.balance, x > 0
}

func Credits(s *st.Scenario) {
	var a account
	s.Go("credit", func(actor *st.Actor) {
		n, ok := a.credit(127)
		actor.Step("receipt")
		m, _ := a.credit(2)
		if !ok || n != 127 || int(m) != -127 || int8(m) != -127 {
			actor.Fatal("wrong credit")
		}
	})
}

type orders struct{ items [2]account }

func (o *orders) add(i int, x amount) {
	a := &o.items[i]
	a.balance += x
}

func Select(s *st.Scenario) {
	var o orders
	s.Go("first", func(a *st.Actor) {
		i := a.Choose("row", 2)
		row := &o.items[i]
		o.add(i, 1)
		a.Step("pause")
		if row.balance <= 0 {
			a.Fatal("lost credit")
		}
	})
	s.Go("second", func(*st.Actor) { o.items[0].balance++ })
	s.Invariant(func() bool { return o.items[0].balance+o.items[1].balance <= 2 })
}

func NonScalar(s *st.Scenario) {
	var data struct{ items [2]struct{ b [2]int } }
	s.Go("select", func(a *st.Actor) { data.items[a.Choose("row", 2)].b[0]++ })
}

func CompareRows(s *st.Scenario) {
	var o orders
	s.Go("select", func(a *st.Actor) {
		if &o.items[a.Choose("row", 2)] == &o.items[0] {
			a.Fatal("same")
		}
	})
}
