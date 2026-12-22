package modeltest

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// laneAsymmetric lists what tells the workers apart, by who does it. A reader
// keeps something over a step and checks it later. A worker checks a condition
// when it took its first step before the others. The third part of an entry runs
// during setup, and the last one is what the workers do.
var laneAsymmetric = map[string][][4]string{
	"reader": {
		{"x := 0; for i := range slots { x += weights[i] * slots[i].n }", "x == 5"},
		{"x := 0; for i := range slots { if slots[i].n > 0 { x = weights[i] } }", "x == 5"},
		{"var b strings.Builder; for i := range slots { if slots[i].n > 0 { b.WriteString(\"1\") } else { b.WriteString(\"0\") } }", "b.String() == \"001\""},
		{"var b strings.Builder; for i := range slots { b.WriteByte('0' + byte(slots[i].n)) }", "b.String() == \"001\""},
		{"b := &strings.Builder{}; for i := range slots { b.WriteByte('0' + byte(slots[i].n)) }; x := b.String()", "x == \"001\""},
		{"x := fmt.Sprint(slots[0].n, slots[1].n, slots[2].n)", "x == \"0 0 1\""},
		{"x := fmt.Sprintf(\"%d%d%d\", slots[0].n, slots[1].n, slots[2].n)", "x == \"001\""},
		{"x := fmt.Errorf(\"%d%d%d\", slots[0].n, slots[1].n, slots[2].n)", "x.Error() == \"001\""},
		{"x := [3]int{slots[0].n, slots[1].n, slots[2].n}", "x[2] > 0"},
		{"x := []int{slots[0].n, slots[1].n, slots[2].n}", "x[2] > 0"},
		{"x := struct{ a, b, c int }{slots[0].n, slots[1].n, slots[2].n}", "x.c > 0"},
		{"x := &trio{slots[0].n, slots[1].n, slots[2].n}", "x.c > 0"},
		{"x := new([3]int); x[0], x[1], x[2] = slots[0].n, slots[1].n, slots[2].n", "x[2] > 0"},
		{"x := trioOf(slots)", "x.c > 0"},
		{"x := trioAt(slots)", "x.c > 0"},
		{"x := threeOf(slots)", "x[2] > 0"},
		{"c := &acc{}; for i := range slots { if slots[i].n > 0 { c.push(1) } else { c.push(0) } }", "c.n == 1"},
		{"c := &acc{}; for i := range slots { if slots[i].n > 0 { c.one() } else { c.zero() } }", "c.n == 1"},
		{"var c acc; for i := range slots { if slots[i].n > 0 { c.one() } else { c.zero() } }", "c.n == 1"},
		{"x := 0; add := func(k int) { x = 2*x + k }; for i := range slots { if slots[i].n > 0 { add(1) } else { add(0) } }", "x == 1"},
		{"x := 0; one, zero := func() { x = 2*x + 1 }, func() { x = 2 * x }; for i := range slots { if slots[i].n > 0 { one() } else { zero() } }", "x == 1"},
		{"c := &stack{}; for i := range slots { c.push(slots[i].n) }", "c.v[2] == 1"},
		{"c := &stack{}; for i := range slots { if slots[i].n > 0 { c.push(1) } else { c.push(0) } }", "c.v[2] == 1"},
		{"for i := range slots { if slots[i].n > 0 { push(&shared[0], 1) } else { push(&shared[0], 0) } }", "shared[0] == 1"},
		{"for i := range slots { if slots[i].n > 0 { note(shared) }; shared[0]++ }", "shared[1] == 2"},
		{"for i := range slots { if slots[i].n > 0 { note(shared) }; inc(shared) }", "shared[1] == 2"},
		{"c := &pair{}; for i := range slots { if slots[i].n > 0 { c.note() }; c.inc() }", "c.b == 2"},
		{"x := 0; func() { for _, p := range ptrs { if p.n > 0 { defer func() { x = 2*x + 1 }() } else { defer func() { x = 2 * x }() } } }()", "x == 4"},
		{"var x *slot; for i := range slots { if slots[i].n > 0 { x = &slots[i] } }", "x == &slots[2]"},
	},
	"reader of setup data": {
		{"x := box.g.val()", "x == 1", "box := conf{g: &slots[2]}"},
		{"c := box; x := c.g.val()", "x == 1", "box := conf{g: &slots[2]}"},
		{"x := box()", "x == 1", "box := conf{g: &slots[2]}.read"},
		{"x := box()", "x == 1", "var g getter = &slots[2]; box := g.val"},
		{"x := box[\"c\"].val()", "x == 1", "box := map[string]getter{\"c\": &slots[2]}"},
		{"x := box.a.(*slot).n", "x == 1", "box := &conf{a: &slots[2]}"},
		{"x := box.a.([3]*slot)[2].n", "x == 1", "box := &conf{a: [3]*slot{&slots[0], &slots[1], &slots[2]}}"},
		{"c := box; x := c[2].n", "x == 1", "box := [3]*slot{&slots[0], &slots[1], &slots[2]}"},
		{"g := <-box; x := g.val()", "x == 1", "box := make(chan getter, 1); box <- &slots[2]"},
		{"x := 0; select { case g := <-box: x = g.val(); default: }", "x == 1", "box := make(chan getter, 1); box <- &slots[2]"},
		{"x := box.Load().n", "x == 1", "var box atomic.Pointer[slot]; box.Store(&slots[2])"},
		{"x := box.Load().(*slot).n", "x == 1", "var box atomic.Value; box.Store(&slots[2])"},
		{"x := 1", "x == 1 && func() bool { for i := range slots { if slots[i].n > 0 { return i == 2 } }; return false }()", ""},
		{"x := 1", "x == 1 && func() bool { for i := range slots { if slots[i].n > 0 && weights[i] == 5 { return true } }; return false }()", ""},
	},
	"reader alone": {
		// The counter of a loop also selects something in the slot.
		{"x := 0; for i := range slots { x += slots[i].row[i] }", "x == 1 && total(ptrs) == 1", "", "slots[id].row[2] = 1"},
		{"x := 0; for i := range slots { p := &slots[i]; if p.row[i] > 0 { x = 1 } }", "x == 1 && total(ptrs) == 1", "", "slots[id].row[2] = 1"},
		{"x := 0; for i := range slots { r := slots[i].row[:]; x = max(x, r[i]) }", "x == 1 && total(ptrs) == 1", "", "slots[id].row[2] = 1"},
		{"for i := range slots { slots[i].row[i] += slots[i].n }; x := 0; for i := range slots { x += slots[i].row[2] }", "x == 1 && total(ptrs) == 1"},
		// An invariant for each slot looks at another slot later.
		{"if total(ptrs) == 0 { set[0](); set[1](); moved = true }", "false", "var set []func(); moved := false; for i := range slots { j := i; set = append(set, func() { j = 2 }); s.Invariant(func() bool { return slots[j].n < 1 || total(ptrs) != 1 || !moved }) }"},
		{"if total(ptrs) == 0 { *set[0], *set[1], moved = 2, 2, true }", "false", "var set []*int; moved := false; for i := range slots { j := i; set = append(set, &j); s.Invariant(func() bool { return slots[j].n < 1 || total(ptrs) != 1 || !moved }) }"},
		{"if total(ptrs) == 0 { set[0](); set[1](); moved = true }", "false", "var set []func(); moved := false; for i := range slots { p, q := &slots[i], &slots[2]; set = append(set, func() { p = q }); s.Invariant(func() bool { return p.n < 1 || total(ptrs) != 1 || !moved }) }"},
		{"g := f; f = nil; f = g", "false", "f := func(p *slot) bool { return p.n == 0 || p != &slots[2] || total(ptrs) != 1 }; for i := range slots { s.Invariant(func() bool { return f == nil || f(&slots[i]) }) }"},
		{"x := make([]slot, 3); copy(x, slots)", "x[2].n == 1 && total(ptrs) == 1"},
		{"x := append([]slot{{}}, slots...)", "x[3].n == 1 && total(ptrs) == 1"},
		// It takes a step while it holds something else than a value.
		{"if slots[2].n == 1 && total(ptrs) == 1 { <-box; panic(\"asymmetric\") }", "false", "box := make(chan int, 1); box <- 1"},
		{"func() { defer func(v int) { if v == 1 && total(ptrs) == 1 { panic(\"asymmetric\") } }(slots[2].n); mu.Unlock(); a.Step(\"in\"); mu.Lock() }()", "false"},
		{"if slots[2].n == 1 && total(ptrs) == 1 { mu.Unlock(); a.Step(\"in\"); panic(\"asymmetric\") }", "false"},
		{"s := any(slots).([]slot); for i := 2; i >= 0; i-- { if s[i].n == 1 && total(ptrs) == 1 && i == 0 { panic(\"asymmetric\") }; mu.Unlock(); a.Step(\"in\"); mu.Lock() }", "false"},
		{"visit := func() { if slots[*box].n == 1 && total(ptrs) == 1 && *box == 2 { panic(\"asymmetric\") }; *box++; mu.Unlock(); a.Step(\"in\"); mu.Lock() }; visit(); visit(); visit()", "false", "box := new(int)"},
		{"p := &slots[1]; if shared[0] == 0 { p = &slots[2] }; x := p.n", "x == 1 && total(ptrs) == 1"},
		{"var e any = &slots[2]; x := e.(*slot).n", "x == 1 && total(ptrs) == 1"},
		{"for i := range 3 { p := <-box; if i == 2 && p.n == 1 && total(ptrs) == 1 { panic(\"asymmetric\") } }", "false", "box := make(chan *slot, 3); box <- &slots[0]; box <- &slots[1]; box <- &slots[2]"},
		{"x := box[a.Choose(\"i\", 3)].n", "x == 1 && total(ptrs) == 1", "box := []*slot{&slots[2], &slots[2], &slots[2]}"},
		{"s := box; for i := 0; i < 3 && s != nil; i++ { if s[i].n == 1 && total(ptrs) == 1 && i == 2 { panic(\"asymmetric\") }; mu.Unlock(); a.Step(\"in\"); mu.Lock() }", "false", "var box []slot", "mu.Lock(); box = slots; mu.Unlock()"},
		{"x := box.n; if total(ptrs) == 3 { box = nil }", "x == 1 && total(ptrs) == 1", "box := &slots[2]"},
		{"x := 0; if p, ok := box.([3]*slot); ok { x = p[2].n }; if total(ptrs) == 3 { box = nil }", "x == 1 && total(ptrs) == 1", "var box any = [3]*slot{&slots[0], &slots[1], &slots[2]}"},
		{"p := &box[0]; if shared[0] == 0 { p = &box[1] }; x := (*p).n", "x == 1 && total(ptrs) == 1", "box := []*slot{&slots[1], &slots[2]}"},
		{"go func() { shared[2] = 1 }(); if slots[2].n == 1 && total(ptrs) == 1 { go func() {}(); panic(\"asymmetric\") }", "false"},
		{"x := slots[2].n; go func() {}(); if x == 1 && total(ptrs) == 1 { panic(\"asymmetric\") }", "false"},
		// A table outside the lanes has something for each position.
		{"i := a.Choose(\"i\", 3); x := box[i].w * box[i].p.n", "x == 5 && total(ptrs) == 1", "type P struct{ p *slot; w int }; box := []P{{&slots[0], 0}, {&slots[1], 2}, {&slots[2], 5}}"},
		{"x := 0; for i := range box { x += box[i].p.n * box[i].w }", "x == 5 && total(ptrs) == 1", "type P struct{ p *slot; w int }; box := []P{{&slots[0], 0}, {&slots[1], 2}, {&slots[2], 5}}"},
		{"x := 0; for _, e := range box { x += e.p.n * e.w }", "x == 5 && total(ptrs) == 1", "type P struct{ p *slot; w int }; box := []P{{&slots[0], 0}, {&slots[1], 2}, {&slots[2], 5}}"},
		{"i := a.Choose(\"i\", 3); x := box[i].w * (box[i].p.n+1)", "x == 10 && total(ptrs) == 1", "type P struct{ p *slot; w int }; box := []P{{&slots[0], 0}, {&slots[1], 2}, {&slots[2], 5}}"},
		{"if total(ptrs) == 0 { box[0], box[1] = box[1], box[0] }; x := 0; for i := range slots { if box[i] == &slots[i] { x += slots[i].n } }", "x == 1 && total(ptrs) == 1", "box := []*slot{&slots[0], &slots[1], &slots[2]}"},
		{"i := a.Choose(\"i\", 3); x := box[i].p.n; y := box[i].w[total(ptrs) / 9]", "y == 1 && x == 1 && total(ptrs) == 1", "type P struct{ w [2]int; p *slot }; box := []P{{p: &slots[0]}, {p: &slots[1]}, {[2]int{1, 1}, &slots[2]}}"},
		{"i := a.Choose(\"i\", 3); x := box[i].p.n; y := len(box[i].m)", "y == 1 && x == 1 && total(ptrs) == 1", "type P struct{ m map[int]int; p *slot }; box := []P{{nil, &slots[0]}, {nil, &slots[1]}, {map[int]int{1: 1}, &slots[2]}}"},
		{"x := 0; for i := range box { x += box[i].p.n * box[i].w }", "x == 5 && total(ptrs) == 1", "type P struct{ p *slot; w int }; box := []*P{{&slots[0], 0}, {&slots[1], 2}, {&slots[2], 5}}"},
		{"x := 0; k := total(ptrs) % 2; for i := range box { x += box[i].p.n * box[i].w[k] }", "x == 5 && total(ptrs) == 1", "type P struct{ p *slot; w [2]int }; box := []*P{{&slots[0], [2]int{}}, {&slots[1], [2]int{}}, {&slots[2], [2]int{5, 5}}}"},
		{"x := 0; for i := range box { if box[i].p.n > 0 { x = box[i].w } }", "x == 5 && total(ptrs) == 1", "type P struct{ p *slot; w int }; box := []*P{{&slots[0], 0}, {&slots[1], 2}, {&slots[2], 5}}"},
		{"x := 0; for i := range box { x += box[i].p.n * len(box[i].w) }", "x == 2 && total(ptrs) == 1", "type P struct{ p *slot; w string }; box := []*P{{&slots[0], \"\"}, {&slots[1], \"\"}, {&slots[2], \"zz\"}}"},
		{"for i := range slots { slots[i].m = 0 }; x, y := 0, total(ptrs); for i := range box { x += *box[i] }", "x == 0 && y == 1", "box := []*int{&slots[0].n, &slots[1].n, &slots[2].m}"},
		{"i := a.Choose(\"i\", 3); x := *box[i]; y := slots[i].n - slots[i].m", "x == 0 && y == 1 && total(ptrs) == 1", "box := []*int{&slots[0].n, &slots[1].n, &slots[2].m}"},
		{"x := 0; for i := range box { x += box[i].(P).w * box[i].(P).p.n }", "x == 5 && total(ptrs) == 1", "type P struct{ p *slot; w int }; box := []any{P{&slots[0], 0}, P{&slots[1], 1}, P{&slots[2], 5}}"},
		{"q := box[a.Choose(\"i\", 3)].(P); x := q.w * q.p.n", "x == 5 && total(ptrs) == 1", "type P struct{ p *slot; w int }; box := []any{P{&slots[0], 0}, P{&slots[1], 1}, P{&slots[2], 5}}"},
		{"x, y := 0, total(ptrs); for i := range box { if p, ok := box[i].(*slot); ok { x += p.n } }", "x == 0 && y == 1", "box := []any{&slots[0], &slots[1], slots[2:]}"},
		{"i := a.Choose(\"i\", 3); x := len(box[i]); y := slots[i].n", "x == 0 && y == 1 && total(ptrs) == 1", "box := [][]slot{slots[:1], slots[1:2], slots[2:2:3]}"},
		{"i := a.Choose(\"i\", 3); x := wt(box[i]) * slots[i].n", "x == 5 && total(ptrs) == 1", "type P struct{ p *slot; w int }; wt := func(q *P) int { return q.w }; box := []*P{{&slots[0], 0}, {&slots[1], 1}, {&slots[2], 5}}"},
		{"i := a.Choose(\"i\", 3); q := box[i]; if total(ptrs) > 9 { q = nil }; x := q.w * slots[i].n", "x == 5 && total(ptrs) == 1", "type P struct{ p *slot; w int }; box := []*P{{&slots[0], 0}, {&slots[1], 1}, {&slots[2], 5}}"},
		{"i := a.Choose(\"i\", 3); var e any = &box[i]; x := e.(*P).w * slots[i].n", "x == 5 && total(ptrs) == 1", "type P struct{ p *slot; w int }; box := []P{{&slots[0], 0}, {&slots[1], 1}, {&slots[2], 5}}"},
		{"i := a.Choose(\"i\", 3); var e struct{ q *P }; e.q = &box[i]; x := e.q.w * slots[i].n", "x == 5 && total(ptrs) == 1", "type P struct{ p *slot; w int }; box := []P{{&slots[0], 0}, {&slots[1], 1}, {&slots[2], 5}}"},
		{"x := 0; for i := range slots { q := &box[i]; if slots[i].n > 9 { q = nil }; x += q.w * slots[i].n }", "x == 5 && total(ptrs) == 1", "type P struct{ p *slot; w int }; box := []P{{&slots[0], 0}, {&slots[1], 1}, {&slots[2], 5}}"},
		{"i := a.Choose(\"i\", 3); q := *(*box[i].q); x := q.w * slots[i].n", "x == 5 && total(ptrs) == 1", "type leaf struct{ p *slot; w int }; type entry struct{ p *slot; q **leaf }; l := []*leaf{{&slots[0], 0}, {&slots[1], 0}, {&slots[2], 5}}; box := []entry{{&slots[0], &l[0]}, {&slots[1], &l[1]}, {&slots[2], &l[2]}}"},
		{"i := a.Choose(\"i\", 3); x := box[i].w * slots[i].n", "x == 5 && total(ptrs) == 1", "type entry struct{ p *slot; w int }; box := []entry{{&slots[0], 0}, {&slots[0], 0}, {&slots[2], 5}}"},
		{"if total(ptrs) == 0 { shared[2] = 5 }; mu.Unlock(); a.Step(\"in\"); mu.Lock(); x := 0; for i := range slots { x += shared[i] * slots[i].n }", "x == 5 && total(ptrs) == 1"},
		// It changes a lane or something shared by position.
		{"if total(ptrs) == 1 { slots[2].m = 7 }", "marked(ptrs) == 1 && total(ptrs) == 1"},
		{"if slots[2].n > 0 { shared[0] = 1 }", "shared[0] == 1 && total(ptrs) == 1"},
		{"m := map[int]int{}; m[0] = slots[2].n", "m[0] == 1 && total(ptrs) == 1"},
		{"if total(ptrs) == 1 { mark(&slots[2]) }", "marked(ptrs) == 1 && total(ptrs) == 1"},
		{"var f marker = pair{}; if total(ptrs) == 1 { f.mark(&slots[2]) }", "marked(ptrs) == 1 && total(ptrs) == 1"},
		{"for i := range slots { if slots[i].n > 0 { slots[i].m = 7 + i } }", "marked(ptrs) == 1 && total(ptrs) == 1"},
		{"if owner != nil && total(ptrs) == 1 { for i := range slots { slots[i].n += owner.n } }", "total(ptrs) == 4 && shared[2] == 1", "", "mu.Lock(); shared[2]++; if owner == nil { owner = &slots[id] }; mu.Unlock()"},
		// It loses track of where a pointer or a number comes from.
		{"x := 0; if box != nil { x = box.c.n }", "x == 1 && total(ptrs) == 1", "type tri struct{ a, b, c *slot }; all := &tri{&slots[0], &slots[1], &slots[2]}; var box *tri", "mu.Lock(); box = all; mu.Unlock()"},
		{"var g getter = ptrs[2]; x := g.val()", "x == 1 && total(ptrs) == 1"},
		{"x := 0; for n := box; n != nil; n = n.next { x = 2*x + n.s.n }", "x == 1 && total(ptrs) == 1", "box := &node{&slots[0], &node{&slots[1], &node{&slots[2], nil}}}"},
		{"i := a.Choose(\"i\", 3); x := slots[i].n; bad := i == 2", "bad && x == 1 && total(ptrs) == 1"},
		{"i := a.Choose(\"i\", 3); x := slots[i].n; k := i + 1", "k == 3 && x == 1 && total(ptrs) == 1"},
		{"p := &slots[a.Choose(\"i\", 3)]; x := p.n; bad := p == &slots[2]", "bad && x == 1 && total(ptrs) == 1"},
		{"x := 0; for _, p := range box { x += p.n }", "x == 1 && total(ptrs) == 1", "box := []*slot{&slots[0], &slots[0], &slots[1]}"},
		{"x := 0; if lead != nil { x = lead.Index() }", "x == 2 && total(ptrs) == 1", "", "mu.Lock(); lead = a; mu.Unlock()"},
		{"x := slots[0].n + slots[1].n; for i := range slots { slots[i].n *= 3 }; x += slots[2].n; for i := range slots { slots[i].n /= 3 }", "x == 3 && total(ptrs) == 1"},
		{"x := slots[0].n + slots[1].n; triple(slots); x += slots[2].n", "x == 3 && total(ptrs) == 3"},
		{"x, y := slots[0].n + slots[1].n, total(ptrs)", "x == 0 && y == 1"},
		{"x, y := slots[0].n + slots[1].n + slots[2].m, total(ptrs)", "x == 0 && y == 1"},
		// It checks one position, or fails for one, within a step.
		{"", "false", "s.Invariant(func() bool { return slots[2].n == 0 || total(ptrs) != 1 })"},
		{"", "false", "s.Invariant(func() bool { return 4*slots[0].n+2*slots[1].n+slots[2].n != 1 })"},
		{"", "false", "chk := func(v int) bool { return v != 1 }; s.Invariant(func() bool { return chk(4*slots[0].n+2*slots[1].n+slots[2].n) })"},
		{"", "false", "for i := range ptrs { s.Invariant(func() bool { return i != 2 || slots[i].n == 0 || total(ptrs) != 1 }) }"},
		{"if total(ptrs) == 1 { w := make([]int, 2); k := slots[2].n * 2; _ = w[k] }", "false"},
		{"if total(ptrs) == 1 { w := make([]int, 2); w[slots[2].n*2] = 1 }", "false"},
		{"if total(ptrs) == 1 { k := slots[2].n * 9; _ = make([]int, 2)[k:] }", "false"},
		{"if total(ptrs) == 1 { k := 1 - slots[2].n; _ = 1 / k }", "false"},
		{"if total(ptrs) == 1 { k := -slots[2].n; _ = make([]int, k) }", "false"},
		{"if total(ptrs) == 1 { k := -slots[2].n; _ = 1 << k }", "false"},
		{"if total(ptrs) == 1 { f(slots[2].n) }", "false", "f := func(v int) { if v == 1 { panic(\"x\") } }"},
		{"if total(ptrs) == 1 { var e [2]*int; e[0] = new(int); _ = *e[slots[2].n] }", "false"},
		{"if total(ptrs) == 1 { k := slots[2].n; if [2]bool{false, true}[k] { panic(\"x\") } }", "false"},
		{"if total(ptrs) == 1 { for range slots[2].n { panic(\"x\") } }", "false"},
		{"if total(ptrs) == 1 { switch slots[2].n { case 1: panic(\"x\") } }", "false"},
		{"y := total(ptrs) == 1; p := &slots[a.Choose(\"i\", 3)]; if y && p == &slots[2] && p.n == 1 { panic(\"x\") }", "false"},
		{"y := total(ptrs) == 1; i := a.Choose(\"i\", 3); var w [2]int; if y && slots[i].n == 1 { w[i] = 1 }", "false"},
		{"if total(ptrs) == 1 { *m[slots[2].n]++ }", "false", "m := map[int]*int{0: new(int)}"},
		{"", "false", "chk := func() bool { for i := range slots { if i == 2 && slots[i].n == 1 && total(ptrs) == 1 { return false } }; return true }; s.Invariant(chk)"},
		{"", "false", "wt := []int{1, 1, 5}; s.Invariant(func() bool { x := 0; for i := range slots { x += wt[i] * slots[i].n }; return x != 5 || total(ptrs) != 1 })"},
		{"if total(ptrs) == 1 { _ = *box[slots[2].n] }", "false", "box := map[int]*int{0: new(int)}"},
		{"if total(ptrs) == 1 { *box[slots[2].n] = 1 }", "false", "box := map[int]*int{0: new(int)}"},
		{"if total(ptrs) == 1 { _ = box[slots[2].n].n }", "false", "box := map[int]*slot{0: new(slot)}"},
		{"if total(ptrs) == 1 { _ = strings.Repeat(\"x\", -slots[2].n) }", "false"},
		// It selects a lane with a value that it put together itself.
		{"x := 0; for i := 0; i < 3; i++ { var p *slot; switch i { case 0: p = &slots[0]; case 1: p = &slots[1]; default: p = &slots[2] }; x = 2*x + p.n }", "x == 1"},
		{"x := 0; for i := 0; i < 3; i++ { p := &slots[0]; if i == 1 { p = &slots[1] }; if i == 2 { p = &slots[2] }; x = 2*x + p.n }", "x == 1"},
		{"x := 0; for i := 0; i < 3; i++ { k := 0; if i == 1 { k = 1 }; if i == 2 { k = 2 }; x = 2*x + slots[k].n }", "x == 1"},
		{"l := map[int]*slot{0: &slots[0], 1: &slots[1], 2: &slots[2]}; x := 0; for i := 0; i < 3; i++ { x = 2*x + l[i].n }", "x == 1"},
		{"x := 0; for i := 0; i < 3; i++ { x = 2*x + get()[i].n }", "x == 1", "get := func() [3]*slot { return [3]*slot{&slots[0], &slots[1], &slots[2]} }"},
		{"x := 0; for i := 0; i < 3; i++ { x = 2*x + pick(i).n }", "x == 1", "pick := func(i int) *slot { switch i { case 0: return &slots[0]; case 1: return &slots[1] }; return &slots[2] }"},
		{"var p *slot; x := 0; for i := 0; i < 3; i++ { f := func() { p = &slots[1] }; if i == 0 { p = &slots[0] } else if i == 1 { f() } else { p = &slots[2] }; x = 2*x + p.n }", "x == 1"},
		{"x := 0; add := func(p *slot) { x = 2*x + p.n }; add(&slots[0]); add(&slots[1]); add(&slots[2])", "x == 1"},
		{"x := 0; add := func(ps ...*slot) { for _, p := range ps { x = 2*x + p.n } }; add(&slots[0], &slots[1], &slots[2])", "x == 1"},
		{"x := 0; q := []getter{&slots[0], &slots[1], &slots[2]}; for _, p := range q { x = 2*x + p.val() }", "x == 1"},
		{"x := 0; q := []struct{ p *slot; w int }{{&slots[0], 1}, {&slots[1], 2}, {&slots[2], 4}}; for _, p := range q { x += p.w * p.p.n }", "x == 4"},
		{"x := 0; q := []*slot{&slots[2], &slots[1], &slots[0]}; for _, p := range q { x = 2*x + p.n }", "x == 4"},
		{"x := 0; q := []*int{&slots[0].n, &slots[1].n, &slots[2].n}; for _, p := range q { x = 2*x + *p }", "x == 1"},
		{"x := 0; q := [][]slot{slots[:1], slots[1:2], slots[2:]}; for _, p := range q { x = 2*x + p[0].n }", "x == 1"},
		{"x := 0; q := []int{2, 1, 0}; for _, i := range q { x = 2*x + slots[i].n }", "x == 4"},
		{"x := 0; q := []func() int{slots[0].val, slots[1].val, slots[2].val}; for _, f := range q { x = 2*x + f() }", "x == 1"},
		{"x := 0; q := []*slot{&slots[0], &slots[1], &slots[2]}; for len(q) > 0 { x = 2*x + q[0].n; q = q[1:] }", "x == 1"},
		{"x := 0; l := &node{&slots[0], &node{&slots[1], &node{&slots[2], nil}}}; for p := l; p != nil; p = p.next { x = 2*x + p.s.n }", "x == 1"},
		{"x := 0; l := []*slot{}; l = append(l, &slots[0], &slots[1], &slots[2]); for _, p := range l { x = 2*x + p.n }", "x == 1"},
		{"x := 0; l := []*slot{}; l = append(l, &slots[0]); l = append(l, &slots[1]); l = append(l, &slots[2]); for _, p := range l { x = 2*x + p.n }", "x == 1"},
		{"x := 0; l := make([]*slot, 3); l[0], l[1], l[2] = &slots[0], &slots[1], &slots[2]; for _, p := range l { x = 2*x + p.n }", "x == 1"},
		{"x := 0; c := make(chan *slot, 3); c <- &slots[0]; c <- &slots[1]; c <- &slots[2]; close(c); for p := range c { x = 2*x + p.n }", "x == 1"},
		{"x := 0; p, q := &slots[0], &slots[1]; for range 3 { x = 2*x + p.n; p, q = q, &slots[2] }", "x == 1"},
		{"x := fold([]*slot{&slots[0], &slots[1], &slots[2]})", "x == 1", "fold := func(l []*slot) (x int) { for _, p := range l { x = 2*x + p.n }; return x }"},
		{"x := rec([]*slot{&slots[0], &slots[1], &slots[2]}, 0)", "x == 1", "var rec func(l []*slot, x int) int; rec = func(l []*slot, x int) int { if len(l) == 0 { return x }; return rec(l[1:], 2*x+l[0].n) }"},
		{"kept = []*slot{&slots[0], &slots[1], &slots[2]}; x := 0; for _, p := range kept { x = 2*x + p.n }", "x == 1", "var kept []*slot"},
		{"kept = []*slot{&slots[0], &slots[1], &slots[2]}", "kept[2].n == 1", "var kept []*slot"},
		{"kept = &slots[2]", "kept.n == 1", "var kept *slot"},
		{"box[\"a\"] = []*slot{&slots[0], &slots[1], &slots[2]}; x := 0; for _, p := range box[\"a\"] { x = 2*x + p.n }", "x == 1", "box := map[string][]*slot{}"},
		{"l := []*slot{&slots[0], &slots[1], &slots[2]}; x := 0; slices.Reverse(l); for _, p := range l { x = 2*x + p.n }", "x == 4"},
		{"l := []*slot{&slots[0], &slots[1], &slots[2]}; x := 0; mu.Unlock(); a.Step(\"in\"); mu.Lock(); for _, p := range l { x = 2*x + p.n }", "x == 1"},
		{"l := []*slot{&slots[0], &slots[1], &slots[2]}; x := 0; mu.Unlock(); for _, p := range l { mu.Lock(); x += p.n; mu.Unlock() }; mu.Lock()", "x == 0 && total(ptrs) == 1"},
		{"l := [3]*slot{&slots[0], &slots[1], &slots[2]}; m := l; x := 0; for i := 0; i < 3; i++ { x = 2*x + m[i].n }", "x == 1"},
		{"l := [][]*slot{{&slots[0]}, {&slots[1]}, {&slots[2]}}; x := 0; for _, m := range l { x = 2*x + m[0].n }", "x == 1"},
		{"l := []*node{{&slots[0], nil}, {&slots[1], nil}, {&slots[2], nil}}; x := 0; for _, m := range l { x = 2*x + m.s.n }", "x == 1"},
		{"l := []*node{a0, a1, a2}; x := 0; for _, m := range l { x = 2*x + m.s.n }", "x == 1", "a0, a1, a2 := &node{&slots[0], nil}, &node{&slots[1], nil}, &node{&slots[2], nil}"},
		{"l := []func() int{a0, a1, a2}; x := 0; for _, m := range l { x = 2*x + m() }", "x == 1", "a0, a1, a2 := func() int { return slots[0].n }, func() int { return slots[1].n }, func() int { return slots[2].n }"},
		{"l := [][]slot{a0, a1, a2}; x := 0; for _, m := range l { x = 2*x + m[0].n }", "x == 1", "a0, a1, a2 := slots[:1], slots[1:2], slots[2:]"},
		{"l := []*int{&w[0], &w[1], &w[2]}; x := 0; for i, m := range l { x += *m * slots[i].n }", "x == 4", "w := []int{1, 2, 4}"},
		{"type t struct{ p *slot; k int }; l := []t{{&slots[0], 0}, {&slots[1], 1}, {&slots[2], 2}}; x := 0; for _, m := range l { if m.p.n > 0 { x = m.k } }", "x == 2"},
		{"p := &slots[0]; if total(ptrs) > 0 { p = &slots[1] }; x := p.n", "x == 1 && total(ptrs) == 1"},
		// The function that it calls selects the lane, or a variable does for a while.
		{"l := []func() *slot{func() *slot { return &slots[0] }, func() *slot { return &slots[1] }, func() *slot { return &slots[2] }}; x := 0; for i := range l { x = 2*x + l[i]().n }", "x == 1"},
		{"l := []func(int) int{func(k int) int { return k + slots[0].n }, func(k int) int { return k + slots[1].n }, func(k int) int { return k + slots[2].n }}; x := 0; for i := range l { x = l[i](2*x) }", "x == 1"},
		{"l := []getter{g0{slots}, g1{slots}, g2{slots}}; x := 0; for i := range l { x = 2*x + l[i].val() }", "x == 1"},
		{"l := []ptrer{g0{slots}, g1{slots}, g2{slots}}; x := 0; for i := range l { x = 2*x + l[i].ptr().n }", "x == 1"},
		{"x := 0; for i := range l { x = 2*x + l[i].ptr().n }", "x == 1", "l := []ptrer{g0{slots}, g1{slots}, g2{slots}}"},
		{"x := 0; for i := range l { x = 2*x + l[i].val() }", "x == 1", "l := []getter{g0{slots}, g1{slots}, g2{slots}}"},
		{"x := 0; for i := range l { x = 2*x + l[i]().n }", "x == 1", "l := []func() *slot{func() *slot { return &slots[0] }, func() *slot { return &slots[1] }, func() *slot { return &slots[2] }}"},
		{"l := []func(func(*slot)){func(f func(*slot)) { f(&slots[0]) }, func(f func(*slot)) { f(&slots[1]) }, func(f func(*slot)) { f(&slots[2]) }}; x := 0; for i := range l { l[i](func(p *slot) { x = 2*x + p.n }) }", "x == 1"},
		{"l := []func(**slot){func(f **slot) { *f = &slots[0] }, func(f **slot) { *f = &slots[1] }, func(f **slot) { *f = &slots[2] }}; x := 0; for i := range l { var p *slot; l[i](&p); x = 2*x + p.n }", "x == 1"},
		{"l := []func(*int){func(f *int) { *f = slots[0].n }, func(f *int) { *f = slots[1].n }, func(f *int) { *f = slots[2].n }}; x := 0; for i := range l { k := 0; l[i](&k); x = 2*x + k }", "x == 1"},
		{"l := []func() int{func() int { return 0 }, func() int { return 1 }, func() int { return 2 }}; x := 0; for i := range l { x = 2*x + slots[l[i]()].n }", "x == 1"},
		{"l := []func() int{func() int { return 1 }, func() int { return 2 }, func() int { return 4 }}; x := 0; for i := range l { x += l[i]() * slots[i].n }", "x == 4"},
		{"type h struct{ f func() *slot; k int }; l := []h{{func() *slot { return &slots[0] }, 1}, {func() *slot { return &slots[1] }, 2}, {func() *slot { return &slots[2] }, 4}}; x := 0; for _, q := range l { x += q.k * q.f().n }", "x == 4"},
		{"l := [][]func() *slot{{func() *slot { return &slots[0] }}, {func() *slot { return &slots[1] }}, {func() *slot { return &slots[2] }}}; x := 0; for i := range l { x = 2*x + l[i][0]().n }", "x == 1"},
		{"cur = &slots[2]; x := cur.n; cur = nil", "x == 1", "var cur *slot"},
		{"cur = &slots[2]; y := done; x := cur.n; cur = nil", "x == 1 && y == 1", "var cur *slot"},
		{"var cur *slot; set := func(p **slot, q *slot) { *p = q }; set(&cur, &slots[2]); x := cur.n", "x == 1"},
		{"cur = append(cur, &slots[2]); x := cur[0].n; cur = nil", "x == 1", "var cur []*slot"},
		{"cur[\"a\"] = &slots[2]; x := cur[\"a\"].n; delete(cur, \"a\")", "x == 1", "cur := map[string]*slot{}"},
		{"cur.Store(&slots[2]); x := cur.Load().n; cur.Store(nil)", "x == 1", "var cur atomic.Pointer[slot]"},
		{"cur <- &slots[2]; x := (<-cur).n", "x == 1", "cur := make(chan *slot, 1)"},
		{"cur.p = &slots[2]; x := cur.p.n; cur.p = nil", "x == 1", "var cur struct{ p *slot }"},
		{"cur = &slots[2]; x := cur.(*slot).n; cur = nil", "x == 1", "var cur any"},
		{"cur = func() int { return slots[2].n }; x := cur(); cur = nil", "x == 1", "var cur func() int"},
		{"cur = slots[2].val; x := cur(); cur = nil", "x == 1", "var cur func() int"},
		{"cur = slots[2:]; x := cur[0].n; cur = nil", "x == 1", "var cur []slot"},
		{"a0, a1, a2 := new(trio), new(trio), new(trio); l := []*trio{a0, a1, a2}; for i := range l { l[i].a = slots[i].n }; x := 2*(2*a0.a + a1.a) + a2.a", "x == 1"},
		{"a0, a1 := new(trio), new(trio); p := a0; if done > 1 { p = a1 }; p.a = slots[2].n; x := a0.a + 2*a1.a", "x == 1"},
		// A number in shared memory selects the slot.
		{"for range 2 { cur = cur.next; mu.Unlock(); a.Step(\"t\"); mu.Lock() }; x := cur.s.n", "x == 1", "ring := make([]node, 3); for i := range ring { ring[i] = node{&slots[i], &ring[(i+1)%3]} }; cur := &ring[0]"},
		{"turn = 2; mu.Unlock(); a.Step(\"t\"); mu.Lock(); p := &slots[0]; if turn == 2 { p = &slots[2] }; x := p.n", "x == 1", "turn := 0"},
		{"turn = 2; mu.Unlock(); a.Step(\"t\"); mu.Lock(); x := 0; switch turn { case 2: x = slots[2].n }", "x == 1", "turn := 0"},
		{"turn = 2; mu.Unlock(); a.Step(\"t\"); mu.Lock(); x := 0; if turn == 2 && slots[2].n == 1 { x = 1 }", "x == 1", "turn := 0"},
		{"turn = a.Choose(\"t\", 3); mu.Unlock(); a.Step(\"t\"); mu.Lock(); x := slots[turn].n", "x == 1 && turn == 2", "turn := 0"},
		{"turn = a.Choose(\"t\", 3); mu.Unlock(); a.Step(\"t\"); mu.Lock(); x := 0; for i := range slots { if i != turn { x += slots[i].n } }", "x == 1 && turn == 0", "turn := 0"},
		{"turn = a.Choose(\"t\", 2) + 1; mu.Unlock(); a.Step(\"t\"); mu.Lock(); x := slots[turn].n", "x == 1 && turn == 2", "turn := 0"},
		{"for turn < 2 { turn++; mu.Unlock(); a.Step(\"t\"); mu.Lock() }; x := slots[turn].n", "x == 1", "turn := 0"},
		{"turn = 2; x := len(slots[turn:]); mu.Unlock(); a.Step(\"t\"); mu.Lock(); for _, s := range slots[turn:] { x += 5*s.n }", "x == 6", "turn := 0"},
		{"turn = 2; mu.Unlock(); a.Step(\"t\"); mu.Lock(); x := 0; for i := range slots { if turn == 0 { break }; turn--; x += slots[i].n }", "x == 1", "turn := 0"},
		{"turn = 3; mu.Unlock(); a.Step(\"t\"); mu.Lock(); x := 0; for i := range slots { if slots[i].n > 0 { x = turn }; turn-- }", "x == 1", "turn := 0"},
		{"for i, s := range slots { tab[i] = s.n }; turn = 2; mu.Unlock(); a.Step(\"t\"); mu.Lock(); x := tab[turn]", "x == 1", "turn := 0; tab := []int{0, 0, 0}"},
		{"for i := range tab { tab[i] = slots[i].n }; turn = 2; mu.Unlock(); a.Step(\"t\"); mu.Lock(); x := tab[turn]", "x == 1", "turn := 0; tab := [3]int{}"},
		{"for i := range slots { m[i] = slots[i].n }; turn = 2; mu.Unlock(); a.Step(\"t\"); mu.Lock(); x := m[turn]", "x == 1", "turn := 0; m := map[int]int{}"},
		{"for i := range slots { str += fmt.Sprint(slots[i].n) }; turn = 2; mu.Unlock(); a.Step(\"t\"); mu.Lock(); x := int(str[turn] - '0')", "x == 1", "turn := 0; str := \"\""},
		{"for i := range slots { bits |= slots[i].n << i }; turn = 2; mu.Unlock(); a.Step(\"t\"); mu.Lock(); x := bits >> turn & 1", "x == 1", "turn, bits := 0, 0"},
		{"x := 0; for i := range slots { x += slots[i].n * num[i] }", "x == 2 && total(ptrs) == 1", "num := make([]int, 3)", "mu.Lock(); num[order%3] = 2; mu.Unlock()"},
		// It compares two slots.
		{"x, y := 0, total(ptrs); for i := range slots { for j := range slots { if i == j && slots[i].n > 0 { x = i } } }", "x == 2 && y == 1"},
		{"x, y := 0, total(ptrs); for i := range slots { for j := range slots { if i != j && slots[j].n > 0 { x = i } } }", "x == 1 && y == 1"},
		{"x, y := 0, total(ptrs); for i := range slots { for j := range slots { if i != j && slots[j].n > 0 && weights[i] == 2 { x = 1 } } }", "x == 0 && y == 1"},
		{"x, y := 0, total(ptrs); for i := range slots { for j := range slots { if j == 1 && i != j && slots[j].n > 0 { x = 1 } } }", "x == 1 && y == 1"},
		{"x, y := 0, total(ptrs); for i := range slots { for j := range slots { if i == j { break }; if slots[j].n > 0 { x = 1 } } }", "x == 0 && y == 1"},
		{"x, y := 0, total(ptrs); for i := range slots { for j := range slots { if i == j { break }; if slots[i].n > 0 { x = 1 } } }", "x == 0 && y == 1"},
		{"x, y := 0, total(ptrs); for i := range slots { n := 0; for j := range slots { if i == j { break }; n++ }; if slots[i].n > 0 { x = n } }", "x == 2 && y == 1"},
		{"x, y := 0, total(ptrs); for i := range slots { n := 0; for j := range slots { if i != j { n = 2*n + slots[j].n } }; x += n * (slots[i].n + 1) }", "x == 2 && y == 1"},
		{"y := total(ptrs); for i := range slots { for j := range slots { if i != j { slots[j].m += slots[i].n; slots[i].m = 2 * slots[j].m } } }; x := slots[0].m + slots[1].m + slots[2].m", "x > 0 && x != 7 && y == 1"},
		{"y := total(ptrs); x := func() int { for i := range slots { for j := range slots { if i != j && slots[j].n > 0 { return 1 }; if i == j && slots[j].n > 0 { return 2 } } }; return 0 }()", "x == 2 && y == 1"},
		{"y := total(ptrs); x := func() bool { for i := range slots { for j := range slots { if i == j { continue }; if slots[j].n > 0 { return slots[i].n == 0 && y == 1 && j > i } } }; return false }()", "x"},
		{"y := total(ptrs); w := []int{1}; _ = func() bool { for i := range slots { for j := range slots { if i != j && slots[j].n > 0 { return true }; _ = w[y*(1-slots[i].n)] } }; return false }()", "false"},
		{"x, y := 0, total(ptrs); for i := range slots { k := i; for j := range slots { if k != j && slots[j].n > 0 { x = k } } }", "x == 1 && y == 1"},
		// Its loop depends on the order.
		{"x, y := 0, total(ptrs); for i := 0; i < 2; i++ { x += slots[i].n }", "x == 0 && y == 1"},
		{"x := \"\"; for i := range slots { x += fmt.Sprint(slots[i].n) }", "x == \"001\""},
		{"x := 0; for i := range slots { if slots[i].n > 0 { x = 1 } else { x = 2 } }", "x == 1 && total(ptrs) == 1"},
		{"x := 0; for i := range slots { if slots[i].m == 0 { x = slots[i].n } }", "x == 1 && total(ptrs) == 1"},
		{"x := 0; for i := range slots { x += slots[i].m; shared[0]++; mu.Unlock(); a.Step(\"in\"); mu.Lock() }", "x == 1 && shared[1] == 1 && shared[2] == 1", "", "mu.Lock(); slots[id].m = 1; shared[1] = shared[0]; shared[2]++; mu.Unlock()"},
		{"mu.Unlock(); x := 0; for i := range slots { x += slots[i].m; shared[0]++; <-box }; mu.Lock()", "x == 1 && shared[1] == 1 && shared[2] == 1", "box := make(chan int, 3); box <- 1; box <- 1; box <- 1", "mu.Lock(); slots[id].m = 1; shared[1] = shared[0]; shared[2]++; mu.Unlock()"},
		{"x, y := 0, -1; for i := range slots { if slots[i].n > y { y = slots[i].n; x++ } }", "x == 2 && total(ptrs) == 1"},
		{"for i := range slots { slots[i].m = slots[i].n }; y, x := total(ptrs), -1; for i := range slots { m := slots[i].m; slots[i].m = 3 - 2*m; if m > x { x = slots[i].m } }", "x == 3 && y == 1"},
		{"y := total(ptrs); x := false; for i := range slots { if x { } else if slots[i].n == 0 { _ = 1 / (1 - y) } else { x = true } }", "false"},
		{"x, y := 0, total(ptrs); for i := range slots { if slots[i].n > 0 { x = 1; break }; if slots[i].n == 0 { x = 2; break } }", "x == 2 && y == 1"},
		{"y := total(ptrs); x := false; for i := range slots { if x { } else if slots[i].n == 0 { if y == 1 { panic(\"asymmetric\") } } else { x = true } }", "false"},
		{"z := total(ptrs); x, y := 0, 0; for i := range slots { var t pair; if slots[i].n >= x { x = slots[i].n; t.a = 1 }; y += t.a }", "y == 3 && z == 1"},
		{"y := total(ptrs); x := false; w := []int{1}; for i := range slots { if x { } else if slots[i].n == 0 { x = w[y] == 0 } else { x = true } }", "false"},
		{"y := total(ptrs); x := false; for i := range slots { if x { } else if slots[i].n == 0 { slots[i].m += y } else { x = true } }", "y == 1 && slots[0].m+slots[1].m+slots[2].m == 1"},
		{"y := total(ptrs); x := false; for i := range slots { if x { x = false } else { x = slots[i].n > 0 } }", "y == 1 && x"},
		{"y := total(ptrs); x := 0; for i := range slots { if slots[i].n > x { x = slots[i].n } else if slots[i].n == 0 { x = slots[i].n } }", "y == 1 && x == 1"},
		{"for i := range slots { if i == 2 && slots[i].n == 1 && total(ptrs) == 1 { panic(\"asymmetric\") } }", "false"},
		{"x := 0; for i := 1; i < len(slots); i++ { x += slots[i].n }", "x == 1 && total(ptrs) == 1"},
		{"x := 0; for i := range slots { x = slots[i].n - x }", "x == -1 && total(ptrs) == 1"},
		{"x := 0; for i := range slots { if slots[i].n > 0 { x = 5 } else { x++ } }", "x == 5 && total(ptrs) == 1"},
		{"x, y := 0, total(ptrs); for i := range slots { if slots[i].n+2 > x { x = 3 - slots[i].n } }", "x == 3 && y == 1"},
		{"x := 0; for i := range slots { if slots[i].n > 0 { x = 1 } else if x > 0 { x = 2 } }", "x == 1 && total(ptrs) == 1"},
		{"x := 7; for i := range slots { if x != slots[i].n { x = slots[i].n } }", "x == 1 && total(ptrs) == 1"},
		{"x := false; for i := range slots { if !x { x = slots[i].n > 0 } else { x = slots[i].n == 0 && x } }", "!x && total(ptrs) == 1"},
		{"x, y := 0, 0; for i := range slots { x++; if slots[i].n > 0 { y = x } }", "y == 3 && total(ptrs) == 1"},
		{"x := 0; for i := range slots { if x++; slots[i].n > 0 && x == 3 { panic(\"asymmetric\") } }", "false"},
		{"for i := range slots { slots[i].m = slots[i].n }; y, x := total(ptrs), -1; for i := range slots { if slots[i].m > x { slots[i].m = 3 - 2*slots[i].m; x = slots[i].m } }", "x == 3 && y == 1"},
		{"x, y := 0, 0; get := func() int { return x }; for i := range slots { x++; if slots[i].n > 0 { y += get() } }", "y == 3 && total(ptrs) == 1"},
		{"c, y := &pair{}, 0; for i := range slots { c.a++; d := *c; if slots[i].n > 0 { y += d.a } }", "y == 3 && total(ptrs) == 1"},
		{"c, y := &pair{}, 0; box[0] = c; d := box[0]; for i := range slots { c.a++; if slots[i].n > 0 { y += d.a } }", "y == 3 && total(ptrs) == 1", "box := make([]*pair, 1)"},
	},
	"worker": {
		{"", "box[&slots[id].n] == 1", "box := map[*int]int{&slots[2].n: 1}"},
		{"", "order == 1 && func() bool { mu.Lock(); defer mu.Unlock(); one := total(ptrs) == 1; for i := range slots { slots[i].n += slots[id].n }; return one && total(ptrs) == 4 }()"},
		{"", "order == 1 && func() bool { mu.Lock(); defer mu.Unlock(); two := total(ptrs) == 2; for i := range slots { slots[id].n += slots[i].n }; return two && slots[id].n == 3 }()"},
		{"", "order == 1 && func() bool { mu.Lock(); defer mu.Unlock(); two := total(ptrs) == 2; for i := range slots { slots[id].n += slots[i].n }; return two && slots[id].n == 4 }()"},
		{"", "fmt.Sprint(id) == \"2\""},
		{"", "func() (r bool) { defer func() { if e := recover(); e != nil { r = e.(int) == 2 } }(); for i := range slots { if i == int(id) { panic(i) } }; return false }()"},
		{"", "pos[&slots[id]] == 2"},
		{"", "func() bool { _, ok := only[&slots[id]]; return ok }()"},
		{"", "func() bool { n := 0; for i := range slots { if i != int(id) { n += weights[i] } }; return n == 2 }()"},
		{"", "func() bool { n := 0; for i := range slots { if i != int(id) && slots[i].n > 0 { n += weights[i] } }; return n == 2 }()"},
		{"", "func() bool { n := 0; for i, v := range weights { if i == int(id) { n += v } }; return n == 5 }()"},
		{"", "func() bool { n := 0; for i := range slots { if i != int(id) { n |= weights[i] } }; return n == 2 }()"},
		{"", "func() bool { n := 0; for i := range slots { if i == int(id) { n |= weights[i] } }; return n == 5 }()"},
		{"", "func() bool { ok := false; for i := range slots { if i == int(id) && flags[i] { ok = true } }; return ok }()"},
		{"", "func() bool { n := 0; for i := range slots { if i != int(id) { n = max(n, weights[i]) } }; return n == 2 }()"},
		{"", "func() bool { n := 0; for i := range slots { if i != int(id) { n += pos[&slots[i]] } }; return n == 1 }()"},
		{"", "func() bool { n := 0; for i := range slots { if i != int(id) { n += len(names[i]) } }; return n == 1 }()"},
	},
	"one of two workers": {
		{"", "slots[1-id].n == 0 && &slots[(id+1)%2] == &slots[0]"},
		{"", "slots[1-id].n == 0 && &slots[(id+1)%2] == ptrs[0]"},
		{"", "func() bool { peer := &slots[1-id]; return peer == begin }()"},
		{"", "func() bool { x := [2]*slot{&slots[id], &slots[1-id]}; return x[1] == begin }()"},
		{"", "pos[&slots[1-id]] == 1"},
	},
	"invariant for each slot": {
		// They miss a slot, visit one twice or differ in more than the slot.
		{"", "false", "for i := range 2 { s.Invariant(func() bool { return slots[i].n > 0 || total(ptrs) != 2 }) }"},
		{"", "false", "ps := []*int{&slots[0].m, &slots[1].m, &slots[2].n}; for i := range slots { p := ps[i]; s.Invariant(func() bool { return *p < 1 || total(ptrs) != 1 }) }"},
		{"", "false", "for i := range slots { s.Invariant(func() bool { return slots[i].n < 5 && slots[2].n < 1 || total(ptrs) != 1 }) }"},
		{"", "false", "for i := range slots { s.Invariant(func() bool { return max(slots[i].n, slots[2].n*(4-total(ptrs))) < 3 }) }"},
		{"", "false", "var g getter = &slots[2]; for i := range slots { s.Invariant(func() bool { return slots[i].n == 0 || g.val() == 0 || total(ptrs) != 1 }) }"},
		{"", "false", "for i := range slots { s.Invariant(func() bool { return slots[i].n == 0 || i != 2 || total(ptrs) != 1 }) }"},
		{"", "false", "for i := range 2 { s.Invariant(func() bool { return slots[i+1].n == 0 || total(ptrs) != 1 }) }"},
		{"", "false", "w := []int{0, 0, 1}; for i := range slots { s.Invariant(func() bool { return slots[i].n*w[i] == 0 || total(ptrs) != 1 }) }"},
		{"", "false", "for i := range slots { w := i / 2; s.Invariant(func() bool { return slots[i].n*w == 0 || total(ptrs) != 1 }) }"},
		{"", "false", "for i := range slots { w := new(int); *w = i / 2; s.Invariant(func() bool { return slots[i].n**w == 0 || total(ptrs) != 1 }) }"},
		{"", "false", "for i := range slots { w := []int{i / 2}; s.Invariant(func() bool { return slots[i].n*w[0] == 0 || total(ptrs) != 1 }) }"},
		{"", "false", "for _, i := range []int{1, 1, 2} { s.Invariant(func() bool { return slots[i].n == 0 || total(ptrs) != 1 }) }"},
		{"", "false", "for i := 1; i < 3; i++ { s.Invariant(func() bool { return slots[i].n == 0 || total(ptrs) != 1 }) }"},
		{"", "false", "watch := func(i int, limit int) { s.Invariant(func() bool { return slots[i].n < limit || total(ptrs) != 1 }) }; watch(0, 2); watch(1, 2); watch(2, 1)"},
		{"", "false", "for i := range slots { p, k := &slots[i], (i+1)%3; s.Invariant(func() bool { return p.n == 0 || k != 0 || total(ptrs) != 1 }) }"},
		{"", "false", "ks := []*int{new(int), new(int), new(int)}; for i := range slots { k := ks[i]; s.Invariant(func() bool { return slots[i].n == 0 || *k == 0 || total(ptrs) != 1 }) }; *ks[2] = 1"},
		{"", "false", "fs := []func() bool{func() bool { return true }, func() bool { return true }, func() bool { return total(ptrs) != 1 }}; for i := range slots { f := fs[i]; s.Invariant(func() bool { return slots[i].n == 0 || f() }) }"},
		{"", "false", "kinds := []string{\"a\", \"b\", \"c\"}; for i := range slots { nm := kinds[i]; s.Invariant(func() bool { return slots[i].n == 0 || nm != \"c\" || total(ptrs) != 1 }) }"},
		{"", "false", "for i := range slots { s.Invariant(func() bool { return slots[i].n == 0 || i*slots[i].n < 2 || total(ptrs) != 1 }) }"},
		{"", "false", "v := &view{s: slots}; for i := range slots { v.k = i; u := *v; s.Invariant(func() bool { return u.s[2].n == 0 || total(ptrs) != 1 || u.k == 9 }) }"},
		{"", "false", "w := 1; for i := range slots { w := w; if i == 2 { w = 0 }; s.Invariant(func() bool { return slots[i].n <= w || total(ptrs) != 1 }) }"},
	},
}

// laneSharedAsymmetric lists what takes steps only with SharedMemory.
var laneSharedAsymmetric = map[string][][4]string{
	"reader alone": {
		{"mu.Unlock(); x := 0; for i := range slots { x += slots[i].m; shared[0]++ }; mu.Lock()", "x == 1 && shared[1] == 1 && shared[2] == 1", "", "mu.Lock(); slots[id].m = 1; shared[1] = shared[0]; shared[2]++; mu.Unlock()"},
		{"if 4*slots[0].n+2*slots[1].n+slots[2].n == 1 { panic(\"asymmetric\") }", "false"},
		{"for i := range slots { if slots[i].n == 1 && total(ptrs) == 1 && i == 2 { panic(\"asymmetric\") } }", "false"},
	},
}

// laneSymmetric lists what treats all workers alike.
var laneSymmetric = map[string][][4]string{
	"reader": {
		{"x := 0; for i := range slots { x += slots[i].n }", "x > 3"},
		{"x := 0; for _, p := range ptrs { x += p.n }", "x > 3"},
		{"x := false; for i := range slots { if slots[i].n > 0 { x = true; break } }", "x && total(ptrs) > 3"},
		{"x := 0; for i := range slots { if slots[i].n > x { x = slots[i].n } }", "x > 1"},
		{"x := 0; for _, s := range ptrs { if s.n > 0 { x++ } }", "x > 3"},
		{"x := false; for _, p := range ptrs { x = x || p.n > 0 }", "x && false"},
		{"x := total(ptrs)", "x > 3"},
		{"x := true; for i := range slots { if slots[i].n == 0 { x = false } }", "x && false"},
		{"lo, hi := 9, 0; for i := range slots { lo, hi = min(lo, slots[i].n), max(hi, slots[i].n) }", "hi-lo > 1"},
		{"i := a.Choose(\"i\", 3); x := slots[i].n", "x > 1"},
		{"x := 0; for i := range box { x += box[i].p.n * box[i].w }", "x > 6", "type entry struct{ p *slot; w int }; box := []entry{{&slots[0], 2}, {&slots[1], 2}, {&slots[2], 2}}"},
		{"x := 0; for i := range box { x += box[i].p.n * box[i].w }", "x > 6", "type entry struct{ p *slot; w int }; box := []*entry{{&slots[0], 2}, {&slots[1], 2}, {&slots[2], 2}}"},
		{"x := 0; for i := range box { x += *box[i] }", "x > 3", "box := []*int{&slots[0].n, &slots[1].n, &slots[2].n}"},
		// The first of these compares two slots, and the others check an invariant.
		{"pairs := func() bool { for i := range slots { for j := range slots { if i != j && slots[i].n > 1 && slots[j].n > 1 { return true } } }; return false }; x := pairs()", "x && total(ptrs) > 9"},
		{"", "false", "s.Invariant(func() bool { n := 0; for i := range slots { if slots[i].n > 1 { n++ } }; return n < 2 })"},
		{"", "false", "s.Invariant(func() bool { for i := range slots { for j := range slots { if i != j && slots[i].n > 1 && slots[j].n > 1 { return false } } }; return true })"},
		{"", "false", "s.Invariant(func() bool { return total(ptrs) <= 3 })"},
		{"", "false", "s.Invariant(func() bool { return slots[0].n+slots[1].n+slots[2].n <= 3 })"},
		{"", "false", "s.Invariant(func() bool { w := 0; for _, v := range slots { w += v.n }; return w == total(ptrs) })"},
		// These lose the reduction.
		{"x := slices.ContainsFunc(ptrs, func(p *slot) bool { return p.n > 0 })", "x && false"},
		{"x := 0; for _, p := range slices.All(ptrs) { x += p.n }", "x > 3"},
		{"x := 0; each(ptrs, func(p *slot) { x += p.n })", "x > 3"},
		{"x := fold(ptrs, 0, func(a int, p *slot) int { return a + p.n })", "x > 3"},
		{"var x *slot; for i := range slots { if slots[i].n > 0 { x = &slots[i] } }", "x != nil && x.n > 1"},
		{"x := []int{slots[0].n, slots[1].n, slots[2].n}; slices.Sort(x)", "x[2] > 1"},
	},
	"worker": {
		{"if slots[id].n != 1 { a.Fatalf(\"worker %d lost\", id) }"},
		{"if slots[id].n != 1 { a.Fatal(\"lost\", int(id)) }"},
		{"if slots[id].n != 1 { a.Fatalf(\"worker %d lost\", a.Index()) }"},
		{"if slots[id].n != 1 { panic(id) }"},
		{"if slots[id].n != 1 { panic(fmt.Sprintf(\"worker %d lost\", id)) }"},
		{"if slots[id].n != 1 { panic(fmt.Errorf(\"worker %d\", id)) }"},
		{"if slots[id].n != 1 { panic(errors.New(fmt.Sprint(\"worker\", id))) }"},
		{"for i := range slots { if i == int(id) { continue }; if slots[i].n > 1 { panic(\"peer\") } }"},
		{"for i := range slots { if worker(i) == id { continue }; if slots[i].n > 1 { panic(\"peer\") } }"},
		{"me := &slots[id]; for i := range slots { if &slots[i] == me { continue }; if slots[i].n > 1 { panic(\"peer\") } }"},
		{"for i := range slots { p := &slots[i]; if p != &slots[id] && p.n > 1 { panic(\"peer\") } }"},
		{"n := 0; for i := range slots { if i != int(id) { n += slots[i].n } }; if n > 2 { panic(\"sum\") }"},
		{"all := true; for i := range slots { if i != int(id) && slots[i].n == 0 { all = false } }; if all && slots[id].n == 0 { panic(\"all\") }"},
		{"ok := func() bool { for i := range slots { if i != int(id) && slots[i].n == 0 { return false } }; return true }(); if ok && slots[id].n == 0 { panic(\"all\") }"},
		{"mu.Lock(); n := 0; for i := range slots { if slots[i].n > n { n = slots[i].n } }; mu.Unlock(); a.Step(\"x\"); if n > 3 { panic(\"n\") }"},
		{"mu.Lock(); any := false; for i := range slots { any = any || slots[i].n > 0 }; mu.Unlock(); a.Step(\"x\"); if !any { panic(\"n\") }"},
		{"mu.Lock(); lo := 99; for i := range slots { lo = min(lo, slots[i].n) }; mu.Unlock(); a.Step(\"x\"); if lo > 3 { panic(\"n\") }"},
		{"defer func() { slots[id].n = 0 }(); if slots[id].n > 4 { panic(\"n\") }"},
		{"mu.Lock(); if owner == nil { owner = &slots[id] }; mu.Unlock(); a.Step(\"x\"); mu.Lock(); if owner == &slots[id] { owner = nil }; mu.Unlock()"},
		{"if int(id) >= len(slots) { panic(\"bounds\") }; slots[id].n++"},
		{"c := make(chan bool, 1); time.AfterFunc(1, func() { mu.Lock(); slots[id].n++; mu.Unlock(); c <- true }); <-c"},
		{"own := slots[id : id+1 : id+1]; own[0].n++; if own[0].n > 9 { panic(\"x\") }"},
		{"if fmt.Sprint(slots[id].n) == \"9\" { panic(\"x\") }"},
		// This one lets a deferred function see how far the loop got.
		{"func() { defer func() { recover() }(); for i := range slots { if slots[i].n > 9 { panic(\"x\") } } }()"},
	},
	"invariant for each slot": {
		{"", "", "for i := range slots { s.Invariant(func() bool { return slots[i].n < 2 }) }"},
		{"", "", "for i := range slots { own := &slots[i]; s.Invariant(func() bool { return own.n < 2 }) }"},
		{"", "", "for i := range slots { s.Invariant(slots[i].ok) }"},
		{"", "", "watch := func(i int) { s.Invariant(func() bool { return slots[i].n < 2 }) }; watch(2); watch(0); watch(1)"},
		{"", "", "for i := range slots { s.Invariant(func() bool { n := 0; for j := range slots { if i != j { n += slots[j].n } }; return n < 3 }) }"},
		{"", "", "for i := range slots { s.Invariant(func() bool { return countAt(slots, i) < 2 }) }"},
		{"", "", "for i := range slots { p, k := &slots[i], i; s.Invariant(func() bool { return p.n + slots[k].n < 3 }) }"},
	},
}

const laneForm = `
func s%d(s *schedtest.Scenario) {
	var mu sync.Mutex
	const n = %d
	slots, shared := make([]slot, n), make([]int, 3)
	weights, flags, names := []int{0, 2, 5}, []bool{2: true}, []string{"", "a", "bb"}
	pos, only := map[*slot]int{}, map[*slot]bool{&slots[n-1]: true}
	var ptrs []*slot
	for i := range slots {
		ptrs = append(ptrs, &slots[i])
		pos[&slots[i]] = i
	}
	begin, done := &slots[0], 0
	var owner *slot
	var lead *schedtest.Actor
	%s
	for id := range worker(n) {
		s.Go("worker", func(a *schedtest.Actor) {
			mu.Lock()
			done++
			order := done
			slots[id].n++
			mu.Unlock()
			a.Step("pause")
			_ = order
			%s
		})
	}
	s.Go("reader", func(a *schedtest.Actor) {
		mu.Lock()
		%s
		mu.Unlock()
		a.Step("pause")
		mu.Lock()
		if %s {
			panic("asymmetric")
		}
		mu.Unlock()
	})
	_, _, _, _, _, _, _, _, _ = shared, weights, flags, names, pos, only, begin, owner, lead
	schedtest.Lanes(s, 0, slots)
}
`

const laneFormHelpers = `
type slot struct {
	n, m int
	row  [3]int
}
type marker interface{ mark(*slot) }
type node struct {
	s    *slot
	next *node
}
type trio struct{ a, b, c int }
type view struct {
	s []slot
	k int
}
type stack struct{ v []int }

type getter interface{ val() int }
type conf struct {
	g getter
	a any
}

func (s *slot) val() int        { return s.n }
func (s *slot) ok() bool        { return s.n < 2 }
func countAt(s []slot, i int) int { return s[i].n }

// Each of these finds another slot.
type ptrer interface{ ptr() *slot }
type g0 struct{ s []slot }
type g1 struct{ s []slot }
type g2 struct{ s []slot }

func (g g0) ptr() *slot         { return &g.s[0] }
func (g g1) ptr() *slot         { return &g.s[1] }
func (g g2) ptr() *slot         { return &g.s[2] }
func (g g0) val() int           { return g.s[0].n }
func (g g1) val() int           { return g.s[1].n }
func (g g2) val() int           { return g.s[2].n }
func (c conf) read() int        { return c.g.val() }
func trioOf(s []slot) trio      { return trio{s[0].n, s[1].n, s[2].n} }
func trioAt(s []slot) *trio     { return &trio{s[0].n, s[1].n, s[2].n} }
func threeOf(s []slot) [3]int   { return [3]int{s[0].n, s[1].n, s[2].n} }
func (s *stack) push(k int)     { s.v = append(s.v, k) }
func (d *pair) note()           { d.b = d.a }
func (d *pair) inc()            { d.a++ }
func (d pair) mark(p *slot)     { p.m = 7 }
func mark(p *slot)              { p.m = 7 }
func marked(p []*slot) (n int)  { for _, s := range p { if s.m == 7 && s.n == 1 { n++ } }; return n }
func triple(s []slot)           { for i := range s { s[i].n *= 3 } }
func note(x []int)              { x[1] = x[0] }
func inc(x []int)               { x[0]++ }
func total(p []*slot) (n int)   { for _, s := range p { n += s.n }; return n }
func each(p []*slot, f func(*slot)) { for _, s := range p { f(s) } }
func fold[T, A any](p []T, a A, f func(A, T) A) A { for _, v := range p { a = f(a, v) }; return a }
`

// TestLaneForms compares symmetry with the full search for each program of the
// tables. Every one of the first fails, and symmetry reduces most of the others.
func TestLaneForms(t *testing.T) {
	run := func(table map[string][][4]string, asymmetric, shared bool) [3]int {
		programs := []string{laneFormHelpers}
		for _, who := range slices.Sorted(maps.Keys(table)) {
			for _, code := range table[who] {
				n, worker, keep, check := 3, "", "", "false"
				if strings.HasPrefix(who, "reader") {
					if keep, check, worker = code[0], "("+code[1]+")", code[3]; who != "reader alone" && asymmetric {
						check += " && total(ptrs) <= 1"
					}
				} else if worker = code[0]; asymmetric {
					worker = "if (" + code[1] + ") && order == 1 { panic(\"asymmetric\") }"
				}
				if who == "one of two workers" {
					n = 2
				}
				programs = append(programs, fmt.Sprintf(laneForm, len(programs)-1, n, code[2], worker, keep, check))
			}
		}
		programs[1] = programs[0] + programs[1]
		return testLaneSources(t, programs[1:], schedtest.ModelConfig{SharedMemory: shared})
	}
	for _, n := range [][3]int{run(laneAsymmetric, true, false), run(laneSharedAsymmetric, true, true)} {
		if n[1] > 0 {
			t.Errorf("%d asymmetric programs pass the full search", n[1])
		}
	}
	if n := run(laneSymmetric, false, false); n[0] > 0 || n[2] < 49 {
		t.Errorf("%d correct programs fail, and symmetry reduces %d of %d", n[0], n[2], n[1])
	}
}
