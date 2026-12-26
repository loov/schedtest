package contract

import "testing"

func TestImplicitReleases(t *testing.T) {
	const prefix = "package p\nimport(\"sync\";\"fmt\";\"errors\")\nvar _=errors.New;var _=fmt.Sprint\ntype box struct{mu sync.Mutex;n int}\n"
	const method = "//schedtest:ensures x.n>0\nfunc(x *box) f(){x.mu.Lock();x.n++;"
	const errMethod = "func(x *box) Error()string{return \"\"}\n"
	const wrap = `type wrap struct{e error}
func(w wrap) Error()string{return ""}
func(w wrap) Unwrap()error{return w.e}
type group[T error] []T
func(g group[T]) Error()string{return ""}
func(g group[T]) Unwrap()[]error{return []error{g[0]}}
` + errMethod
	for _, tt := range []struct{ head, tail, call string }{
		{"func(x *box) Error()string{", "return \"\"}", `_=fmt.Sprintf("%v",x)`},
		{"func(x *box) Error()string{", "return \"\"}", `f:=fmt.Errorf;_=f("%w",x)`},
		{"func(x *box) Error()string{", "return \"\"}", `a:=[]any{x};_=fmt.Sprintln(a...)`},
		{"func(x *box) String()string{", "return \"\"}", `_=fmt.Sprint(x)`},
		{"func(x *box) String()string{", "return \"\"}", `print:=fmt.Sprint;if x.n>1{print=fmt.Sprintln};_=print(x)`},
		{"func(x *box) String()string{", "return \"\"}", `print:=func(...any)string{return ""};p:=&print;*p=fmt.Sprint;_=(*p)(x)`},
		{"func(x *box) String()string{", "return \"\"}", `for _,print:=range []func(...any)string{fmt.Sprint,fmt.Sprintln}{_=print(x)}`},
		{"func(x *box) String()string{", "return \"\"}", `func(print func(...any)string){_=print(x)}(fmt.Sprint)`},
		{"func use[F ~func(...any)string](print F,x *box){_=print(x)}\nfunc(x *box) String()string{", "return \"\"}", `use(fmt.Sprint,x)`},
		{errMethod + "func(x *box) Is(error)bool{", "return false}", `is:=func(error,error)bool{return false};if x.n>0{is=errors.Is};_=is(x,&box{})`},
		{errMethod + "func(x *box) As(any)bool{", "return false}", `type E interface{error;Extra()};as:=errors.AsType[E];if x.n>1{as=func(error)(E,bool){return nil,false}};_,_=as(x)`},
		{errMethod + "func(x *box) Unwrap()error{", "return nil}", `_=errors.Unwrap(x)`},
		{errMethod + "func(x *box) Unwrap()error{", "return nil}", `unwrap:=errors.Unwrap;_=unwrap(x)`},
		{errMethod + "func(x *box) Unwrap()error{", "return nil}", `func(e error){_=errors.Unwrap(e)}(x)`},
		{errMethod + "func(x *box) Unwrap()error{", "return nil}", `var e error=x;_=errors.Unwrap(e)`},
		{errMethod + "func(x *box) Unwrap()[]error{", "return nil}", `_=errors.Is(x,&box{})`},
		{errMethod + "func(x *box) Is(error)bool{", "return false}", `_=errors.Is(x,&box{})`},
		{errMethod + "func(x *box) As(any)bool{", "return false}", `_,_=errors.AsType[interface{error;Extra()}](x)`},
		{errMethod + "func(x *box) As(any)bool{", "return false}", `var e interface{error;Extra()};_=errors.As(x,&e)`},
		{wrap + "func(x *box) Is(error)bool{", "return false}", `_=errors.Is(wrap{x},errors.New("z"))`},
		{wrap + "func(x *box) As(any)bool{", "return false}", `var e interface{error;Extra()};_=errors.As(group[*box]{x},&e)`},
		{wrap + "func(x *box) As(any)bool{", "return false}", `as:=errors.AsType[interface{error;Extra()}];_,_=as(&wrap{wrap{x}})`},
		{wrap + "func(x *box) Unwrap()[]error{", "return nil}", `for range 2{func(){_=errors.Is(wrap{x},&box{})}()}`},
		{wrap + "func test(w wrap){_=errors.Is(w,&box{})}\nfunc(x *box) Unwrap()error{", "return nil}", `test(wrap{x})`},
	} {
		t.Run(tt.call, func(t *testing.T) {
			checkGuardSource(t, prefix+tt.head+"x.mu.Unlock();"+tt.tail+"\n"+method+tt.call, true)
			checkGuardSource(t, prefix+tt.head+tt.tail+"\n"+method+tt.call, false)
		})
	}

	checkGuardSource(t, prefix+errMethod+"func(x *box) Unwrap()[]error{x.mu.Unlock();return nil}\n"+method+"_ = errors.Unwrap(x)", false)
	checkGuardSource(t, prefix+errMethod+"func(x *box) Is(int)bool{x.mu.Unlock();return false}\n"+method+"_ = errors.Is(x,&box{})", false)
	checkGuardSource(t, prefix+"func(x *box) Error()string{x.mu.Unlock();return \"\"}\n"+method+"_ = fmt.Sprint(1)", false)

	checkGuardSource(t, prefix+wrap+"func(x *box) Unwrap()error{x.mu.Unlock();return nil}\n"+method+"_ = errors.Unwrap(wrap{x})", false)
	checkGuardSource(t, prefix+wrap+"func(x *box) As(any)bool{x.mu.Unlock();return false}\n"+method+"_ = errors.Is(wrap{x},&box{})", false)
	checkGuardSource(t, prefix+wrap+"type leaf int;func(leaf) Error()string{return \"\"};func(x *box) Is(error)bool{x.mu.Unlock();return false}\n"+method+"_ = errors.Is(leaf(1),x)", false)

	checkGuardSource(t, prefix+"func(x *box) String()string{x.mu.Unlock();return \"\"}\n"+method+`print:=fmt.Sprint;if x.n>1{print=fmt.Sprintln};_=print(1)`, false)

	checkGuardSource(t, prefix+method+"_ = errors.Join(); _ = errors.Unwrap(nil);_ = fmt.Sprint(); _ = fmt.Sprint(nil)", false)
}
