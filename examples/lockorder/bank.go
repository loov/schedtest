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
//schedtest:lockorder Account.mu by id

// Bank holds the accounts and counts completed transfers.
type Bank struct {
	mu        sync.Mutex
	accounts  []*Account
	transfers int
}

// Account holds a balance. Do not copy an account after opening it.
type Account struct {
	bank    *Bank
	id      int
	mu      sync.Mutex
	balance int
}

// Open adds an account with an opening balance. Accounts must be opened
// in increasing ID order.
func (b *Bank) Open(id, balance int) *Account {
	a := &Account{bank: b, id: id, balance: balance}
	b.mu.Lock()
	defer b.mu.Unlock()
	if n := len(b.accounts); n > 0 && b.accounts[n-1].id >= id {
		panic("account IDs must increase")
	}
	b.accounts = append(b.accounts, a)
	return a
}

// Transfer moves amount between two accounts opened by b. It records the transfer
// after releasing the account locks. A transfer to the same account
// does nothing and does not count as a transfer.
func (b *Bank) Transfer(from, to *Account, amount int) {
	if from.bank != b || to.bank != b {
		panic("account belongs to another bank")
	}
	if from == to {
		return
	}
	if from.id == to.id {
		panic("account was copied")
	}
	first, second := from, to
	if second.id < first.id {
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

// Total sums the balances as they stood when it acquired the last
// account lock. It releases each lock after reading that balance.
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
