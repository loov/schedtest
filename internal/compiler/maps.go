package compiler

import (
	"golang.org/x/tools/go/ssa"
)

const tableBudget = 1024

// A head test runs once more than the body. Omit that extra slot only
// when the header cannot insert a key, even through a call.
// A tail test already ran the body on the last trip.
func (edge backEdge) mapTrips() (int, bool) {
	c := edge.counter()
	n, ok := staticIndex(c.limit)
	if !ok || n > tableBudget {
		return n, ok
	}
	n -= c.start
	if c.headTest {
		for _, ins := range edge.head.Instrs {
			switch ins.(type) {
			case *ssa.Phi, *ssa.DebugRef, *ssa.BinOp, *ssa.If:
			default:
				return n + 1, true
			}
		}
	}
	return max(1, n), true
}

// MapLoopTrips bounds the visits to block due to the loop closed by
// tail -> head. An unrelated loop contributes a factor of one.
func MapLoopTrips(tail, head, block *ssa.BasicBlock) (int, bool) {
	edge := backEdge{tail: tail, head: head}
	if !edge.contains(block) {
		return 1, true
	}
	return edge.mapTrips()
}

// EmitTable writes a sorted, comparable map and an optional iterator.
// The caller bounds the number of distinct keys across every schedule.
func EmitTable(line func(string, ...any), t, cursor, k, v string, boolean bool, capacity int) {
	line("type %s struct{n int; keys [%d]%s; values [%d]%s}", t, capacity, k, capacity, v)
	line("func(m *%s)find(k %s)(int,bool){", t, k)
	less := "m.keys[i]<k"
	if boolean {
		less = "!m.keys[i] && k"
	}
	line("i:=0;for i<m.n && %s{i++}", less)
	line("return i,i<m.n && m.keys[i]==k}")
	line("func(m *%s)get(k %s)(v %s,ok bool){", t, k, v)
	line("i,ok:=m.find(k);if ok{v=m.values[i]};return}")
	line("func(m *%s)put(k %s,v %s){", t, k, v)
	line("i,ok:=m.find(k);if !ok{")
	line("m.n++")
	line("copy(m.keys[i+1:m.n],m.keys[i:])")
	line("copy(m.values[i+1:m.n],m.values[i:])")
	line("m.keys[i]=k}")
	line("m.values[i]=v}")
	line("func(m *%s)remove(k %s){", t, k)
	line("i,ok:=m.find(k);if !ok{return}")
	line("m.n--")
	line("copy(m.keys[i:m.n],m.keys[i+1:])")
	line("copy(m.values[i:m.n],m.values[i+1:])")
	// Only the old last slot has become unused. The rest of the
	// reserved capacity is already zero, even on a sparse table.
	line("clear(m.keys[m.n:m.n+1])")
	line("clear(m.values[m.n:m.n+1])}")
	if cursor == "" {
		return
	}
	// Range freezes the key list only. A resumed Next must see the
	// current value of a key and skip keys that have disappeared.
	line("type %s struct{keys [%d]%s; n,i int}", cursor, capacity, k)
	line("func(m *%s)next(it *%s)(ok bool,k %s,v %s){", t, cursor, k, v)
	line("for it.i<it.n{key:=it.keys[it.i];it.i++;if val,found:=m.get(key);found{return true,key,val}};return}")
}
