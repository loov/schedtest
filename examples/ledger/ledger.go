// Package ledger deposits into accounts and issues a receipt once the
// deposit is on the books. The deposit runs atomically, but the receipt
// is written after a scheduling point.
package ledger

type Amount int64

type Account struct {
	Balance Amount
	// Audited counts deposit attempts, accepted or rejected, for the
	// audit log.
	Audited int
}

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
