package ledger

import (
	"github.com/loov/schedtest"
	"testing"
)

func TestLedger(t *testing.T) {
	m := NewPayments()
	reached := [3]bool{}
	m.Check = func(s PaymentsState) error {
		l := s.World
		if l.Paid == 2 {
			if l.Accounts[0].Balance+l.Accounts[1].Balance != 2 || l.Accounts[0].Calls+l.Accounts[1].Calls != 2 {
				t.Fatal(s)
			}
			reached[l.Accounts[0].Balance] = true
		}
		return nil
	}
	schedtest.Test(t, m, schedtest.VerifyReductions())
	schedtest.Test(t, m, schedtest.Replay, schedtest.Exact)
	if reached != [3]bool{true, true, true} {
		t.Fatal(reached)
	}
}
