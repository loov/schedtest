package contract

import (
	"strings"
	"testing"
)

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

// TestOldHiddenByFunction saves a value whose type has a name that means
// something else in the signature of the generated function.
func TestOldHiddenByFunction(t *testing.T) {
	const decls = `package p
import ("sync"; "time")
type S struct{ n int }
type U uint8
type P struct{ a, b int }
type H struct{ s S; u U; n int; mu sync.Mutex; pair [2]S; d time.Duration }
`
	for _, code := range []string{
		// A type parameter hides the type.
		"//schedtest:ensures old(h.s) == h.s\nfunc f[S any](h *H, x S) {}\n",
		"//schedtest:ensures old(h.s) == h.s && old(h.n) == n\nfunc f[S any](h *H, x S) (n int) { return h.n }\n",
		"//schedtest:ensures old(h.pair) == h.pair\nfunc f[T, S any](h *H, x S, y T) {}\n",
		"//schedtest:ensures old(h.s) == h.s\nfunc f[S any, _ any](h *H, x S) {}\n",
		"//schedtest:ensures old(p[0]) == p[0]\nfunc f[S any](p []P, x S) {}\n",
		"//schedtest:ensures old(*x) == *x\nfunc f[S ~int](h *H, x *S) { h.n = 1 }\n",
		// It also hides the predeclared type of len.
		"//schedtest:ensures old(len(s)) == len(s)\nfunc f[int any](s []int) {}\n",
		// A parameter hides nothing in the signature.
		"//schedtest:ensures old(h.s) == h.s && old(h.u << h.n) == h.u << h.n\nfunc f(h *H, S, U int) {}\n",
		"//schedtest:ensures old(1 << h.n) == h.d\nfunc f(h *H, time int) {}\n",
		"//schedtest:ensures old(h.d) == h.d\nfunc f[time any](h *H, x time) {}\n",
		"//schedtest:ensures old(1 << h.n) == U\nfunc f(h *H, U uint8) {}\n",
		// The program can declare its own int.
		"type int int32\n//schedtest:ensures old(len(s)) == len(s)\nfunc f(s []S) {}\n",
		"type int int32\n//schedtest:ensures old(len(s)) == len(s)\nfunc (h *H) f(s []S) {}\n",
	} {
		if out, err := rewrite(t, "", decls+code); err != nil {
			t.Errorf("%s%v\n%s", code, err, out)
		}
	}
	// Without a name for the hidden type the shift would change its type.
	_, err := rewrite(t, "", decls+"//schedtest:ensures U(1) == old(1 << h.n)\nfunc f(h *H) {}\n")
	if err != nil {
		t.Error(err)
	}
	_, err = rewrite(t, "", decls+"//schedtest:ensures h.u == old(1 << h.n)\nfunc f[U any](h *H, x U) {}\n")
	if err == nil || !strings.Contains(err.Error(), "p.go:7:32: cannot name the type p.U of old(1 << h.n) in this function") {
		t.Error(err)
	}
}
