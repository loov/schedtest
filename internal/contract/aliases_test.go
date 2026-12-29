package contract

import (
	"strings"
	"testing"
)

const guardedSlice = "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();"

func checkGuard(t *testing.T, src string, want bool) {
	t.Helper()
	checkGuardSource(t, decls+src, want)
}

func checkGuardSource(t *testing.T, src string, want bool) {
	t.Helper()
	_, err := rewrite(t, "", src+"}\n")
	if (err != nil) != want || err != nil && !strings.Contains(err.Error(), "and a lock guards it") {
		t.Fatalf("want guarded read %t, got %v\n%s", want, err, src)
	}
}

// A nested store can install a callback or slice header without mutating
// its target. Check both the store alone and a subsequent call or write.
func TestNestedStores(t *testing.T) {
	const release = "x.mu.Unlock()"
	const rows = "a:=make([][]int,1);s:=make([][][]int,1);s[0]=a;"
	const callbacks = "x.a[0]++;a:=[]func(){func(){}};s:=make([][]func(),1);s[0]=a;"
	for _, tt := range []struct{ name, pre, store, use, end string }{
		{"callback", "", callbacks + "s[0][0]=x.mu.Unlock;", "a[0]()", ""},
		{"callback reverse", "", "x.a[0]++;a:=[]func(){func(){}};s:=make([][]func(),1);put:=func(){s[0][0]=x.mu.Unlock};s[0]=a;put();", "a[0]()", ""},
		{"callback pointer", "", callbacks + "p:=&s;func(){(*p)[0][0]=x.mu.Unlock}();", "defer a[0]()", ""},
		{"callback copy", "", callbacks + "copy(s[0],[]func(){x.mu.Unlock});", "a[0]()", ""},
		{"header", "", rows + "s[0][0]=x.a;", "a[0][0]++;", release},
		{"header outer", "", rows + "s[0][0]=x.a;", "clear(s[0][0]);", release},
		{"header dereference", "", rows + "p:=&s[0][0];*p=x.a;", "clear(a[0]);", release},
		{"header pointer", "", rows + "p:=&s;func(){(*p)[0][0]=x.a}();", "clear(a[0]);", release},
		{"header helper", "func put[T any](s [][]T,t T){s[0][0]=t}\n", rows + "put(s,x.a);", "a[0][0]++;", release},
		{"header loop", "", rows + "for i:=range s{s[i][0]=x.a};", "for _,v:=range a{v[0]++};", release},
		{"header map", "", "a:=map[int][]int{};s:=map[int]map[int][]int{};s[0]=a;s[0][0]=x.a;", "a[0][0]++;", release},
		{"header reverse", "func put(s [][][]int,v []int){s[0][0]=v}\n", rows + "put(s,x.a);", "a[0][0]++;", release},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := tt.pre + guardedSlice + tt.store
			checkGuard(t, src+tt.end, false)
			checkGuard(t, src+tt.use+tt.end, true)
		})
	}
}

// Channel operations transfer a slice header, so replacing the received
// header is safe while writing through it aliases the sender's elements.
func TestChannelStorage(t *testing.T) {
	const makeCh = "c:=make(chan []int,1);"
	for _, tt := range []struct{ name, pre, send, use string }{
		{"receive", "", "c<-x.a;", "a:=<-c;a[0]++"},
		{"comma ok", "", "c<-x.a;", "a,ok:=<-c;if ok{clear(a)}"},
		{"select", "", "c<-x.a;", "select{case a:=<-c:copy(a,[]int{1})}"},
		{"range", "", "c<-x.a;close(c);", "for a:=range c{a[0]++}"},
		{"pointer", "", "p:=&c;(*p)<-x.a;", "clear(<-c)"},
		{"alias", "", "d:=c;d<-x.a;", "(<-c)[0]++"},
		{"closure", "", "go func(){c<-x.a}();", "(<-c)[0]++"},
		{"helper", "func send[T any](c chan<- T,v T){c<-v}\n", "send(c,x.a);", "clear(<-c)"},
		{"receiver", "func receive(c <-chan []int){(<-c)[0]++}\n", "c<-x.a;", "receive(c)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := tt.pre + guardedSlice + makeCh + tt.send
			checkGuard(t, src+"a:=<-c;a=nil;_=a;x.mu.Unlock()", false)
			checkGuard(t, src+tt.use+";x.mu.Unlock()", true)
		})
	}
	checkGuard(t, guardedSlice+makeCh+"c<-x.a;d:=make(chan []int,1);d<-[]int{0};clear(<-d);x.mu.Unlock()", false)
}

// A function type describes the arguments but its parameter objects
// need not belong to any of the functions the variable can call.
func TestIndirectParameters(t *testing.T) {
	const setters = "type setter func([]int);func set(a []int){a[0]++};func read(a []int){_=a[0]}\n"
	for _, tt := range []struct{ name, pre, code string }{
		{"direct", "", "set(x.a)"},
		{"plain", "", "var w func([]int)=set;w(x.a)"},
		{"named", "", "var w setter=set;w(x.a)"},
		{"alias", "", "type alias=setter;var w alias=set;y:=w;y(x.a)"},
		{"pointer", "", "var w setter=read;p:=&w;*p=set;(*p)(x.a)"},
		{"closure", "", "var w setter=func(s []int){clear(s)};w(x.a)"},
		{"defer", "", "defer setter(set)(x.a)"},
		{"helper", "func apply(w setter,a []int){w(a)}\n", "apply(set,x.a)"},
		{"returned", "func get()setter{return set}\n", "get()(x.a)"},
		{"loop", "", "for _,w:=range []setter{read,set}{w(x.a)}"},
		{"index", "", "w:=make([]setter,1);w[0]=set;w[0](x.a)"},
		{"generic", "func fill[T ~int](s []T){s[0]++}\n", "var w setter=fill[int];w(x.a)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checkGuard(t, setters+tt.pre+guardedSlice+tt.code+";x.mu.Unlock()", true)
		})
	}
	checkGuard(t, setters+guardedSlice+"var w setter=read;var z setter=read;p:=&z;*p=set;w(x.a);z([]int{0});x.mu.Unlock()", false)
	checkGuard(t, setters+guardedSlice+"var w setter=read;var z setter=set;w(x.a);z([]int{0});x.mu.Unlock()", false)
}

// A value conversion copies fields, but references in the copy can
// still write through to the same storage. A pointer conversion shares
// both the fields and their storage.
func TestConvertedStorage(t *testing.T) {
	const fields = "struct{mu *sync.Mutex;a []int;n int;m map[int]int;p *int;r [1]int;s struct{a []int};t []struct{n int}}"
	const boxes = "type box " + fields + ";type view " + fields + ";type alias=view\nfunc change[T ~[]int](a T){a[0]++}\n"
	for _, tt := range []struct {
		name, expr, code string
		guarded          bool
	}{
		{"slice", "x.a[0]", "v.a[0]++", true},
		{"closure", "x.a[0]", "func(){clear(v.a)}()", true},
		{"alias helper", "x.a[0]", "change(v.a)", true},
		{"pointer", "x.a[0]", "p:=&v;copy(p.a,[]int{1})", true},
		{"loop", "x.a[0]", "for i:=range v.a{v.a[i]++}", true},
		{"map", "x.m[0]", "v.m[0]++", true},
		{"pointee", "*x.p", "(*v.p)++", true},
		{"nested", "x.s.a[0]", "v.s.a[0]++", true},
		{"element", "x.t[0].n", "v.t[0].n++", true},
		{"indirect header", "x.a[0]", "p:=&v.a;*p=nil", false},
		{"header only", "x.a[0]", "v.a=nil", false},
		{"pointer only", "*x.p", "v.p=nil", false},
		{"scalar", "x.n", "v.n++", false},
		{"array", "x.r[0]", "v.r[0]++", false},
		{"other", "x.n", "v.a[0]++", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := boxes + "//schedtest:ensures " + tt.expr + "==1\nfunc(x *box) f(){x.mu.Lock();"
			for _, init := range []string{"v:=alias(*x)", "var v " + fields + " = *x", "var v " + fields + ";v=*x"} {
				checkGuard(t, src+init+";"+tt.code+";x.mu.Unlock()", tt.guarded)
			}
		})
	}
}

func TestInterfaceStorage(t *testing.T) {
	const writer = "type writer interface{ Write([]int) };type w struct{};func (w) Write(a []int){ a[0]++ }\n"
	for _, tt := range []struct{ name, pre, code string }{
		{"method", "", "i.Write(x.a)"},
		{"expression", "", "writer.Write(i,x.a)"},
		{"alias", "", "f:=i.Write; f(x.a)"},
		{"alias expression", "", "f:=writer.Write; f(i,x.a)"},
		{"helper", "func apply(i writer,s []int){i.Write(s)}\n", "apply(i,x.a)"},
		{"generic", "func apply[T writer](i T,s []int){i.Write(s)}\n", "apply(i,x.a)"},
		{"pointer", "", "p:=&i; func(){ (*p).Write(x.a) }()"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checkGuard(t, writer+tt.pre+guardedSlice+"var i writer = w{};"+tt.code+";x.mu.Unlock()", true)
		})
	}
	checkGuard(t, writer+guardedSlice+"var i writer=w{};i.Write([]int{});x.mu.Unlock()", false)
}

func TestInterfaceResults(t *testing.T) {
	const recv = "type writer interface{ Write() };type row []int;func (s row) Write(){ s[0]++ }\n"
	for _, op := range []string{"i.Write()", "writer.Write(i)", "f:=i.Write; f()"} {
		checkGuard(t, recv+guardedSlice+"var i writer = row(x.a);"+op+";x.mu.Unlock()", true)
	}
	const echo = "type getter interface{ Get([]int) []int };type w struct{};func (w) Get(a []int) []int {return a}\n"
	checkGuard(t, echo+guardedSlice+"var i getter=w{};i.Get(x.a)[0]++;x.mu.Unlock()", true)
}

func TestTupleStorage(t *testing.T) {
	const pair = "func pair(a []int)([]int,[]int){return []int{0},a}\n"
	const set = "func set(_ int,a []int){ a[0]++ };func args[T any](a T)(int,T){ return 0,a }\n"
	for _, tt := range []struct{ name, pre, code string }{
		{"second argument", set, "set(args(x.a))"},
		{"closure argument", set, "f:=set; func(){ f(args(x.a)) }()"},
		{"method expression", "type w struct{};func(w) set(a []int){a[0]++};func args(a []int)(w,[]int){return w{},a}\n", "w.set(args(x.a))"},
		{"interface expression", "type writer interface{ set([]int) };type w struct{};func(w) set(a []int){a[0]++};func args(a []int)(writer,[]int){return w{},a}\n", "writer.set(args(x.a))"},
	} {
		t.Run(tt.name, func(t *testing.T) { checkGuard(t, tt.pre+guardedSlice+tt.code+";x.mu.Unlock()", true) })
	}
	for _, tt := range []struct{ name, pre, code string }{
		{"direct", pair, "a,b:=pair(x.a)"},
		{"forward", pair + "func pass(s []int)([]int,[]int){return pair(s)}\n", "a,b:=pass(x.a)"},
		{"named", "func pair(s []int)(a,b []int){a=[]int{0};b=s;return}\n", "a,b:=pair(x.a)"},
		{"indirect", pair, "f:=pair;var a,b=f(x.a)"},
		{"closure", "", "a,b:=func()([]int,[]int){return []int{0},x.a}()"},
		{"stored", pair, "p,q:=[][]int{nil},[][]int{nil};p[0],q[0]=pair(x.a);a,b:=p[0],q[0]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			test := tt.pre + guardedSlice + tt.code + ";_=a;_=b;"
			checkGuard(t, test+"a[0]++;x.mu.Unlock()", false)
			checkGuard(t, test+"b[0]++;x.mu.Unlock()", true)
		})
	}
}

func TestTupleCallbacks(t *testing.T) {
	const actions = "type action func([]int);func actions()(action,action){return func(s []int){clear(s)},func([]int){}}\n"
	const pair = "func(x *box) pair()(func(),func()){return x.mu.Unlock,func(){}}\n"
	for _, tt := range []struct{ name, pre, body, call string }{
		{"setter", actions, "f,g:=actions();", "(x.a);x.mu.Unlock()"},
		{"unlock", pair, "x.a[0]++;f,g:=x.pair();", "()"},
		{"forward", pair + "func(x *box) pass()(func(),func()){return x.pair()}\n", "x.a[0]++;f,g:=x.pass();", "()"},
		{"named", "", "x.a[0]++;f,g:=func()(a,b func()){a=x.mu.Unlock;b=func(){};return}();", "()"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			test := tt.pre + guardedSlice + tt.body + "_=f;_=g;"
			checkGuard(t, test+"g"+tt.call, false)
			checkGuard(t, test+"f"+tt.call, true)
			checkGuard(t, test+"g"+tt.call+";f"+tt.call, true)
		})
	}
}

func TestIteratorStorage(t *testing.T) {
	const all = "func all[T any](s T) func(func(T)bool){return func(yield func(T)bool){yield(s)}}\n"
	for _, tt := range []struct{ name, pre, code string }{
		{"generic", all, "for s:=range all(x.a) {OP}"},
		{"closure", "", "for s:=range func(y func([]int)bool){y(x.a)} {OP}"},
		{"aliased", all, "seq:=all(x.a);p:=&seq;for s:=range *p {OP}"},
		{"helper", "func push(y func([]int)bool,s []int){y(s)}\n", "seq:=func(y func([]int)bool){push(y,x.a)};for s:=range seq {OP}"},
		{"second", "", "seq:=func(y func(int,[]int)bool){z:=y;z(0,x.a)};for _,s:=range seq {OP}"},
		{"stored", all, "a:=make([][]int,1);for a[0]=range all(x.a){s:=a[0];OP}"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			test := tt.pre + guardedSlice + tt.code + ";x.mu.Unlock()"
			checkGuard(t, strings.Replace(test, "OP", "s[0]++", 1), true)
			checkGuard(t, strings.Replace(test, "OP", "s=nil;_=s", 1), false)
		})
	}
	checkGuard(t, guardedSlice+"seq:=func(y func([]int,[]int)bool){y(x.a,[]int{1})};for _,s:=range seq{s[0]++};x.mu.Unlock()", false)
}

func TestMapKeyStorage(t *testing.T) {
	const prefix = "type box struct{mu sync.Mutex; a *int}\n//schedtest:ensures *x.a==1\nfunc(x *box) f(){x.mu.Lock();"
	for _, tt := range []struct{ name, pre, code string }{
		{"literal", "", "m:=map[*int]int{x.a:0}"},
		{"store", "", "m:=map[*int]int{};m[x.a]=1"},
		{"alias", "", "m:=map[*int]int{};p:=&m;func(){(*p)[x.a]=1}()"},
		{"helper", "func put[K comparable](m map[K]int,k K){m[k]=0}\n", "m:=map[*int]int{};put(m,x.a)"},
		{"nested", "", "ms:=[]map[*int]int{{x.a:0}};m:=ms[0]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			test := tt.pre + prefix + tt.code + ";for p:=range m{"
			checkGuard(t, test+"(*p)++};x.mu.Unlock()", true)
			checkGuard(t, test+"p=nil;_=p};x.mu.Unlock()", false)
		})
	}
	for _, init := range []string{"m:=map[*int]*int{x.a:new(int)}", "m:=map[*int]*int{};m[x.a]=new(int)"} {
		checkGuard(t, prefix+init+";for _,p:=range m{(*p)++};x.mu.Unlock()", false)
	}
	checkGuard(t, prefix+"m:=map[*int]*int{new(int):x.a};for p:=range m{(*p)++};x.mu.Unlock()", false)
}

func TestImplicitStorage(t *testing.T) {
	const view = "struct{a []int}"
	const carrier = "type view " + view + "\n"
	for _, tt := range []struct{ name, pre, code string }{
		{"carrier", "", "var v " + view + "=view{x.a};v.a[0]++"},
		{"helper", "func write(v " + view + "){v.a[0]++}\n", "write(view{x.a})"},
		{"closure", "", "func(v " + view + "){v.a[0]++}(view{x.a})"},
		{"return", "func get(s []int) " + view + "{return view{s}}\n", "v:=get(x.a);v.a[0]++"},
		{"literal", "", "t:=struct{v " + view + "}{view{x.a}};t.v.a[0]++"},
		{"slice", "", "t:=[]" + view + "{view{x.a}};t[0].a[0]++"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checkGuard(t, carrier+tt.pre+guardedSlice+tt.code+";x.mu.Unlock()", true)
		})
	}
	checkGuard(t, carrier+guardedSlice+"_=view{x.a};v:="+view+"{[]int{1}};v.a[0]++;x.mu.Unlock()", false)
}

// A variable can see both sides of a map in either order. Following the
// first path to the map must not prune a second path to its other side.
func TestMapStoragePaths(t *testing.T) {
	const prefix = "type box struct{mu sync.Mutex; a *int}\n//schedtest:ensures *x.a==1\nfunc(x *box) f(){x.mu.Lock();"
	for _, source := range []string{"m", "func()map[*int]*int{return m}()", "get()"} {
		for _, test := range []struct{ pair, assign string }{
			{"x.a:new(int)", "p=v;p=k"},
			{"new(int):x.a", "p=k;p=v"},
		} {
			code := prefix + "m:=map[*int]*int{" + test.pair + "};get:=func()map[*int]*int{return m};_=get;var p *int;for k,v:=range " + source + "{" + test.assign + "};"
			checkGuard(t, code+"(*p)++;x.mu.Unlock()", true)
			checkGuard(t, code+"_=p;x.mu.Unlock()", false)
		}
	}
}

// Resolve the callable before looking up its result. Reading or replacing
// the returned header is safe. Writing through it can reach the field.
func TestIndirectResults(t *testing.T) {
	const getter = "g:=func()[]int{return x.a};"
	const factory = "factory:=func()func()[]int{return g};"
	for _, tt := range []struct{ name, pre, init, fun string }{
		{"slice", "", "fs:=[]func()[]int{g};", "fs[0]"},
		{"map", "", "fs:=make(map[int]func()[]int);fs[0]=g;", "fs[0]"},
		{"pointer", "", "p:=&g;", "(*p)"},
		{"receive", "", "ch:=make(chan func()[]int,1);ch<-g;", "(<-ch)"},
		{"assertion", "", "var a any=g;", "a.(func()[]int)"},
		{"conversion", "type fn func()[]int\n", "", "fn(g)"},
		{"factory", "", factory, "factory()"},
		{"alias", "", factory + "f:=factory();", "f"},
		{"tuple", "", "_,f:=func()(int,func()[]int){return 0,g}();", "f"},
		{"generic", "func id[T any](t T) T{return t}\n", "", "id(g)"},
		{"loop", "", "var f func()[]int;for _,f=range []func()[]int{g}{};", "f"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := tt.pre + guardedSlice + getter + tt.init + tt.fun + "()"
			checkGuard(t, src+"[0]++;x.mu.Unlock()", true)
			checkGuard(t, src+";x.mu.Unlock()", false)
		})
	}
	const two = "pair:=func()(func()[]int,func()[]int){return func()[]int{return []int{1}},g};f,_:=pair();"
	checkGuard(t, guardedSlice+getter+two+"f()[0]++;x.mu.Unlock()", false)
}

func TestRangeAssignments(t *testing.T) {
	const use = "var v struct{a []int};for "
	for _, body := range []string{
		"_,v=range []view{{x.a}}",
		"_,v=range &[1]view{{x.a}}",
		"_,v=range map[int]view{0:{x.a}}",
		"v=range ch",
	} {
		test := "type view struct{a []int}\n" + guardedSlice + "ch:=make(chan view,1);ch<-view{x.a};close(ch);" + use + body
		checkGuard(t, test+"{v.a[0]++};x.mu.Unlock()", true)
		checkGuard(t, test+"{v.a=nil};_=v;x.mu.Unlock()", false)
	}
}

func TestGenericChannelRange(t *testing.T) {
	for _, constraint := range []string{"~chan []int", "~chan []int|~<-chan []int", "interface{~chan []int; comparable}"} {
		for _, write := range []bool{false, true} {
			body := "_=s"
			if write {
				body = "s[0]++"
			}
			pre := "func update[T " + constraint + "](c T){for s:=range c{" + body + "}}\n"
			checkGuard(t, pre+guardedSlice+"ch:=make(chan []int,1);ch<-x.a;close(ch);update(ch);x.mu.Unlock()", write)
		}
	}
}

func TestUnlockPaths(t *testing.T) {
	const use = guardedSlice + "x.a[0]++;release:=x.mu.Unlock;"
	const structs = "type op struct{run func()}; type view struct{run func()}\n"
	for _, tt := range []struct {
		name, pre, code string
		want            bool
	}{
		{"key literal", "", "m:=map[*func()]int{&release:0};for p:=range m{(*p)()}", true},
		{"key store", "", "m:=make(map[*func()]int);m[&release]=1;for p:=range m{(*p)()}", true},
		{"key alias", "", "m:=map[*func()]int{&release:0};p:=&m;for k:=range *p{(*k)()}", true},
		{"key helper", "func keys[T any](p *T)map[*T]int{return map[*T]int{p:0}}\n", "for k:=range keys(&release){(*k)()}", true},
		{"fresh value", "", "empty:=func(){};m:=map[*func()]*func(){&release:&empty};for _,p:=range m{(*p)()}", false},
		{"fresh key", "", "empty:=func(){};m:=map[*func()]*func(){&empty:&release};for p:=range m{(*p)()}", false},
		{"converted callback", structs, "a:=op{release};b:=view{func(){}};b=view(a);b.run()", true},
		{"copied callback", structs, "a:=op{release};b:=struct{run func()}{func(){}};b=a;b.run()", true},
		{"separate types", structs, "_=op{release};b:=view{func(){}};b.run()", false},
	} {
		t.Run(tt.name, func(t *testing.T) { checkGuard(t, tt.pre+use+tt.code, tt.want) })
	}
}

func TestPromotedStorage(t *testing.T) {
	for _, row := range []string{"[]int", "map[int]int"} {
		const test = "type mid struct{row};type box struct{mu sync.Mutex;mid}\n//schedtest:ensures x.row[0]==1\nfunc(x *box) f(){x.mu.Lock();"
		for _, use := range []string{"x.inc()", "x.row.inc()", "f:=x.inc;f()", "(*box).inc(x)", "f:=box.inc;f(*x)", "func(){x.inc()}()"} {
			src := "type row " + row + ";func(r row) inc(){"
			end := "}\n" + test + use + ";x.mu.Unlock()"
			checkGuard(t, src+"r[0]++"+end, true)
			checkGuard(t, src+"_=r[0]"+end, false)
		}
	}
}

func TestTupleBuiltins(t *testing.T) {
	t.Run("callback", func(t *testing.T) {
		checkGuard(t, "func pair(s []func(),f func())([]func(),[]func()){return s,[]func(){f}}\n"+guardedSlice+"x.a[0]++;s:=[]func(){func(){}};copy(pair(s,x.mu.Unlock));s[0]()", true)
	})
	for _, test := range []struct {
		name, pre, code string
		want            bool
	}{
		{"copy", "func pair(s []int)([]int,[]int){return s,[]int{1}}", "copy(pair(x.a))", true},
		{"append", "func pair(s []int)([]int,int){return s[:0],1}", "_=append(pair(x.a))", true},
		{"copy source", "func pair(s []int)([]int,[]int){return []int{1},s}", "copy(pair(x.a))", false},
		{"copied reference", "func pair(a [][]int,s []int)([][]int,[][]int){return a,[][]int{s}}", "a:=[][]int{nil};copy(pair(a,x.a));a[0][0]++", true},
		{"appended reference", "func pair[T any](s T)([]T,T){return nil,s}", "a:=append(pair(x.a));a[0][0]++", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			checkGuard(t, test.pre+"\n"+guardedSlice+test.code+";x.mu.Unlock()", test.want)
		})
	}
}

func TestEmptyWrites(t *testing.T) {
	const bytes = "type box struct{mu sync.Mutex; a []byte}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();"
	for _, tt := range []struct {
		name, code string
		want       bool
	}{
		{"empty string", `copy(x.a,"")`, false},
		{"constant", `const empty="";_=append(x.a,empty...)`, false},
		{"nil slice", "copy(x.a,[]byte(nil))", false},
		{"empty local", "var s=x.a[:0];copy(x.a,s)", false},
		{"clear", "clear(x.a[:0])", false},
		{"clear local", "s:=x.a[:0];clear(s)", false},
		{"nonempty string", `copy(x.a,"a")`, true},
		{"nonempty append", `_=append(x.a[:0],"q"...)`, true},
		{"reassigned", "s:=x.a[:0];s=x.a;clear(s)", true},
		{"pointer", "s:=x.a[:0];p:=&s;*p=x.a;clear(s)", true},
		{"closure", "s:=x.a[:0];func(){s=x.a}();copy(x.a,s)", true},
		{"nonempty clear", "clear(x.a[:1])", true},
		{"alias still writable", `s:=append(x.a,""...);s[0]++`, true},
	} {
		t.Run(tt.name, func(t *testing.T) { checkGuard(t, bytes+tt.code+";x.mu.Unlock()", tt.want) })
	}
}

func TestCollectionStorage(t *testing.T) {
	const imports = "package p\nimport (\"sync\"; \"slices\"; \"maps\"; \"sort\")\nvar _=slices.Sort[[]int]; var _=maps.Clone[map[int]int]; var _=sort.Ints\n"
	const clip = "func clip[T any](s []T) []T{return slices.Clip(s)}\n"
	for _, tt := range []struct {
		name, pre, code string
		want            bool
	}{
		{"view", "", "s:=slices.Clip(x.a);s[0]++", true},
		{"view alias", "", "f:=slices.Clip[[]int];s:=f(x.a);clear(s)", true},
		{"view helper", clip, "clip(x.a)[0]++", true},
		{"view read", "", "_=slices.Clip(x.a)[0]", false},
		{"view append", "", "_=append(slices.Clip(x.a),1)", false},
		{"clone", "", "s:=slices.Clone(x.a);s[0]++", false},
		{"clone inner", "", "s:=slices.Clone([][]int{x.a});s[0][0]++", true},
		{"clone replace", "", "s:=slices.Clone([][]int{x.a});s[0]=nil", false},
		{"map clone", "", "m:=maps.Clone(map[int][]int{0:x.a});m[0][0]++", true},
		{"sort", "", "slices.Sort(x.a)", true},
		{"sort alias", "", "f:=slices.Sort[[]int];f(x.a)", true},
		{"sort helper", "", "func(){sort.Ints(x.a)}()", true},
		{"sort clone", "", "slices.Sort(slices.Clone(x.a))", false},
		{"delete", "", "_=slices.Delete(x.a,0,1)", true},
		{"read", "", "_=slices.IsSorted(x.a)", false},
		{"unrelated", "func Sort([]int){}\n", "Sort(x.a)", false},
		{"values", "", "for s:=range slices.Values([][]int{x.a}){s[0]++}", true},
		{"values alias", "", "seq:=slices.Values([][]int{x.a});for s:=range seq{clear(s)}", true},
		{"values read", "", "for s:=range slices.Values([][]int{x.a}){_=s}", false},
		{"all", "", "for _,s:=range slices.All([][]int{x.a}){clear(s)}", true},
		{"backward", "", "for _,s:=range slices.Backward([][]int{x.a}){s[0]++}", true},
		{"chunk", "", "for s:=range slices.Chunk(x.a,1){s[0]++}", true},
		{"map values", "", "for s:=range maps.Values(map[int][]int{0:x.a}){s[0]++}", true},
		{"map all", "", "for _,s:=range maps.All(map[int][]int{0:x.a}){s[0]++}", true},
	} {
		t.Run(tt.name, func(t *testing.T) { checkGuardSource(t, imports+tt.pre+guardedSlice+tt.code+";x.mu.Unlock()", tt.want) })
	}
	checkGuardSource(t, imports+guardedSlice+"for s:=range slices.Values([][]int{x.a}){s[0]++}", false)
	const ptr = "type box struct{mu sync.Mutex; a *int}\n//schedtest:ensures *x.a==1\nfunc(x *box) f(){x.mu.Lock();m:=map[*int]*int{x.a:new(int)};"
	for _, key := range []string{"seq:=maps.Keys(m);for p:=range seq", "for p:=range maps.All(m)", "for p:=range maps.Keys(m)"} {
		checkGuardSource(t, imports+ptr+key+"{(*p)++};x.mu.Unlock()", true)
	}
	checkGuardSource(t, imports+ptr+"for p:=range maps.Values(m){(*p)++};x.mu.Unlock()", false)
}

func TestArrayArgument(t *testing.T) {
	for _, tt := range []struct{ pre, call string }{
		{"func update(s [1][]int){OP}\n", "update([1][]int{x.a})"},
		{"func update[T any](s [1][]T){OP}\n", "u:=update[int];u([1][]int{x.a})"},
		{"type row [1][]int\n", "a:=row{x.a};func(s row){OP}(a)"},
	} {
		src := tt.pre + guardedSlice + tt.call + ";x.mu.Unlock()"
		checkGuard(t, strings.Replace(src, "OP", "s[0]=nil", 1), false)
		checkGuard(t, strings.Replace(src, "OP", "clear(s[0])", 1), true)
	}
}

func TestPromotedInterface(t *testing.T) {
	for _, call := range []string{"h.Release()", "h.drop.Release()", "f:=h.Release;f()", "holder.Release(h)", "f:=(*holder).Release;f(&h)", "func(){ h.Release() }()"} {
		const pre = "type drop interface{ Release() }; type holder struct{drop}; func(x *box)Release(){"
		end := "}\n" + guardedSlice + "x.a[0]++; h:=holder{x};" + call
		checkGuard(t, pre+"x.mu.Unlock()"+end, true)
		checkGuard(t, pre+end, false)
	}
	const writer = "type writer interface{ Write([]int) };type w struct{};func (w) Write(a []int){ a[0]++ };type holder struct{writer}\n"
	checkGuard(t, writer+guardedSlice+"h:=holder{w{}};h.Write(x.a);x.mu.Unlock()", true)
	checkGuard(t, writer+guardedSlice+"h:=holder{w{}};h.Write(nil);x.mu.Unlock()", false)
	const recv = "type writer interface{ Write() };type row []int;func (s row) Write(){ s[0]++ };type holder struct{writer}\n"
	for _, op := range []string{"h.Write()", "holder.Write(h)"} {
		checkGuard(t, recv+guardedSlice+"h:=holder{row(x.a)};"+op+";x.mu.Unlock()", true)
	}
}

func TestVariadicStorage(t *testing.T) {
	for _, tt := range []struct{ pre, call string }{
		{"func update(s ...[]int){OP}\n", "update(x.a)"},
		{"func update[T any](s ...[]T){OP}\n", "u:=update[int];u(x.a)"},
		{"func pair(s []int)([]int,[]int){return nil,s}\nfunc update(s ...[]int){OP}\n", "update(pair(x.a))"},
		{"type updater interface{Update(...[]int)};type w struct{};func(w)Update(s ...[]int){OP}\n", "var i updater=w{};updater.Update(i,x.a)"},
		{"", "func(s ...[]int){OP}(x.a)"},
	} {
		src := tt.pre + guardedSlice + tt.call + ";x.mu.Unlock()"
		checkGuard(t, strings.Replace(src, "OP", "s[len(s)-1]=nil", 1), false)
		checkGuard(t, strings.Replace(src, "OP", "clear(s[len(s)-1])", 1), true)
	}
	const update = "func update(s ...int){clear(s)}\n"
	checkGuard(t, update+guardedSlice+"update(x.a...);x.mu.Unlock()", true)
	checkGuard(t, update+guardedSlice+"update(x.a[0]);x.mu.Unlock()", false)
}

func TestLauncherAliases(t *testing.T) {
	const use = guardedSlice + "x.a[0]++;var wg sync.WaitGroup; start:=wg.Go;"
	for _, call := range []string{"start(x.mu.Unlock)", "f:=start;defer f(x.mu.Unlock)", "func(){start(func(){x.mu.Unlock()})}()", "for range 2{start(x.mu.Unlock)}"} {
		checkGuard(t, use+call, false)
	}
	checkGuard(t, guardedSlice+"x.a[0]++; start:=time.AfterFunc; start(0,x.mu.Unlock)", false)
	checkGuard(t, use+"if x.a==nil{start=func(f func()){f()}}; start(x.mu.Unlock)", true)
	checkGuard(t, "func other()func(func()){return func(f func()){f()}}\n"+use+"if x.a==nil{start=other()}; start(x.mu.Unlock)", true)
}

func TestPointeeWrites(t *testing.T) {
	const pre = "type box struct{mu sync.Mutex;p *int}; type ptr *int;type alias = ptr\nfunc write[T any](p *T,v T){*p=v}\n//schedtest:ensures *x.p==1\nfunc(x *box) f(){x.mu.Lock();"
	for _, tt := range []struct {
		code string
		want bool
	}{
		{"p:=ptr(x.p);(*p)++", true},
		{"p:=alias(x.p);func(){*p=1}()", true},
		{"write(x.p,1)", true},
		{"for _,p:=range []ptr{x.p}{write(p,1)}", true},
		{"p:=x.p;q:=&p;**q=1", true},
		{"p:=x.p;write(&p,nil)", false},
		{"p:=ptr(x.p);p=nil;_=p", false},
		{"p:=x.p;q:=&p;*q=nil", false},
		{"var p *int; q:=&p; *q=x.p", false},
		{"var p *int; q:=&p; *q=x.p; **q=1", true},
		{"a:=&[1]*int{x.p}; *a[0]=1", true},
	} {
		t.Run(tt.code, func(t *testing.T) { checkGuard(t, pre+tt.code+";x.mu.Unlock()", tt.want) })
	}
}

func TestNewValue(t *testing.T) {
	for _, tt := range []struct{ pre, init string }{
		{"", "p:=new(x.a)"},
		{"func save[T any](s T)*T{return new(s)}\n", "p:=save(x.a)"},
		{"", "p:=func()*[]int{return new(x.a)}()"},
		{"type row []int\n", "p:=new(row(x.a))"},
	} {
		src := tt.pre + guardedSlice + tt.init + ";"
		checkGuard(t, src+"*p=nil;x.mu.Unlock()", false)
		checkGuard(t, src+"(*p)[0]++;x.mu.Unlock()", true)
	}
	checkGuard(t, guardedSlice+"p:=new([]int);*p=x.a;clear(*p);x.mu.Unlock()", true)
	checkGuard(t, guardedSlice+"p:=new([1][]int{x.a});clear(p[0]);x.mu.Unlock()", true)
	checkGuard(t, guardedSlice+"p:=new([1][]int{x.a});p[0]=nil;x.mu.Unlock()", false)
	checkGuard(t, guardedSlice+"new:=func([]int)*[]int{return &[]int{1}};clear(*new(x.a));x.mu.Unlock()", false)
	checkGuard(t, guardedSlice+"x.a[0]++;p:=new(x.mu.Unlock);(*p)()", true)
}

const transferImports = "package p\nimport(\"sync\";\"maps\";\"slices\")\nvar _=maps.Clone[map[int]int];var _=slices.Clone[[]int]\n"

func TestCollectionTransfer(t *testing.T) {
	for _, tt := range []struct{ name, pre, init string }{
		{"map copy", "", "a:=make(map[int][]int);maps.Copy(a,map[int][]int{0:x.a})"},
		{"map tuple", "func pair(a map[int][]int,b []int)(map[int][]int,map[int][]int){return a,map[int][]int{0:b}}\n", "a:=map[int][]int{};maps.Copy(pair(a,x.a))"},
		{"sequence tuple", "func pair(b []int)([][]int,func(func([]int)bool)){return nil,func(y func([]int)bool){y(b)}}\n", "a:=slices.AppendSeq(pair(x.a))"},
		{"map insert", "", "a:=make(map[int][]int);seq:=maps.All(map[int][]int{0:x.a});maps.Insert(a,seq)"},
		{"map yield", "", "a:=make(map[int][]int);maps.Insert(a, func(y func(int,[]int)bool){y(0,x.a)})"},
		{"insert", "", "a:=slices.Insert([][]int(nil),0,x.a)"},
		{"insert alias", "", "f:=slices.Insert[[][]int];a:=f(nil,0,x.a)"},
		{"spread", "", "a:=slices.Insert([][]int(nil),0,[][]int{x.a}...)"},
		{"insert destination", "", "a:=make([][]int,1,2);_=slices.Insert(a,0,x.a)"},
		{"replace", "", "a:=slices.Replace([][]int(nil),0,0,x.a)"},
		{"append seq", "", "a:=slices.AppendSeq([][]int(nil),slices.Values([][]int{x.a}))"},
		{"helper", "func seq[T any](s T) func(func(T)bool){return func(y func(T)bool){y(s)}}\n", "a:=slices.AppendSeq([][]int(nil),seq(x.a))"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := transferImports + tt.pre + guardedSlice + tt.init + ";"
			checkGuardSource(t, src+"a[0]=nil;x.mu.Unlock()", false)
			checkGuardSource(t, src+"a[0][0]++;x.mu.Unlock()", true)
		})
	}
	const ptr = "type box struct{mu sync.Mutex;p *int}\n//schedtest:ensures *x.p==1\nfunc(x *box) f(){x.mu.Lock();a:=map[*int]*int{};src:=map[*int]*int{x.p:new(int)};"
	for _, op := range []string{"maps.Copy(a,src)", "maps.Insert(a,maps.All(src))"} {
		checkGuardSource(t, transferImports+ptr+op+";for p:=range a{*p=1};x.mu.Unlock()", true)
		checkGuardSource(t, transferImports+ptr+op+";for _,p:=range a{*p=1};x.mu.Unlock()", false)
	}
}

func TestCollectionConstructor(t *testing.T) {
	for _, tt := range []struct{ name, pre, init string }{
		{"collect", "", "a:=slices.Collect(slices.Values([][]int{x.a}))"},
		{"concat", "", "a:=slices.Concat([][]int{},[][]int{x.a})"},
		{"spread", "", "ss:=[][][]int{{x.a}};a:=slices.Concat(ss...)"},
		{"concat alias", "", "f:=slices.Concat[[][]int];a:=f([][]int{x.a})"},
		{"sort", "", "a:=slices.SortedFunc(slices.Values([][]int{x.a}),func(a,b []int)int{return 0})"},
		{"sort stable", "", "a:=slices.SortedStableFunc(slices.Values([][]int{x.a}),func(a,b []int)int{return 0})"},
		{"collect alias", "", "f:=slices.Collect[[]int];a:=f(func(y func([]int)bool){y(x.a)})"},
		{"collect helper", "func seq[T any](s T) func(func(T)bool){return func(y func(T)bool){y(s)}}\n", "a:=slices.Collect(seq(x.a))"},
		{"map collect", "", "a:=maps.Collect(maps.All(map[int][]int{0:x.a}))"},
		{"map from slice", "", "a:=maps.Collect(slices.All([][]int{x.a}))"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := transferImports + tt.pre + guardedSlice + tt.init + ";"
			checkGuardSource(t, src+"a[0]=nil;x.mu.Unlock()", false)
			checkGuardSource(t, src+"a[0][0]++;x.mu.Unlock()", true)
		})
	}
	for _, init := range []string{"slices.Sorted(slices.Values(x.a))", "slices.Concat(x.a)", "slices.Collect(slices.Values(x.a))"} {
		checkGuardSource(t, transferImports+guardedSlice+"a:="+init+";a[0]++;x.mu.Unlock()", false)
	}
	const ptr = "type box struct{mu sync.Mutex;p *int}\n//schedtest:ensures *x.p==1\nfunc(x *box) f(){x.mu.Lock();a:=maps.Collect(maps.All(map[*int]*int{x.p:new(int)}));"
	checkGuardSource(t, transferImports+ptr+"for p:=range a{*p=1};x.mu.Unlock()", true)
	checkGuardSource(t, transferImports+ptr+"for _,p:=range a{*p=1};x.mu.Unlock()", false)
}

func TestDeepSelections(t *testing.T) {
	const alias = "type alias = []int;func wrap[T any](v T) [][][][]map[int]T {return [][][][]map[int]T{{{{{0:v}}}}}}\n"
	const access = "for _,r:=range wrap(alias(x.a)){p:=&r;func(){(*p)[0][0][0][0]"
	checkGuard(t, alias+guardedSlice+access+"[0]++}()};x.mu.Unlock()", true)
	checkGuard(t, alias+guardedSlice+access+"=nil}()};x.mu.Unlock()", false)
	for _, d := range []int{4, 5, 8, 16} {
		s := "s:=" + strings.Repeat("[]", d+1) + "int" + strings.Repeat("{", d) + "x.a" + strings.Repeat("}", d) + "; s" + strings.Repeat("[0]", d)
		checkGuard(t, guardedSlice+s+"[0]++; x.mu.Unlock()", true)
		checkGuard(t, guardedSlice+s+"=nil; x.mu.Unlock()", false)
	}
}

func TestDeepSelectionLimit(t *testing.T) {
	// Recursive container types can accumulate arbitrarily many selections.
	// An unfinished search must still refuse the unguarded postcondition.
	d := maxSelections + 1
	body := "s:=" + strings.Repeat("[]", d+1) + "int" + strings.Repeat("{", d) + "x.a" + strings.Repeat("}", d) + "; s" + strings.Repeat("[0]", d+1)
	_, err := rewrite(t, "", decls+guardedSlice+body+"++; x.mu.Unlock()}\n")
	if err == nil || !strings.Contains(err.Error(), "ensures reads") {
		t.Fatalf("deep alias escaped guard check: %v", err)
	}
}
