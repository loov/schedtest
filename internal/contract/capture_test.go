package contract

import "testing"

func TestGenericEnsuresScope(t *testing.T) {
	for _, src := range []string{
		"func(g G[T]) F(int bool) (r int) {return 1}",
		"func(g G[_]) F(time bool) (r time.Duration) {return 1}",
		"func(g G[T]) F(value bool) (r value) {return 1}",
		"func(g G[T]) F(r int, int bool) { r++ }",
		"func(g G[T]) F() (int bool, r int) {return false, 1}",
	} {
		t.Run(src, func(t *testing.T) {
			if _, err := rewrite(t, "", decls+"type G[T any] struct{};type value int\n//schedtest:ensures r == 1\n"+src+"\n"); err != nil {
				t.Fatal(err)
			}
		})
	}
}
