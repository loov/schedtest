package amount

import "github.com/loov/schedtest"

type amount int8
type account struct{ balance amount }

func (a *account) credit(x amount) (amount, bool) {
	a.balance += x
	return a.balance, x > 0
}

func Credits(s *schedtest.Scenario) {
	var a account
	s.Go("credit", func(actor *schedtest.Actor) {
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

func Select(s *schedtest.Scenario) {
	var o orders
	s.Go("first", func(a *schedtest.Actor) {
		i := a.Choose("row", 2)
		row := &o.items[i]
		o.add(i, 1)
		a.Step("pause")
		if row.balance <= 0 {
			a.Fatal("lost credit")
		}
	})
	s.Go("second", func(*schedtest.Actor) { o.items[0].balance++ })
	s.Invariant(func() bool { return o.items[0].balance+o.items[1].balance <= 2 })
}

func NonScalar(s *schedtest.Scenario) {
	var data struct{ items [2]struct{ b [2]int } }
	s.Go("select", func(a *schedtest.Actor) { data.items[a.Choose("row", 2)].b[0]++ })
}

func CompareRows(s *schedtest.Scenario) {
	var o orders
	s.Go("select", func(a *schedtest.Actor) {
		if &o.items[a.Choose("row", 2)] == &o.items[0] {
			a.Fatal("same")
		}
	})
}

type order struct {
	cost     amount
	attempts int
}
type book struct{ orders [2]order }

func (b *book) charge(i int, x amount) (amount, bool) {
	row := &b.orders[i]
	defer func() { row.attempts++ }()
	if x <= 0 {
		return row.cost, false
	}
	row.cost += x
	return row.cost, true
}

func Charges(s *schedtest.Scenario) {
	var b book
	s.Go("pay", func(a *schedtest.Actor) {
		i := a.Choose("which", 2)
		old, ok := b.charge(i, -1)
		if ok || old != 0 || b.orders[i].attempts != 1 {
			a.Fatal("missing failed attempt")
		}
		n, ok := b.charge(i, 2)
		if !ok || n != 2 || b.orders[i].attempts != 2 || b.orders[1-i].attempts != 0 {
			a.Fatal("wrong audit")
		}
	})
}

func (b *book) move(i int) int {
	row := &b.orders[i]
	defer func() { row.attempts++ }()
	row = &b.orders[1-i]
	return row.attempts
}

func Moving(s *schedtest.Scenario) {
	var b book
	s.Go("move", func(a *schedtest.Actor) { b.move(a.Choose("which", 2)) })
}

func (b *book) abort(i int) int {
	row := &b.orders[i]
	defer func() { row.attempts++ }()
	if i == 0 {
		panic("failed")
	}
	return row.attempts
}

func Aborted(s *schedtest.Scenario) {
	var b book
	s.Go("abort", func(a *schedtest.Actor) { b.abort(a.Choose("which", 2)) })
}
