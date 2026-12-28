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
