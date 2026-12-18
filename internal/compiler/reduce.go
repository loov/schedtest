package compiler

import (
	"bytes"
	"fmt"
	"go/token"
	"go/types"
	"math/bits"
)

// symmetry sorts a copy of each interchangeable group for the visited key. The
// scheduler keeps the original actor IDs for replay.
//
// The emitted insertion sort costs O(n^2) per state for a group of n actors,
// and it swaps condition waiters along with frames. Exhaustive search over n
// interchangeable actors is already exponential in n, so groups stay small.
// Emit a sort.Interface whose Swap also moves waiters if that changes.
func (q *scenario) symmetry(b *bytes.Buffer, state string) {
	var conds []string
	for _, v := range q.groups[0].actor.fields {
		if v.typ == "sync.Cond" {
			conds = append(conds, "s.World."+v.name)
		}
	}
	var body bytes.Buffer
	for j, g := range q.groups {
		if g.n < 2 {
			continue
		}
		fmt.Fprintf(&body, "{a:=&s.A%d\nless:=func(i,j int)bool{x,y:=a[i],a[j]\n", j)
		body.WriteString("if x.PC!=y.PC{return x.PC<y.PC}\n")
		for _, v := range g.actor.locals {
			if g.actor.values[v.typ].Underlying().String() == "bool" {
				fmt.Fprintf(&body, "if x.%[1]s!=y.%[1]s{return !x.%[1]s}\n", v.name)
			} else {
				fmt.Fprintf(&body, "if x.%[1]s!=y.%[1]s{return x.%[1]s<y.%[1]s}\n", v.name)
			}
		}
		for _, cond := range conds {
			fmt.Fprintf(&body, "if u,v:=%[1]s.Contains(i+%[2]d),%[1]s.Contains(j+%[2]d);u!=v{return !u}\n", cond, g.start)
		}
		body.WriteString("return false}\nfor i:=1;i<len(a);i++{for j:=i;j>0&&less(j,j-1);j--{a[j],a[j-1]=a[j-1],a[j]\n")
		for _, cond := range conds {
			fmt.Fprintf(&body, "%s.Swap(j+%d,j-1+%d)\n", cond, g.start, g.start)
		}
		body.WriteString("}}}\n")
	}
	if body.Len() > 0 {
		fmt.Fprintf(b, "representative:=func(s *%s,id int)bool{\n", state)
		for j, g := range q.groups {
			if g.n > 1 {
				fmt.Fprintf(b, "if id>=%d&&id<%d{idx:=id-%d;for i:=0;i<idx;i++{if s.A%d[i]==s.A%d[idx]", g.start, g.start+g.n, g.start, j, j)
				for _, cond := range conds {
					fmt.Fprintf(b, "&&%[1]s.Contains(i+%[2]d)==%[1]s.Contains(id)", cond, g.start)
				}
				b.WriteString("{return false}}}\n")
			}
		}
		fmt.Fprintf(b, "return true}\nobservers.Representative=representative\nplan.Representative=func(s %s,id int)bool{return representative(&s,id)}\n", state)
		fmt.Fprintf(b, "plan.Canonical=func(s %s)%s{\n%s return s}\n", state, state, body.String())
	}
}

// access combines both branches up to the next gate. A branch condition reads
// shared state even when neither arm writes it.
func (p *program) access(pc int) (reads, writes uint64) {
	bits := make(map[string]uint64)
	for j, v := range p.fields {
		bits[v.name] = 1 << j
	}
	visited := map[int]bool{}
	var walk func(int)
	walk = func(at int) {
		if at < 0 || visited[at] {
			return
		}
		visited[at] = true
		i := p.code[at]
		if i.invoke != nil {
			for _, bit := range bits {
				reads |= bit
				writes |= bit
			}
		}
		for _, name := range i.reads {
			reads |= bits[name]
		}
		writes |= bits[i.write]
		for _, next := range []int{i.next, i.other} {
			if next >= 0 && !p.code[next].gate() {
				walk(next)
			}
			if i.condition == nil {
				break
			}
		}
	}
	walk(pc)
	return reads, writes
}

// hasAccess reports whether actor and field dependencies fit the plan's access
// masks.
func (q *scenario) hasAccess() bool {
	p := q.groups[0].actor
	return !p.channels() && !p.controlled && !q.timed && len(p.fields) <= 64 && q.count <= 64
}

// access emits access masks and weights writes by the number of actors that
// can reach each gate. Without masks the journal scans every shared field.
func (q *scenario) access(b *bytes.Buffer, state string) int {
	if !q.hasAccess() {
		return 100
	}
	var writes, fields int64
	fmt.Fprintf(b, "access:=func(s *%s,id int)schedtest.Access{\n", state)
	q.dispatch(b, func(g group, f string) string {
		var buf bytes.Buffer
		fmt.Fprintf(&buf, "switch %s.PC{\n", f)
		for pc, i := range g.actor.code {
			if i.gate() {
				r, w := g.actor.access(pc)
				writes += int64(g.n) * int64(bits.OnesCount64(w))
				fields += int64(g.n) * int64(len(g.actor.fields))
				fmt.Fprintf(&buf, "case %d:return schedtest.Access{Read:%d,Write:%d}\n", g.actor.pc(pc), r, w)
			}
		}
		return buf.String() + "};return schedtest.Access{Unknown:true}"
	})
	fmt.Fprintf(b, "}\nplan.Access=func(s %s,id int)schedtest.Access{return access(&s,id)}\n", state)
	if fields == 0 {
		return 0
	}
	return int((100*writes + fields - 1) / fields)
}

// mutation emits the journal bindings and step functions for in-place
// exploration.
func (q *scenario) mutation(b *bytes.Buffer, state string, writePercent int) {
	if !q.hasAccess() {
		b.WriteString("access:=func(*" + state + ",int)schedtest.Access{return schedtest.Access{Unknown:true}}\n")
	}
	fmt.Fprintf(b, "plan.Mutation=&schedtest.Mutation[%s]{WritePercent:%d, Offer:offer,Access:access,Apply:apply,Bind:func(j *schedtest.Journal,s *%s){\n", state, writePercent, state)
	tracked := false
	for idx, field := range q.groups[0].actor.fields {
		if q.trackField(idx) {
			tracked = true
			fmt.Fprintf(b, "schedtest.TrackArray(j,s.World.%s[:])\n", field.name)
			continue
		}
		fmt.Fprintf(b, "schedtest.TrackPart(j,&s.World.%s)\n", field.name)
	}
	for _, g := range q.groups {
		if g.delay != 0 {
			fmt.Fprintf(b, "schedtest.TrackPart(j,&s.Timer%d)\n", g.start)
		}
	}
	for i := range q.groups {
		fmt.Fprintf(b, "for i:=range s.A%[1]d{schedtest.TrackPart(j,&s.A%[1]d[i])}\n", i)
	}
	b.WriteString("}}\n")
	if tracked {
		fmt.Fprintf(b, "plan.Mutation.ApplyTracked=func(s *%s,c schedtest.Choice,j *schedtest.Journal){id:=c.Actor\n", state)
		q.dispatch(b, func(g group, f string) string {
			if g.actor.recordsIndices() {
				return f + ".resume(&s.World,c.Variant,j)"
			}
			return f + ".Resume(&s.World,c.Variant)"
		})
		b.WriteString("}\n")
	}
}

// tracked allows index tracking only when every store names an index. Atomic
// calls and whole-field assignments can change any element.
func (p *program) tracked(field int) bool {
	if p.controlled || p.channels() {
		return false
	}
	v := p.fields[field]
	t := p.values[v.typ]
	if t == nil {
		return false
	}
	a, ok := t.Underlying().(*types.Array)
	if !ok || a.Len() < 64 {
		return false
	}
	found := false
	for _, i := range p.code {
		if i.invoke != nil {
			return false
		}
		if i.write == v.name {
			if i.target.op != token.LBRACK || i.target.x.kind != shared {
				return false
			}
			found = true
		}
	}
	return found
}

// recordsIndices reports whether any field needs a record of the indices
// written by this actor.
func (p *program) recordsIndices() bool {
	for j := range p.fields {
		if p.tracked(j) {
			return true
		}
	}
	return false
}

// trackField checks whether any actor can record its writes to field j by
// index. Steps of other actors make no Touch calls for the field, which makes
// the journal rescan it.
func (q *scenario) trackField(j int) bool {
	if q.hasAccess() {
		for _, g := range q.groups {
			if g.actor.tracked(j) {
				return true
			}
		}
	}
	return false
}
