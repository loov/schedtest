package contract

import "testing"

func TestDefinedMutexPointer(t *testing.T) {
	for _, typ := range []string{"*sync.Mutex", "= *sync.Mutex", "*sync.RWMutex"} {
		lock := "sync.Mutex"
		if typ == "*sync.RWMutex" {
			lock = "sync.RWMutex"
		}
		const body = "type box struct{mu P; n int}\n//schedtest:ensures x.n>0\nfunc(x *box) f(){"
		prefix := "type P " + typ + ";" + body + "m:=(*" + lock + ")(x.mu);m.Lock();"
		checkGuard(t, prefix+"x.n++;m.Unlock()", true)
		checkGuard(t, prefix+"m.Unlock()", false)
	}
}

func TestGenericGuardedIndex(t *testing.T) {
	for _, constraint := range []string{"~[]elem", "elements", "~[]elem | ~[1]elem", "~[1]elem | ~[]elem", "interface{~[1]elem | ~[]elem; ~[]elem}"} {
		for _, field := range []string{"n", "sibling"} {
			prefix := "type elem struct{ n,sibling int }; type elements interface{~[]elem};func update[S " + constraint + "](s S){s[0]." + field + "++};type box struct{mu sync.Mutex;a []elem}\n"
			checkGuard(t, prefix+"//schedtest:ensures x.a[0].n==1\nfunc(x *box) f(){x.mu.Lock();update(x.a);x.mu.Unlock()", field == "n")
		}
	}
}

func TestGuardedAggregateRead(t *testing.T) {
	const prefix = "type box struct{mu *sync.Mutex; n, sibling int};func inspect(b box)bool{return b.n==0};func(b box) value()bool{return true};func(b *box) ptr()bool{return true}\n//schedtest:ensures "
	const end = "\nfunc(x *box) f(xs []box){x.mu.Lock();x.n++;x.mu.Unlock()"
	for _, expr := range []string{"*x == (box{mu:x.mu, n:1})", "inspect(*x)", "inspect(xs[0])", "func()bool{ b:=*x;return b.n==0 }()", "inspect(*(&xs[0]))", "x.value()", "(*x).value()", "(*box).value(x)", "xs[0].value()"} {
		checkGuard(t, prefix+expr+end, true)
	}
	for _, expr := range []string{"&(*x)==x", "(*x).sibling==0", "xs[0].sibling==0", "old(inspect(*x))", "x.mu!=nil", "&xs[0]==x", "x.ptr()", "xs[0].ptr()"} {
		checkGuard(t, prefix+expr+end, false)
	}
}

func TestGuardedRangeCopy(t *testing.T) {
	const prefix = "type box struct{mu *sync.Mutex; n int};func inspect(b box)bool{return b.n==0}\n//schedtest:ensures "
	const end = "{x.mu.Lock();x.n++;x.mu.Unlock()"
	for _, typ := range []string{"[]box", "*[2]box", "map[int]box", "S"} {
		fn := "\nfunc f"
		if typ == "S" {
			fn += "[S ~[]box]"
		}
		fn += "(x *box, xs " + typ + ")" + end
		checkGuard(t, prefix+"func()bool{for _,b:=range xs{if !inspect(b){return false}};return true}()"+fn, true)
		checkGuard(t, prefix+"func()bool{var b any;for _,b=range xs{_ = b};return true}()"+fn, true)
		checkGuard(t, prefix+"func()bool{for i:=range xs{_ = i};return true}()"+fn, false)
		checkGuard(t, prefix+"func()bool{for i,_:=range xs{_ = i};return true}()"+fn, false)
	}
	checkGuard(t, prefix+"func()bool{for _,p:=range xs{if p==nil{return false}};return true}()\nfunc f(x *box,xs []*box)"+end, false)
}

func TestGuardedMutexArgument(t *testing.T) {
	const box = "type box[M any] struct{mu M;n int}\n"
	const method = "//schedtest:ensures x.n>0\nfunc(x *box[L]) f(){l:=any(x.mu).(sync.Locker);l.Lock();x.n++;l.Unlock()"
	for _, use := range []string{
		"var _ box[*sync.Mutex]",
		"type P = *sync.RWMutex;var _ box[P]",
		"type group[M any] struct{b box[M]};var _ group[*sync.Mutex]",
		"func forward[V any](v V){(&box[V]{mu:v}).f()};func trigger(){forward(new(sync.Mutex))}",
	} {
		checkGuard(t, box+use+"\n"+method, true)
	}
	checkGuard(t, "type box[M any] struct{mu *M;n int}\nvar _ box[sync.Mutex]\n"+method, true)
	const plain = "//schedtest:ensures x.n>0\nfunc(x *box[M]) f(l *sync.Mutex){l.Lock();x.n++;l.Unlock()"
	checkGuard(t, box+"var _ box[int]\n"+plain, false)
	checkGuard(t, box+"var _ box[int];func uninstantiated[T any](x box[T]){}\n"+plain, true)
	checkGuard(t, box+"var _ box[int];func Forward[T any](x box[T]){};var _ = Forward[int]\n"+plain, true)
	checkGuard(t, "type Box[M any] struct{mu M;n int};var _ Box[int]\n//schedtest:ensures x.n>0\nfunc(x *Box[L]) f(l *sync.Mutex){l.Lock();x.n++;l.Unlock()", true)
	for _, test := range []struct {
		typ  string
		want bool
	}{{"int", false}, {"*sync.Mutex", true}} {
		checkGuard(t, box+"var _ box[int];type group[T any] struct{};func(g group[X]) use(){var _ box[X]};var _ group["+test.typ+"]\n"+plain, test.want)
	}
	checkGuard(t, box+"var _ box[*sync.Mutex]\n//schedtest:ensures x.n>0\nfunc f(x *box[int],l *sync.Mutex){l.Lock();x.n++;l.Unlock()", false)
	checkGuard(t, box+"var _ box[*sync.Mutex]\n//schedtest:ensures x.n>0\nfunc(x *box[L]) f(){l:=any(x.mu).(sync.Locker);l.Lock();l.Unlock()", false)
}
