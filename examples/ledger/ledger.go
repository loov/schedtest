// Package ledger deposits into accounts and issues a receipt once the
// deposit is on the books. The default scheduler treats the deposit as
// one step. SharedMemory can interleave the balance and audit updates.
// The receipt follows an explicit scheduling point.
package ledger

// Amount represents a deposit or balance in whole units.
type Amount int64

// Account records a balance and counts every deposit attempt.
type Account struct {
	Balance Amount
	// Audited counts deposit attempts, accepted or rejected, for the
	// audit log.
	Audited int
}

// Ledger tracks two account balances and the number of receipts issued.
type Ledger struct {
	Accounts [2]Account
	// Paid counts receipts issued.
	Paid Amount
}

// deposit adds amount to account i and returns the new balance. It
// rejects amounts that are not positive.
func (l *Ledger) deposit(i int, amount Amount) (Amount, bool) {
	a := &l.Accounts[i]
	defer func() { a.Audited++ }()
	if amount <= 0 {
		return a.Balance, false
	}
	a.Balance += amount
	return a.Balance, true
}
