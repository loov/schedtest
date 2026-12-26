package contract

import "testing"

func TestImplicitReleases(t *testing.T) {
	const prefix = "package p\nimport(\"sync\";\"fmt\";\"errors\")\nvar _=errors.New;var _=fmt.Sprint\ntype box struct{mu sync.Mutex;n int}\n"
	const method = "//schedtest:ensures x.n>0\nfunc(x *box) f(){x.mu.Lock();x.n++;"
	const errMethod = "func(x *box) Error()string{return \"\"}\n"
	for _, tt := range []struct{ head, tail, call string }{
		{"func(x *box) Error()string{", "return \"\"}", `_=fmt.Sprintf("%v",x)`},
		{"func(x *box) Error()string{", "return \"\"}", `f:=fmt.Errorf;_=f("%w",x)`},
		{"func(x *box) Error()string{", "return \"\"}", `a:=[]any{x};_=fmt.Sprintln(a...)`},
		{"func(x *box) String()string{", "return \"\"}", `_=fmt.Sprint(x)`},
		{errMethod + "func(x *box) Unwrap()error{", "return nil}", `_=errors.Unwrap(x)`},
		{errMethod + "func(x *box) Unwrap()error{", "return nil}", `unwrap:=errors.Unwrap;_=unwrap(x)`},
		{errMethod + "func(x *box) Unwrap()error{", "return nil}", `func(e error){_=errors.Unwrap(e)}(x)`},
		{errMethod + "func(x *box) Unwrap()error{", "return nil}", `var e error=x;_=errors.Unwrap(e)`},
		{errMethod + "func(x *box) Unwrap()[]error{", "return nil}", `_=errors.Is(x,&box{})`},
		{errMethod + "func(x *box) Is(error)bool{", "return false}", `_=errors.Is(x,&box{})`},
		{errMethod + "func(x *box) As(any)bool{", "return false}", `_,_=errors.AsType[interface{error;Extra()}](x)`},
		{errMethod + "func(x *box) As(any)bool{", "return false}", `var e interface{error;Extra()};_=errors.As(x,&e)`},
	} {
		t.Run(tt.call, func(t *testing.T) {
			checkGuardSource(t, prefix+tt.head+"x.mu.Unlock();"+tt.tail+"\n"+method+tt.call, true)
			checkGuardSource(t, prefix+tt.head+tt.tail+"\n"+method+tt.call, false)
		})
	}

	checkGuardSource(t, prefix+errMethod+"func(x *box) Unwrap()[]error{x.mu.Unlock();return nil}\n"+method+"_ = errors.Unwrap(x)", false)
	checkGuardSource(t, prefix+errMethod+"func(x *box) Is(int)bool{x.mu.Unlock();return false}\n"+method+"_ = errors.Is(x,&box{})", false)
	checkGuardSource(t, prefix+"func(x *box) Error()string{x.mu.Unlock();return \"\"}\n"+method+"_ = fmt.Sprint(1)", false)

	checkGuardSource(t, prefix+method+"_ = errors.Join(); _ = errors.Unwrap(nil);_ = fmt.Sprint(); _ = fmt.Sprint(nil)", false)
}
