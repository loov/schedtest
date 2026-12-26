package contract

import "testing"

func TestPromotedReceiverCopy(t *testing.T) {
	const prefix = `type box struct{mu *sync.Mutex; n int}
func(b box) ok()bool{return b.n==1}
func(b *box) live()bool{return b!=nil}
type alias = box
type embedded struct{*alias}
type outer struct{embedded}
`
	for _, tt := range []struct {
		expr    string
		guarded bool
	}{
		{"x.ok()", true},
		{"x.embedded.ok()", true},
		{"(*outer).ok(x)", true},
		{"func(f func()bool)bool{return f()}(x.ok)", true},
		{"x.live()", false},
		{"func(f func(*outer)bool)bool{return f!=nil}((*outer).ok)", false},
	} {
		t.Run(tt.expr, func(t *testing.T) {
			checkGuard(t, prefix+"//schedtest:ensures "+tt.expr+"\nfunc(x *outer) f(){x.mu.Lock();x.n++;x.mu.Unlock()", tt.guarded)
		})
	}
}
