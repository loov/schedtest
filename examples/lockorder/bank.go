// Package lockorder moves money between accounts that each have their
// own lock, and audits the total under the bank's lock.
package lockorder

import "sync"

// An audit holds the bank lock and then every account lock, so the bank
// lock comes first. Account locks are always taken by increasing ID, so
// two transfers in opposite directions, or a transfer and an audit,
// cannot wait for each other.
//
//schedtest:lockorder Bank.mu < Account.mu
//schedtest:lockorder Account.mu by ID

// Bank holds the accounts and counts completed transfers.
type Bank struct {
	mu        sync.Mutex
	accounts  []*Account
	transfers int
}

// Account holds a balance.
type Account struct {
	ID      int
	mu      sync.Mutex
	balance int
}

// Open adds an account with an opening balance. Accounts must be opened
// in increasing ID order.
func (b *Bank) Open(id, balance int) *Account {
	a := &Account{ID: id, balance: balance}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.accounts = append(b.accounts, a)
	return a
}

// Transfer moves amount between two accounts. It records the transfer
// after releasing the account locks. A transfer to the same account
// does nothing and does not count as a transfer.
func (b *Bank) Transfer(from, to *Account, amount int) {
	if from == to {
		return
	}
	first, second := from, to
	if second.ID < first.ID {
		first, second = second, first
	}
	first.mu.Lock()
	second.mu.Lock()
	from.balance -= amount
	to.balance += amount
	second.mu.Unlock()
	first.mu.Unlock()

	b.mu.Lock()
	b.transfers++
	b.mu.Unlock()
}

// Total sums the balances. It holds every account lock while it adds,
// so no transfer can move money between two accounts it already read.
func (b *Bank) Total() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, a := range b.accounts {
		a.mu.Lock()
	}
	total := 0
	for _, a := range b.accounts {
		total += a.balance
		a.mu.Unlock()
	}
	return total
}
