package contract

import (
	"strings"
	"testing"
)

const storeDecls = `package p
import("sync";"sync/atomic";"container/list";"context";"log";"foreign")
var _ atomic.Int32;var _ list.List;var _ log.Logger;var _ context.Context;var _=foreign.Count
type Store struct{mu sync.Mutex}
type Inner struct{store *Store}
type node struct{next *node;store *Store}
type unrelated struct{next *unrelated;list []*unrelated;err error}
type putter interface{Put()}
var hits int
`

// A package variable can lead to a lock through any number of references.
func TestPackageLockReach(t *testing.T) {
	for _, tt := range []struct{ decl, store string }{
		{"app Store", "(&app)"},
		{"app *Store", "app"},
		{"app struct{store *Store}", "app.store"},
		{"app *struct{store *Store}", "app.store"},
		{"app struct{in *Inner}", "app.in.store"},
		{"app []*Store", "app[0]"},
		{"app []Store", "(&app[0])"},
		{"app [2]*Store", "app[0]"},
		{"app [][]*Store", "app[0][0]"},
		{"app map[string]*Store", "app[\"\"]"},
		{"app map[string][]*Store", "app[\"\"][0]"},
		{"app map[string]Inner", "app[\"\"].store"},
		{"app *node", "app.next.next.store"},
		{"app **Store", "(*app)"},
		{"app any", "app.(*Store)"},
		{"app putter", "app.(*Store)"},
		{"app chan *Store", "(<-app)"},
		{"app atomic.Pointer[Store]", "app.Load()"},
		{"app atomic.Value", "app.Load().(*Store)"},
		{"app sync.Map", "func()*Store{v,_:=app.Load(1);return v.(*Store)}()"},
		{"app sync.Pool", "app.Get().(*Store)"},
		{"app list.List", "app.Front().Value.(*Store)"},
		{"app func()*Store", "app()"},
	} {
		for _, body := range []string{
			"STORE.mu.Lock();hits++;STORE.mu.Unlock()",
			"s:=STORE;s.mu.Lock();hits++;s.mu.Unlock()",
			"s:=STORE;s.mu.Lock();defer s.mu.Unlock();hits++",
			"s:=STORE;hits++;s.unlock()",
			"m:=&STORE.mu;hits++;m.Unlock()",
			"hits++;hook()",
		} {
			body = strings.ReplaceAll(body, "STORE", tt.store)
			if strings.Contains(tt.store, "func()") && strings.HasPrefix(body, "m:=") {
				continue
			}
			t.Run(tt.decl+" "+body, func(t *testing.T) {
				src := storeDecls + "func(s *Store) Put(){};func(s *Store) unlock(){s.mu.Unlock()}\nvar hook func()\nvar " + tt.decl + "\n//schedtest:ensures hits>0\nfunc Hit(){"
				checkGuardSource(t, src+body, true)
				checkGuardSource(t, src+strings.ReplaceAll(body, "hits++", ""), false)
			})
		}
	}
	// No package variable leads to a lock, so nothing can release one.
	for _, decl := range []string{"app *unrelated", "app map[string]unrelated", "app error", "app func(int)error", "app []func(*Store)", "app atomic.Pointer[unrelated]", "app *log.Logger"} {
		t.Run(decl, func(t *testing.T) {
			checkGuardSource(t, storeDecls+"var hook func()\nvar "+decl+"\n//schedtest:ensures hits>0\nfunc Hit(x *Store){x.mu.Lock();hits++;hook();x.mu.Unlock()", false)
		})
	}
}

// The caller of an exported method can use any package variable as the
// receiver, even if this package calls the method on other objects only.
func TestUnknownReceivers(t *testing.T) {
	const put = "s.mu.Lock();hits++;s.mu.Unlock()"
	for _, tt := range []struct {
		decl, fn string // everything up to the body
		body     string
		want     bool
	}{
		{"var Default=&Store{}", "func(s *Store) Put()", put, true},
		{"var Default Store", "func(s *Store) Put()", put, true},
		{"var Default=&Store{}", "func(s *Store) Put()", "s.mu.Lock();defer s.mu.Unlock();hits++", true},
		{"var Default=&Store{}", "func(s *Store) Put()", "s.mu.Lock();hits++;s.unlock()", true},
		{"var Default=&Store{}", "func(s *Store) Put()", "s.mu.Lock();hits++;f:=s.mu.Unlock;f()", true},
		{"var Default=&Store{}", "func(s *Store) Put()", "hits++;l:=&s.mu;func(){l.Unlock()}()", true},
		{"var Default=&Store{}", "func(s *Store) Put()", "for range 2{t:=s;t.mu.Lock();hits++;t.mu.Unlock()}", true},
		{"var Default=&Store{}", "func Put(s *Store)", put, true},
		{"var Default=&Store{}", "func put(s *Store)", put, true},
		{"var Default=&Store{}", "func Put(i Out)", "s:=i.S;" + put, true},
		{"var Default=&Store{}", "func Put(c chan *Store)", "s:=<-c;" + put, true},
		{"var Default=&Store{}", "func Put(l ...*Store)", "s:=l[0];" + put, true},
		{"var Default=&Store{}", "func Put(p any)", "s:=p.(*Store);" + put, true},
		{"var Default=&Store{}", "func Put(get func()*Store)", "s:=get();" + put, true},
		{"var Default=&Store{}", "func Put()", "s:=foreign.Find().(*Store);" + put, true},
		{"var Default Inner", "func Put(s *Store)", put, true},
		{"var Default=map[string][]*Inner{}", "func Put(s *Store)", put, true},
		{"var Default putter", "func(s *Store) Put()", put, true},
		{"var Default any", "func(s *Store) Put()", put, true},
		{"var Default atomic.Pointer[Store]", "func(s *Store) Put()", put, true},
		{"var def=&Store{};func Get()*Store{return def}", "func(s *Store) Put()", put, true},
		{"var def=&Store{};func init(){foreign.Any(def)}", "func(s *Store) Put()", put, true},
		// A container here can hold one.
		{"var Default=&Store{}", "func(o *own) Put()", "s:=o.pool.Get().(*Store);" + put, true},
		{"var Default=&Store{}", "func Put()", "var m sync.Map;m.Store(1,Default);v,_:=m.Load(1);s:=v.(*Store);" + put, true},
		{"var Default=&Store{}", "func Put()", "var p atomic.Pointer[Store];p.Store(Default);s:=p.Load();" + put, true},
		{"var Default=&Store{}", "func Put()", "l:=list.New();l.PushBack(Default);s:=l.Front().Value.(*Store);" + put, true},
		{"var Default=&Store{}", "func Put()", "s:=context.WithValue(context.Background(),1,Default).Value(1).(*Store);" + put, true},
		// Calls here must not hide the ones from elsewhere.
		{"var Default=&Store{};func use(){new(Store).Put()}", "func(s *Store) Put()", put, true},
		{"var Default=&Store{};func use(){Put(new(Store))}", "func Put(s *Store)", put, true},
		{"var Default=&Inner{};func use(){In(&Inner{new(Store)})}", "func In(i *Inner)", "s:=i.store;" + put, true},
		{"var Default=&Store{};func use(){put(&Out{new(Store)})}", "func put(o *Out)", "s:=o.S;" + put, true},
		{"var Default=&Store{};func use(){new(Store).Put()};type wrap struct{Store};var w wrap", "func(s *Store) Put()", put, true},
		{"var Pool=&Gen[int]{};type Gen[T any] struct{mu sync.Mutex;v T}", "func(s *Gen[T]) Put()", put, true},

		{"", "func(s *Store) Put()", put, false},
		{"var mu sync.Mutex", "func(s *Store) Put()", put, false},
		{"var Other struct{mu sync.Mutex}", "func(s *Store) Put()", put, false},
		{"var Default=&unrelated{}", "func(s *Store) Put()", put, false},
		{"var Err error", "func(s *Store) Put()", put, false},
		{"var Default=&Store{}", "func(s *Store) Put()", "s.mu.Lock();s.mu.Unlock()", false},
		{"var Default=&Store{}", "func Put()", "s:=new(Store);" + put, false},
		{"var Default=&Store{}", "func Put()", "var s Store;" + put, false},
		{"var def=&Store{};func use(){put(new(Store))}", "func put(s *Store)", put, false},
		{"var def=&Store{};func use(){(&Store{}).put()}", "func(s *Store) put()", put, false},
		{"var def=&Store{};func use(){put(&Inner{new(Store)})}", "func put(i *Inner)", "s:=i.store;" + put, false},
		{"var def=&Store{};func use(){new(own).Put()}", "func(o *own) Put()", "s:=&o.st;" + put, false},
		{"var other=&unrelated{}", "func(o *own) Put()", "s:=o.pool.Get().(*Store);" + put, false},
		{"var def=&Store{}", "func Put()", "var m sync.Map;m.Store(1,&unrelated{});v,_:=m.Load(1);s:=new(Store);_=v;" + put, false},
		{"var Default=&Store{};func use(){In(&Inner{new(Store)})}", "func In(i *Inner)", "s:=i.store;" + put, false},
	} {
		t.Run(tt.decl+" "+tt.fn+" "+tt.body, func(t *testing.T) {
			src := storeDecls + "type own struct{st Store;pool sync.Pool};type Out struct{S *Store};func(s *Store) unlock(){s.mu.Unlock()}\n" + tt.decl + "\n//schedtest:ensures hits>0\n" + tt.fn + "{"
			checkGuardSource(t, src+tt.body, tt.want)
			if tt.want {
				checkGuardSource(t, src+strings.Replace(tt.body, "hits++", "", 1), false)
			}
		})
	}
}
