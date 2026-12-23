package compiler

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// syncHead holds the helpers that the random programs share. They hide a
// store or a copy from code that looks at one statement at a time.
const syncHead = `package probe
import ("sync"; "sync/atomic"; "github.com/loov/schedtest")
type holder[T any] struct{ p *T }
func (h holder[T]) set(v T) { *h.p = v }
type condBox struct{ *sync.Cond }
type otherCond sync.Cond
var _ atomic.Bool
func same[T any](v T) T { return v }
func store[T any](p *T, v T) { *p = v }
func clone[T any](p *T) *T { v := *p; return &v }
func swap[T any](p, q *T) { *p, *q = *q, *p }
func do(f func()) { f() }
`

// syncWorld is the shared state of one program. # is the program's number.
const syncWorld = `
type World# struct{ a, b sync.Mutex; rw sync.RWMutex; c sync.Cond; wg sync.WaitGroup; once sync.Once; f func(); N, Ran, Log int }
type outer# struct{ w World# }
type viewer# interface{ view() *World# }
func (w World#) view() *World# { return &w }
func (w *World#) conn() { w.Ran++ }
func (w *World#) other() { w.Ran += 2 }
`

// syncBuilds returns the world that the actors share. LOCK and WRONG are two
// lockers of w.
var syncBuilds = []string{
	`w := &World#{}; w.c.L = LOCK; w.f = sync.OnceFunc(w.conn); EXTRA; return w`,
	`w := new(World#); w.f = sync.OnceFunc(func() { w.Ran++ }); { w := w; w.c.L = LOCK }; EXTRA; return w`,
	`var v World#; w := &v; w.c = sync.Cond{L: LOCK}; do(func() { w.f = sync.OnceFunc(w.conn) }); EXTRA; return w`,
	`w := same(&World#{}); do(func() { w.c.L = LOCK }); w.f = sync.OnceFunc(w.conn); EXTRA; return w`,
	`o := &outer#{}; w := &o.w; w.c.L = LOCK; w.f = sync.OnceFunc(w.conn); EXTRA; return w`,
	`w := &World#{}; *w = World#{c: sync.Cond{L: LOCK}, f: nil}; w.f = sync.OnceFunc(w.conn); EXTRA; return w`,
	`ws := make([]World#, 2); for i := range ws { w := &ws[i]; w.c.L = LOCK; w.f = sync.OnceFunc(w.conn) }; w := &ws[1]; EXTRA; return w`,
}

// syncCopies bind the fields of one world and return a copy of it.
var syncCopies = []string{
	`v := make([]World#, 1); { w := &v[0]; BIND }; v = append(v, World#{}); return &v[0]`,
	`v := make([]World#, 1); { w := &v[0]; BIND }; d := make([]World#, 1); copy(d, v); return &d[0]`,
	`v := make([]World#, 1); { w := &v[0]; BIND }; d := [1]World#(v); return &d[0]`,
	`named := func() (v World#) { w := &v; BIND; return }; v := named(); return &v`,
	`plain := func() World# { v := World#{}; w := &v; BIND; return v }; v := plain(); return &v`,
	`var kept *World#; for v := (World#{}); v.N < 2; v.N++ { if v.N == 0 { w := &v; BIND }; kept = &v }; kept.N = 0; return kept`,
	`v := &World#{}; { w := v; BIND }; ch := make(chan World#, 1); ch <- *v; d := <-ch; return &d`,
	`v := &World#{}; { w := v; BIND }; var i any = *v; d := i.(World#); return &d`,
	`v := &World#{}; { w := v; BIND }; m := map[int]World#{1: *v}; d := m[1]; return &d`,
	`v := struct{ World# }{}; { w := &v.World#; BIND }; d := v; return &d.World#`,
	`type twin struct{ a, b sync.Mutex; rw sync.RWMutex; c sync.Cond; wg sync.WaitGroup; once sync.Once; f func(); N, Ran, Log int }; w := &World#{}; BIND; t := (*twin)(w); t.c.L = &t.b; t.N = 0; return w`,
}

// syncExtras may change what a build bound. Each one is valid Go.
var syncExtras = []string{
	`w.c.L = WRONG`,
	`w.c = sync.Cond{L: WRONG}`,
	`c := &w.c; c.L = WRONG`,
	`func(c *sync.Cond, l sync.Locker) { c.L = l }(&w.c, WRONG)`,
	`store(&w.c, sync.Cond{L: WRONG})`,
	`c := &w.c; store(&c.L, sync.Locker(WRONG))`,
	`holder[sync.Cond]{&w.c}.set(sync.Cond{L: WRONG})`,
	`condBox{&w.c}.L = WRONG`,
	`(*otherCond)(&w.c).L = WRONG`,
	`for _, c := range []*sync.Cond{&w.c} { c.L = WRONG }`,
	`do(func() { store(&w.c, sync.Cond{L: WRONG}) })`,
	`w = clone(w)`,
	`x := *w; w = &x`,
	`x := []World#{*w}; w = &x[0]`,
	`e := outer#{*w}; w = &e.w`,
	`w = w.view()`,
	`w = viewer#(w).view()`,
	`x := &World#{}; swap(x, w); w = x`,
	`w.f = w.other`,
	`w.f = sync.OnceFunc(w.other)`,
	`store(&w.f, func() { w.Ran += 2 })`,
	`p := &w.f; *p = w.other`,
	`var last atomic.Pointer[World#]; last.Store(w); w = last.Load()`,
}

// syncActors are bodies of actors on w. LK, UL name the methods of the lock
// that they hold.
var syncActors = []string{
	`w.LOCKED.LK(); for w.N == 0 { w.c.Wait() }; w.Log = w.Log*8 + ID; w.LOCKED.UL()`,
	`a.Step("start"); w.f(); w.Log = w.Log*8 + ID`,
	`w.LOCKED.LK(); for w.N < 2 { w.c.Wait() }; w.N--; w.Log = w.Log*8 + ID; w.LOCKED.UL()`,
	`w.LOCKED.LK(); w.N++; w.c.Signal(); w.LOCKED.UL()`,
	`w.LOCKED.LK(); w.N += 2; w.c.Broadcast(); w.LOCKED.UL(); w.wg.Done()`,
	`a.Step("start"); w.once.Do(func() { w.N++ }); w.wg.Done()`,
	`w.wg.Wait(); w.LOCKED.LK(); w.Log = w.Log*8 + ID; w.LOCKED.UL()`,
	`w.rw.RLock(); n := w.N; a.Step("read"); w.rw.RUnlock(); w.b.Lock(); w.Log = w.Log*8 + n; w.b.Unlock()`,
	`w.a.Lock(); defer w.a.Unlock(); w.N++; w.f(); w.Log = w.Log*8 + ID`,
}

// syncLocker chooses locker zero for half of the programs.
func syncLocker(r *rand.Rand, n int) int {
	if r.IntN(2) == 0 {
		return 0 // lock a, which most of the extras name
	}
	return 1 + r.IntN(n-1)
}

func TestSyncLocker(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 0))
	var counts [4]int
	for range 6000 {
		counts[syncLocker(r, len(counts))]++
	}
	for i, want := range []int{3000, 1000, 1000, 1000} {
		if counts[i] < want-200 || counts[i] > want+200 {
			t.Fatalf("locker counts %v", counts)
		}
	}
}

// syncProgram writes a random program whose actors share the world that
// build returns. It names its declarations after id.
func syncProgram(r *rand.Rand, id int, build string) string {
	lockers := []struct{ locker, name, lock, unlock string }{
		{"&w.a", "a", "Lock", "Unlock"}, {"&w.b", "b", "Lock", "Unlock"},
		{"&w.rw", "rw", "Lock", "Unlock"}, {"w.rw.RLocker()", "rw", "RLock", "RUnlock"},
	}
	k := syncLocker(r, len(lockers))
	lock, wrong := lockers[k], lockers[(k+1+r.IntN(len(lockers)-1))%len(lockers)]
	var b strings.Builder
	b.WriteString(syncWorld)
	build = strings.Replace(build, "BIND", "w.c.L = LOCK; w.f = sync.OnceFunc(w.conn)", 1)
	fmt.Fprintf(&b, "func build#() *World# { %s }\n", build)
	var directive, setup string
	for i := range 2 + r.IntN(3) {
		// A waiter shows a wrong lock and a call of f a wrong world.
		body := syncActors[r.IntN(len(syncActors))]
		if i < 2 {
			body = syncActors[i]
		}
		fmt.Fprintf(&b, "//schedtest:actor\nfunc Actor#x%d(a *schedtest.Actor, w *World#) { %s }\n", i, strings.ReplaceAll(body, "ID", fmt.Sprint(i+1)))
		directive += fmt.Sprintf(" Actor#x%d", i)
		setup += fmt.Sprintf("s.Go(\"Actor#x%d\", func(a *schedtest.Actor) { Actor#x%[1]d(a, w) }); ", i)
	}
	fmt.Fprintf(&b, "//schedtest:scenario Plan#%s\nfunc Setup#(s *schedtest.Scenario) { w := build#(); w.wg.Add(DONE); %s }\n", directive, setup)
	program := b.String()
	return strings.NewReplacer("#", fmt.Sprint(id), "DONE", fmt.Sprint(strings.Count(program, "wg.Done()")),
		"LOCKED", lock.name, "LK", lock.lock, "UL", lock.unlock, "LOCK", lock.locker, "WRONG", wrong.locker).Replace(program)
}

// FuzzSyncPlans compares generated plans with the interpreter on programs
// that alias, rebind and copy their conditions and OnceFuncs. The generator
// may refuse a program. A plan that it accepts must fail when the
// interpreter does and otherwise end in the same outcomes.
func FuzzSyncPlans(f *testing.F) {
	f.Add(uint64(1))
	f.Add(uint64(2))
	f.Fuzz(func(t *testing.T, seed uint64) {
		if testing.Short() {
			t.Skip("needs go test and the module cache")
		}
		r := rand.New(rand.NewPCG(seed, 0))
		var programs, tests strings.Builder
		accepted := 0
		var builds []string
		plain := func(extra string) string {
			return strings.Replace(syncBuilds[r.IntN(len(syncBuilds))], "EXTRA", extra, 1)
		}
		for range 25 {
			builds = append(builds, plain(""))
		}
		builds = append(builds, syncCopies...)
		for _, extra := range syncExtras {
			builds = append(builds, plain(extra))
		}
		for id, build := range builds {
			program := syncProgram(r, id, build)
			if _, err := compile("actors.go", []byte(syncHead+program)); err != nil {
				if strings.Contains(err.Error(), "undefined") || strings.Contains(err.Error(), "cannot use") {
					t.Fatalf("invalid program: %v\n%s", err, program)
				}
				if id < 25 {
					t.Errorf("refused a plain program: %v\n%s", err, program)
				}
				continue
			}
			accepted++
			programs.WriteString(program)
			fmt.Fprintf(&tests, "{ m := newPlan%[1]d(); m.Initial.World.wg.Add(%[2]d); compare(t, %[1]d, m.Machine, func(s plan%[1]dState) int { return s.World.Log*1000+s.World.N*100+s.World.Ran }, Setup%[1]d) }\n", id, strings.Count(program, "wg.Done()"))
		}
		t.Logf("compared %d of %d programs", accepted, len(builds))
		runProbe(t, syncHead+programs.String(), fmt.Sprintf(syncOracle, tests.String()))
	})
}

const syncOracle = `package probe
import ("fmt"; "maps"; "slices"; "strconv"; "strings"; "testing"; "github.com/loov/schedtest")

// outcomes returns how the program can end: the final data, and whether
// every actor returned.
func outcomes[S comparable](m schedtest.Machine[S], data func(S) int) (map[string]bool, error) {
	ends := map[string]bool{}
	stuck := m.Terminal
	m.Terminal = func(s S) error { ends[fmt.Sprint(data(s), " ", stuck(s) != nil)] = true; return nil }
	_, err := m.Explore(schedtest.Options{})
	return ends, err
}

func compare[S comparable](t *testing.T, id int, plan schedtest.Machine[S], data func(S) int, setup func(*schedtest.Scenario)) {
	model, err := schedtest.ModelConfig{}.Compile(setup)
	if err != nil { t.Errorf("program %%d: %%v", id, err); return }
	field := func(s schedtest.ModelState, name string) int {
		for _, c := range model.Changes(model.Initial, s) {
			if strings.HasSuffix(c.Field, "."+name) { n, err := strconv.Atoi(c.After); if err != nil { panic(err) }; return n }
		}
		return 0
	}
	want, wantErr := outcomes(model, func(s schedtest.ModelState) int { return field(s, "Log")*1000+field(s, "N")*100+field(s, "Ran") })
	got, gotErr := outcomes(plan, data)
	if (gotErr == nil) != (wantErr == nil) {
		t.Errorf("program %%d: plan %%v\nmodel %%v", id, gotErr, wantErr)
	} else if gotErr == nil && !maps.Equal(got, want) {
		t.Errorf("program %%d: plan %%v\nmodel %%v", id, slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
	}
}

func TestPlans(t *testing.T) {
%s}
`
