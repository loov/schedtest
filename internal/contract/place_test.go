package contract

import "testing"

// lockDecls are the types and helpers of TestOldPlaceNames.
const lockDecls = decls + `
type key struct{ a int }
type list struct {
	cur, after *queue
	locks      []sync.Mutex
}

func (l *list) advance()  { l.cur = l.after }
func (l *list) look() int { return l.cur.n }
func (l *list) skip()     { l.advance() }
func (l *list) shard(k string) *queue { return l.cur }
func reset(l *list)       { *l = list{} }
`

// TestOldPlaceNames checks programs with several names for one mutex, and
// names that begin to mean another one.
func TestOldPlaceNames(t *testing.T) {
	checkPlaces(t, lockDecls, namePlaces)
}

// namePlaces are the cases of TestOldPlaceNames.
var namePlaces = []placeTest{
	{name: "copy of a slice", want: "nothing tells which lock", code: `
func f(l *list) {
	locks := l.locks
	locks[0].Lock()
	l.locks[0].Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "part of a slice", want: "nothing tells which lock", code: `
func f(l *list) {
	l.locks[1:][0].Lock()
	l.locks[1].Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "range over a slice", want: "nothing tells which lock", code: `
func f(l *list) {
	for i := range l.locks {
		l.locks[i].Lock()
	}
	l.locks[0].Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "explicit dereference", want: "nothing tells which lock", code: `
func f(q *queue) {
	p := &q.mu
	(*p).Lock()
	q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "locker", want: "nothing tells which lock", code: `
func f(q *queue) {
	var p sync.Locker = &q.mu
	p.Lock()
	q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "read side of a lock", want: "nothing tells which lock", code: `
func f(q *queue) {
	q.rw.RLocker().Lock()
	q.rw.RUnlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "element and its subscript change together", want: "nothing tells which lock", code: `
func f(q *queue, all []*queue, i int) {
	q.mu.Lock()
	all[i], i = q, 1-i
	all[i].mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "mutex around another one", want: "nothing tells which lock", code: `
type outer struct{ q *queue }
func (o outer) Lock()   { o.q.mu.Lock() }
func (o outer) Unlock() { o.q.mu.Unlock() }
func f(o outer, q *queue) {
	o.Lock()
	q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "two keys of a struct type", code: `
func f(m map[key]*queue) {
	m[key{1}].mu.Lock()
	m[key{2}].mu.Lock() // saved
	m[key{1}].mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "one key of a struct type", code: `
func f(m map[key]*queue) { // saved
	m[key{1}].mu.Lock()
	m[key{1}].mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "field that a method changes", want: "nothing tells which lock", code: `
func f(l *list) {
	l.cur.mu.Lock()
	l.advance()
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "field that a method changes through another", want: "nothing tells which lock", code: `
func f(l *list) {
	l.cur.mu.Lock()
	l.skip()
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "field that a call can change", want: "nothing tells which lock", code: `
func f(l *list, next func()) {
	l.cur.mu.Lock()
	next()
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "field that another actor can change", want: "nothing tells which lock", code: `
func f(l *list, done chan int) {
	l.cur.mu.Lock()
	<-done
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "field that a function gets the address of", want: "nothing tells which lock", code: `
func move(q **queue) { *q = (*q).next }
func f(l *list) {
	l.cur.mu.Lock()
	move(&l.cur)
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "struct that a function replaces", want: "nothing tells which lock", code: `
func f(l *list) {
	l.cur.mu.Lock()
	reset(l)
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "struct that a write replaces", want: "nothing tells which lock", code: `
func f(l *list) {
	l.cur.mu.Lock()
	*l = list{cur: l.after}
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "struct variable that a literal assigns", want: "nothing tells which lock", code: `
type holder struct{ q *queue }
func f(q, r *queue) {
	h := holder{q}
	swap := func() { h = holder{r} }
	h.q.mu.Lock()
	swap()
	h.q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "pointer to the pointer", want: "nothing tells which lock", code: `
func f(q, other *queue) {
	p := &q
	q.mu.Lock()
	*p = other
	q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "guard released in between", want: "nothing tells which lock", code: `
func f(l *list, q *queue) {
	q.mu.Lock()
	l.cur.mu.Lock()
	q.mu.Unlock()
	q.mu.Lock()
	l.cur.mu.Unlock()
	q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "call that changes nothing", code: `
func f(l *list) { // saved
	l.cur.mu.Lock()
	l.cur.n = l.look() + len(l.locks)
	l.cur.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "call that changes another field", code: `
func f(l *list, q *queue) { // saved
	q.next.mu.Lock()
	l.advance()
	q.next.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "mutex of a package variable", code: `
var global sync.Mutex
func f(work func(), b []int32) { // saved
	global.Lock()
	work()
	b[0] = 1
	global.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "lock of a condition variable", code: `
func f(q *queue, work func()) { // saved
	q.cond.L.Lock()
	work()
	q.cond.L.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "result of a method", code: `
func f(l *list, k string) { // saved
	l.shard(k).mu.Lock()
	_ = l.look()
	l.shard(k).mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "subscript with a call around a loop", code: `
func f(l *list, k string, xs []int) { // saved
	l.locks[len(k)%4].Lock()
	for i := range xs {
		_ = i
	}
	l.locks[len(k)%4].Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "next lock before the variable moves", code: `
func f(q *queue) {
	q.mu.Lock()
	for q.next != nil {
		q.next.mu.Lock() // saved
		q.mu.Unlock()
		q = q.next
		//schedtest:assert old(1) == 1
	}
	q.mu.Unlock()
}`},
	{name: "released after the variable moves", code: `
func f(q *queue) { // saved
	q.mu.Lock()
	first, second := q, q.next
	q, second = second, q
	first.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "dereferenced and not", code: `
func f(p *sync.Mutex, q *queue) { // saved
	p.Lock()
	(*p).Unlock()
	q.mu.Lock()
	(&(*q).mu).Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "variable of a type switch", want: "is not held on every path", code: `
func f(all []any) {
	for _, x := range all {
		switch q := x.(type) {
		case *queue:
			q.mu.Unlock()
			q.mu.Lock()
		}
	}
	//schedtest:assert old(1) == 1
}`},
}
