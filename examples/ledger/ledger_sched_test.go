package ledger

import (
	"testing"

	"github.com/loov/schedtest"
)

// Deposit credits a chosen account and issues a receipt after the next
// scheduling point.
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

// Payments checks the deposit and its deferred audit before a receipt
// can be issued. The other actor may deposit again during that interval.
func Payments(s *schedtest.Scenario) {
	var w Ledger
	s.Group("pay", 2, func(a *schedtest.Actor) { Deposit(a, &w) })
	s.Invariant(func() bool {
		left, right := w.Accounts[0].Balance, w.Accounts[1].Balance
		return left >= 0 && right >= 0 && w.Paid <= left+right && left+right <= 2 &&
			int(left) == w.Accounts[0].Audited && int(right) == w.Accounts[1].Audited
	})
	s.Predicate("paid", func() bool { return w.Paid == 2 })
	s.Predicate("left", func() bool { return w.Accounts[0].Balance == 2 })
	s.Predicate("right", func() bool { return w.Accounts[1].Balance == 2 })
}

// TestLedger checks that copied and reversible searches both find
// all three account splits with matching audits and receipts.
func TestLedger(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Payments)
		if err != nil {
			t.Fatal(err)
		}
		paid, ok := schedtest.LookupPredicate(m, "paid")
		left, l := schedtest.LookupPredicate(m, "left")
		right, r := schedtest.LookupPredicate(m, "right")
		if !ok || !l || !r {
			t.Fatal("missing account predicate")
		}
		var seen [3]bool
		terminal := m.Terminal
		m.Terminal = func(s schedtest.ModelState) error {
			if terminal != nil {
				if err := terminal(s); err != nil {
					return err
				}
			}

			if !paid(s) {
				return schedtest.Violation("missing receipt")
			}
			switch {
			case left(s):
				seen[2] = true
			case right(s):
				seen[0] = true
			default:
				seen[1] = true
			}
			return nil
		}
		var full schedtest.Stats
		for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}} {
			seen = [3]bool{}
			got := m.Search(t, opts)
			if !got.Complete || seen != [3]bool{true, true, true} || opts.Compact && got != full {
				t.Fatal(got, seen)
			}
			full = got
		}
	})
}

func Declined(s *schedtest.Scenario) {
	var w Ledger
	s.Go("decline", func(a *schedtest.Actor) {
		i := a.Choose("account", 2)
		total, ok := w.deposit(i, -1)
		if ok || total != 0 || w.Accounts[i].Audited != 1 || w.Accounts[1-i].Audited != 0 {
			a.Fatal("wrong audit for rejected deposit")
		}
	})
}

func TestDeclined(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		got := schedtest.Check(t, Declined, schedtest.Options{Compact: true, Audit: true})
		if !got.Complete || got.Runs != 2 {
			t.Fatal(got)
		}
	})
}
