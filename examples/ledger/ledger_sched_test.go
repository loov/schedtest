package ledger

import (
	"fmt"
	"testing"

	"github.com/loov/schedtest"
)

//go:generate go run ../../cmd/schedgen

//schedtest:atomic Ledger.deposit

// Deposit credits a chosen account and issues a receipt after the next
// scheduling point.
//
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

// TestLedger checks that two deposits reach every account split with matching
// audits and receipts.
func TestLedger(t *testing.T) {
	m := newPayments()
	reached := [3]bool{}
	m.Check = func(s paymentsState) error {
		l := s.World
		if l.Paid == 2 {
			if l.Accounts[0].Balance+l.Accounts[1].Balance != 2 || l.Accounts[0].Audited+l.Accounts[1].Audited != 2 {
				return schedtest.Violation(fmt.Sprintf("unbalanced ledger: %+v", l))
			}
			reached[l.Accounts[0].Balance] = true
		}
		return nil
	}
	full := m.Test(t, schedtest.Options{Verify: true})
	if st := m.Replay(t, schedtest.Options{Exact: true}); st.States != full.States || !st.Complete {
		t.Fatal(st, full)
	}
	if reached != [3]bool{true, true, true} {
		t.Fatal(reached)
	}
}
