package compiler

import (
	"bytes"
	"fmt"
	"strings"
)

// Copy the shared fields into the frame snapshot only when the caller
// supplied a check and all actors have stopped.
func (q *scenario) replay(b *bytes.Buffer, state string) {
	p := q.groups[0].actor
	fmt.Fprintf(b, "plan.Setup=func(r *schedtest.Run,s %s,check func(%s)error){\n", state, state)
	var syncFields bytes.Buffer
	if p.controlled && !p.extended {
		fmt.Fprintf(b, "w:=New%s(r)\n", p.worldType())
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
		cache = cache || v.typ == "string"
	}
	if !cache || !q.hasAccess() {
		b.WriteString("r.State=w.EncodeState\n")
		return
	}
	b.WriteString(`
 var world schedtest.Fragment
 r.State=func(h *schedtest.State){world.Append(h,w.EncodeState)}
 r.Before=func(c schedtest.Choice){
 a:=access(&s,c.Actor)
 if a.Unknown||a.Write!=0{world.Invalidate()}
 }
 `)
}
