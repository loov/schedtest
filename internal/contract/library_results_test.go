package contract

import (
	"go/types"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// A function that a library returns may call something that the check does
// not see, unless the table says otherwise. Each one needs a decision.
func TestLibraryResults(t *testing.T) {
	unknown := map[string]bool{
		gosource.NativePath + ".Locked":             true, // unlocks its first argument
		gosource.SearchPath + ".ForScenario":        true, // calls the supplied setup
		gosource.SearchPath + ".ReplayHistory":      true, // calls the history observer
		gosource.SearchPath + ".LookupPredicate":    true, // calls a user-supplied predicate
		gosource.SchedtestPath + ".LookupPredicate": true, // calls a user-supplied predicate
	}
	for path, lib := range libraries {
		if path == "" {
			continue
		}
		pkg, err := sources.Import(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range pkg.Scope().Names() {
			fn, ok := pkg.Scope().Lookup(name).(*types.Func)
			if !ok || !fn.Exported() {
				continue
			}
			for v := range fn.Signature().Results().Variables() {
				if _, ok := v.Type().Underlying().(*types.Signature); ok && !unknown[fn.FullName()] && !listed(fn, lib.results) && !collection(fn).iterator() && collection(fn) != pullOp {
					t.Errorf("%s returns a function that the table does not explain", fn.FullName())
				}
			}
		}
	}
}

func TestLibraryResultCalls(t *testing.T) {
	const box = `package p
import("sync";"strings";"context";"unicode";"iter";"sync/atomic")
var _=strings.Lines;var _ context.Context;var _=unicode.IsSpace;var _ iter.Seq[int];var _ atomic.Value
type box struct{mu sync.Mutex;n int;s string;once func();v atomic.Value;m sync.Map}
func quiet(){}
`
	checkGuardSource(t, box+"//schedtest:ensures x.n>0\nfunc(x *box) f()func(){x.n++;return sync.OnceFunc(x.mu.Unlock)", false)
	for _, tt := range []struct {
		params, code string
		want         bool
	}{
		{"", "_=sync.OnceFunc(x.mu.Unlock)", false},
		{"", "f:=sync.OnceFunc;x.once=f(x.mu.Unlock)", false},
		{"", "_=sync.OnceValue(func()int{x.mu.Unlock();return 1})", false},
		{"", "_=sync.OnceValues(func()(int,error){x.mu.Unlock();return 1,nil})", false},
		{"", "sync.OnceFunc(func(){})()", false},
		{"", "sync.OnceFunc(quiet)()", false},
		{"", "f:=sync.OnceFunc(quiet);defer f()", false},
		{"", "f:=sync.OnceFunc(quiet);p:=&f;func(){(*p)()}()", false},
		{"", "x.once=sync.OnceFunc(quiet);x.once()", false},
		{"", "_=sync.OnceValue(func()int{return 1})()", false},
		{"", "_,_=sync.OnceValues(func()(int,error){return 1,nil})()", false},
		{"", "sync.OnceValue(func()func(){return quiet})()()", false},
		{"", "for l:=range strings.Lines(x.s){_=l}", false},
		{"", "for range strings.SplitSeq(x.s,x.s){}", false},
		{"", "seq:=strings.FieldsSeq(x.s);for range seq{}", false},
		{"", "for range strings.FieldsFuncSeq(x.s,unicode.IsSpace){}", false},
		{"", "next,stop:=iter.Pull(strings.Lines(x.s));next();stop()", false},
		{"c context.Context", "stop:=context.AfterFunc(c,quiet);stop()", false},
		{"c context.Context", "stop:=context.AfterFunc(c,x.mu.Unlock);stop()", false}, // on another goroutine
		{"c context.Context", "c,cancel:=context.WithTimeout(c,1);defer cancel();_=c", false},
		{"c context.Context", "_,cancel:=context.WithCancelCause(c);cancel(nil)", false},

		{"", "sync.OnceFunc(x.mu.Unlock)()", true},
		{"", "f:=sync.OnceFunc(func(){x.mu.Unlock()});defer f()", true},
		{"", "x.once=sync.OnceFunc(x.mu.Unlock);x.once()", true},
		{"", "_=sync.OnceValue(func()int{x.mu.Unlock();return 1})()", true},
		{"", "sync.OnceValue(func()func(){return x.mu.Unlock})()()", true},
		{"", "g:=func()func(){return x.mu.Unlock};sync.OnceValue(g)()()", true},
		{"f func()", "sync.OnceFunc(f)()", true},
		{"f func()func()", "sync.OnceValue(f)()()", true},
		{"", "for range strings.FieldsFuncSeq(x.s,func(rune)bool{x.mu.Unlock();return true}){}", true},
		// These can return a function that some other code stored.
		{"", "x.v.Load().(func())()", true},
		{"", "f,_:=x.m.Load(1);f.(func())()", true},
	} {
		t.Run(tt.params+" "+tt.code, func(t *testing.T) {
			checkGuardSource(t, box+"//schedtest:ensures x.n>0\nfunc(x *box) f("+tt.params+"){x.n++;"+tt.code, tt.want)
		})
	}
}
