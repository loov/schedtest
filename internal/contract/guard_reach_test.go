package contract

import (
	"strings"
	"testing"
)

const storeDecls = `package p
import("sync";"sync/atomic";"container/list";"log";"foreign")
var _ atomic.Int32;var _ list.List;var _ log.Logger;var _=foreign.Count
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
