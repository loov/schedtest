package lockorder

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// TestBank runs two transfers in opposite directions next to an audit.
// Every acquisition follows the declared order.
func TestBank(t *testing.T) {
	schedtest.RunTest(t, func(t *testing.T) {
		schedtest.Check(t, func(s *schedtest.Scenario) {
			var bank Bank
			a, b := bank.Open(1, 100), bank.Open(2, 100)
			s.Go("a to b", func(*schedtest.Actor) { bank.Transfer(a, b, 10) })
			s.Go("b to a", func(*schedtest.Actor) { bank.Transfer(b, a, 20) })
			s.Go("audit", func(act *schedtest.Actor) {
				if total := bank.Total(); total != 200 {
					act.Fatalf("total %d", total)
				}
			})
		}, schedtest.Options{})
	})
}

// transferInArgumentOrder locks the source account first. Two transfers
// in opposite directions can each hold one account and wait for the
// other.
func (b *Bank) transferInArgumentOrder(from, to *Account, amount int) {
	from.mu.Lock()
	to.mu.Lock()
	from.balance -= amount
	to.balance += amount
	to.mu.Unlock()
	from.mu.Unlock()
}

// transferAndRecord counts the transfer while it still holds both
// accounts. An audit that holds the bank lock and waits for an account
// can then wait forever.
func (b *Bank) transferAndRecord(from, to *Account, amount int) {
	first, second := from, to
	if second.ID < first.ID {
		first, second = second, first
	}
	first.mu.Lock()
	second.mu.Lock()
	from.balance -= amount
	to.balance += amount
	b.mu.Lock()
	b.transfers++
	b.mu.Unlock()
	second.mu.Unlock()
	first.mu.Unlock()
}

// TestOneActorIsEnough runs each mistake with a single actor. Neither
// can deadlock alone, but each breaks the declared order on its first
// run, so the search fails without finding the schedule that deadlocks.
func TestOneActorIsEnough(t *testing.T) {
	schedtest.RunTest(t, testOneActorIsEnough)
}

func testOneActorIsEnough(t *testing.T) {
	for name, tt := range map[string]struct {
		setup func(*schedtest.Scenario)
		want  string
	}{
		"argument order": {
			func(s *schedtest.Scenario) {
				var bank Bank
				a, b := bank.Open(1, 100), bank.Open(2, 100)
				s.Go("b to a", func(*schedtest.Actor) { bank.transferInArgumentOrder(b, a, 10) })
			},
			"took lockorder.Account.mu with ID 1 while holding one with ID 2",
		},
		"record while holding": {
			func(s *schedtest.Scenario) {
				var bank Bank
				a, b := bank.Open(1, 100), bank.Open(2, 100)
				s.Go("b to a", func(*schedtest.Actor) { bank.transferAndRecord(b, a, 10) })
			},
			"took lockorder.Bank.mu while holding lockorder.Account.mu",
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, err := schedtest.Compile(tt.setup)
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(schedtest.Options{})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("want %q, got %v", tt.want, err)
			}
			t.Log(err)
		})
	}
}

func TestSelfTransfer(t *testing.T) {
	schedtest.RunTest(t, func(t *testing.T) {
		schedtest.Check(t, func(s *schedtest.Scenario) {
			var bank Bank
			a := bank.Open(1, 100)
			s.Go("self", func(act *schedtest.Actor) {
				bank.Transfer(a, a, 10)
				if a.balance != 100 || bank.transfers != 0 {
					act.Fatalf("balance %d after %d transfers", a.balance, bank.transfers)
				}
			})
		}, schedtest.Options{})
	})
}
