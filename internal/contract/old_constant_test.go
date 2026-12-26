package contract

import "testing"

func TestOldConstant(t *testing.T) {
	for _, recv := range []string{"", "(g *G[T])"} {
		for _, test := range []string{"n == old(1)", "old(1+2) == m", "m == old((1 << 63))", "old(1.0/3) == x", "n == old(1) + old(n)", "n == old(1 << n)"} {
			t.Run(recv+test, func(t *testing.T) {
				_, err := rewrite(t, "", "package p\ntype G[T any] struct{}\ntype M uint64\n//schedtest:ensures "+test+"\nfunc "+recv+" f(n uint8, m M, x float32){}\n")
				if err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestOldHiddenType(t *testing.T) {
	_, err := rewrite(t, "", `package p
type G[T any] struct{}
//schedtest:ensures n == old(1) && n == old(n << 1)
func (g G[T]) f(n uint8, uint8 int){}
`)
	if err != nil {
		t.Fatal(err)
	}
}

func TestOldShiftLockState(t *testing.T) {
	for _, lock := range []string{"wg.Count()", "rw.Readers()", "c.Waiters()"} {
		t.Run(lock, func(t *testing.T) {
			_, err := rewrite(t, "", `package p
import "sync"
type G[T any] struct{}
//schedtest:ensures n == old(1 << `+lock+`) && old(n >> `+lock+`) == n
func (g *G[T]) f(n uint8, wg *sync.WaitGroup, rw *sync.RWMutex, c *sync.Cond){}
`)
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
