package compiler

import (
	"bytes"
	"fmt"
	"strings"
)

// A custom check needs a snapshot of the shared fields. Copy them
// between steps while the actors are idle.
func (q *scenario) replay(b *bytes.Buffer, state string) {
	p := q.groups[0].actor
	fmt.Fprintf(b, "plan.Setup=func(r *schedtest.Run,s %s,check func(%s)error){\n", state, state)
	var syncFields bytes.Buffer
	if p.controlled && !p.extended {
		fmt.Fprintf(b, "w:=new%s(r)\n", upperFirst(p.worldType()))
		for _, v := range p.fields {
			if strings.HasPrefix(v.typ, "sync.") {
				if v.typ == "sync.Mutex" {
					fmt.Fprintf(b, "if s.World.%s{panic(\"schedtest: replay requires unlocked mutex\")}\n", v.name)
				} else {
					fmt.Fprintf(b, "if s.World.%s!=0{panic(\"schedtest: replay requires empty waiters\")}\n", v.name)
				}
				fmt.Fprintf(&syncFields, "s.World.%s=w.%s.Snapshot()\n", v.name, v.name)
			} else {
				fmt.Fprintf(b, "w.%s=s.World.%s\n", v.name, v.name)
				fmt.Fprintf(&syncFields, "s.World.%s=w.%s\n", v.name, v.name)
			}
		}
	} else {
		b.WriteString("w:=&s.World\n")
	}
	q.replayState(b)
	for j, g := range q.groups {
		if p.controlled && !p.extended {
			fmt.Fprintf(b, "for _,f:=range s.A%d{if f!=(%sFrame{}){panic(\"schedtest: replay requires fresh synchronized frames\")}}\n", j, g.actor.name)
		}
		if p.extended && g.delay == 0 {
			fmt.Fprintf(b, "for i:=range s.A%[1]d{r.Go(func(a *schedtest.Actor){s.A%[1]d[i].Run(a,w,i+%[2]d)})}\n", j, g.start)
			continue
		}
		if g.delay != 0 {
			fmt.Fprintf(b, "if s.Timer%[1]d<0{panic(\"schedtest: replay requires a pending timer\")}\nr.AfterFunc(%[2]q,s.Timer%[1]d,func(a *schedtest.Actor){s.Timer%[1]d=-1;s.A%[3]d[0].Run(a,w)})\n", g.start, g.label, j)
		} else {
			fmt.Fprintf(b, "for i:=range s.A%[1]d{r.Go(func(a *schedtest.Actor){s.A%[1]d[i].Run(a,w)})}\n", j)
		}
	}
	if q.timed {
		b.WriteString("r.Before=func(c schedtest.Choice){if c.Actor<0{\n")
		for _, g := range q.groups {
			if g.delay != 0 {
				fmt.Fprintf(b, "if s.Timer%d>0{s.Timer%d-=c.Delay}\n", g.start, g.start)
			}
		}
		b.WriteString("}}\n")
	}
	fmt.Fprintf(b, "if check!=nil{r.Check=func()error{\n%sreturn check(s)}}}\n", syncFields.String())
}

// A small scalar world is cheaper to encode directly. For larger worlds
// and strings reuse the digest between steps that cannot change it.
func (q *scenario) replayState(b *bytes.Buffer) {
	p := q.groups[0].actor
	cache := len(p.fields) >= 8
	for _, v := range p.fields {
		cache = cache || v.typ == "string" || strings.HasPrefix(v.typ, "[")
	}
	if !cache || !q.hasAccess() {
		if p.controlled {
			b.WriteString("r.State=w.EncodeState\n")
		} else {
			fmt.Fprintf(b, "r.State=func(s *schedtest.State){encode%s(w,s)}\n", upperFirst(p.world))
		}
		return
	}
	for i := range p.fields {
		fmt.Fprintf(b, "var part%d schedtest.Fragment\n", i)
	}
	b.WriteString("r.State=func(h *schedtest.State){\n")
	for i, v := range p.fields {
		fmt.Fprintf(b, "part%d.Append(h,func(s *schedtest.State){\n", i)
		p.writeShared(b, v)
		b.WriteString("})\n")
	}
	b.WriteString("}\nr.Before=func(c schedtest.Choice){a:=access(&s,c.Actor)\n")
	for i := range p.fields {
		fmt.Fprintf(b, "if a.Unknown||a.Write&%d!=0{part%d.Invalidate()}\n", uint64(1)<<i, i)
	}
	b.WriteString("}\n")
}
