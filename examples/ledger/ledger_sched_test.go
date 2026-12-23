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
	terminal := m.Terminal
	m.Terminal = func(s paymentsState) error {
		if terminal != nil {
			if err := terminal(s); err != nil {
				return err
			}
		}
		l := s.World
		a, b := l.Accounts[0], l.Accounts[1]
		if l.Paid != 2 || a.Balance < 0 || a.Balance > 2 || b.Balance != 2-a.Balance ||
			a.Audited != int(a.Balance) || b.Audited != int(b.Balance) {
			return schedtest.Violation(fmt.Sprintf("unbalanced ledger: %+v", l))
		}
		reached[a.Balance] = true
		return nil
	}
	full := m.Test(t, schedtest.Options{Verify: true})
	if reached != [3]bool{true, true, true} {
		t.Fatal("search", reached)
	}
	reached = [3]bool{}
	if st := m.Replay(t, schedtest.Options{Exact: true}); st.States != full.States || !st.Complete {
		t.Fatal(st, full)
	}
	if reached != [3]bool{true, true, true} {
		t.Fatal("replay", reached)
	}
}
