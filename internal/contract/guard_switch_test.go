package contract

import "testing"

func TestTypeSwitchUnlocks(t *testing.T) {
	const box = "type box struct{mu sync.Mutex;n int};type act func();type both struct{f func()}\nfunc of[T any](v any)(r T){switch v:=v.(type){case T:r=v};return}\n"
	for _, tt := range []struct {
		code string
		want bool
	}{
		{"switch f:=any(x.mu.Unlock).(type){case func():f()}", true},
		{"var g act;switch f:=any(act(x.mu.Unlock)).(type){case act:g=f};g()", true},
		{"switch f:=any(both{x.mu.Unlock}).(type){case both:f.f()}", true},
		{"switch f:=any(&both{x.mu.Unlock}).(type){case nil:case *both:defer f.f()}", true},
		{"func(v any){switch f:=v.(type){case func():f()}}(x.mu.Unlock)", true},
		{"of[func()](x.mu.Unlock)()", true},
		{"switch f:=any(func(){x.n++}).(type){case func():f()}", false},
		{"switch f:=any(x.mu.Unlock).(type){case func():_=f}", false},
		{"switch v:=any(x.n).(type){case int:_=v}", false},
	} {
		t.Run(tt.code, func(t *testing.T) {
			checkGuardSource(t, "package p;import \"sync\"\n"+box+"//schedtest:ensures x.n>0\nfunc(x *box) f(){x.n++;"+tt.code, tt.want)
		})
	}
}
