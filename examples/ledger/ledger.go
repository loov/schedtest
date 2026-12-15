// Package ledger tracks a deposit across two scheduling points.
package ledger

type Amount int64
type Account struct {
	Balance Amount
	Calls   int
}
type Ledger struct {
	Accounts [2]Account
	Paid     Amount
}

func (l *Ledger) deposit(i int, amount Amount) (Amount, bool) {
	a := &l.Accounts[i]
	defer func() { a.Calls++ }()
	if amount <= 0 {
		return a.Balance, false
	}
	a.Balance += amount
	return a.Balance, true
}
