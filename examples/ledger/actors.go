// Package ledger tracks a deposit across two scheduling points.
package ledger

import "github.com/loov/schedtest"

//go:generate go run ../../cmd/schedgen -in actors.go -out frames.go

type Amount int64
type Account struct {
	Balance Amount
	Calls   int
}
type Ledger struct {
	Accounts [2]Account
	Paid     Amount
}

//schedtest:atomic
func (l *Ledger) deposit(i int, amount Amount) (Amount, bool) {
	a := &l.Accounts[i]
	defer func() { a.Calls++ }()
	if amount <= 0 {
		return a.Balance, false
	}
	a.Balance += amount
	return a.Balance, true
}

//schedtest:actor
func Deposit(a *schedtest.Actor, w *Ledger) {
	i := a.Choose("account", 2)
	if i < 0 {
		return
	}
	entry := &w.Accounts[i]
	total, ok := w.deposit(i, 1)
	if !a.Step("record") {
		return
	}
	if ok && entry.Balance >= total {
		w.Paid++
	}
}

//schedtest:scenario Payments Deposit*2
