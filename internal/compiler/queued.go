package compiler

import (
	"bytes"
	"fmt"
)

// declareQueue emits channel storage with room to track waiting actors.
func (a allocation) declareQueue(b *bytes.Buffer, actors int) {
	fmt.Fprintf(b, `
// %[1]s stores the channel buffer and one wait slot per actor.
type %[1]s struct{Data [%[2]d]%[3]s;N int;Closed bool;Slots [%[4]d]schedtest.ChannelSlot[%[3]s]}

// encode records the buffered values and pending transfers.
func(v *%[1]s)encode(s *schedtest.State){s.Add("",v)}

// view lets channel operations update this copy of the queue in place.
func(v *%[1]s)view()schedtest.ChannelView[%[3]s]{
 return schedtest.ChannelView[%[3]s]{Buffer:v.Data[:],N:&v.N,Closed:&v.Closed,Slots:v.Slots[:]}
}
`, a.typ, a.size, a.elem, actors)
}

// available returns the readiness test for this operation against the
// channel's queue.
func (c communication) available() string {
	switch c.method {
	case "send":
		return c.field + ".view().CanSend()"
	case "receive":
		return c.field + ".view().CanReceive()"
	default:
		return "true"
	}
}

// queuedOffers emits the choices available to an actor using queued channels.
func (i instruction) queuedOffers(b *bytes.Buffer) {
	b.WriteString("n:=0\n")
	for _, c := range i.cases {
		if c.field == "" {
			continue
		}
		fmt.Fprintf(b, "if slot:=%s.Slots[id];slot.Done{return %s,1}else if slot.Rank>0{return %s,0}\n", c.field, i.label, i.label)
		fmt.Fprintf(b, "if %s{n++}\n", c.available())
	}
	fmt.Fprintf(b, "return %s,max(n,1)\n", i.label)
}

// queuedSelection emits the selected transfer and updates the actors waiting
// on the channel.
func (p *program) queuedSelection(b *bytes.Buffer, i instruction) {
	fallback := -2
	for _, c := range i.cases {
		if c.field == "" {
			fallback = c.next
			continue
		}
		if c.method == "close" {
			continue
		}
		fmt.Fprintf(b, "if %s.Slots[id].Done{", c.field)
		if c.method == "receive" && c.value != nil {
			fmt.Fprintf(b, "%s=", c.value.render(p.frame))
		}
		fmt.Fprintf(b, "%s.view().Take(id);f.PC=%d;break}\n", c.field, p.pc(c.next))
	}
	for j, c := range i.cases {
		if c.field == "" {
			continue
		}
		fmt.Fprintf(b, "if %s{if variant==0{", c.available())
		switch c.method {
		case "close":
			fmt.Fprintf(b, "%s.view().Close(w.cancelWait)", c.field)
		case "send":
			fmt.Fprintf(b, "%s.view().Send(%s,w.cancelWait)", c.field, c.value.render(p.frame))
		case "receive":
			if c.value != nil {
				fmt.Fprintf(b, "%s=", c.value.render(p.frame))
			}
			fmt.Fprintf(b, "%s.view().Receive(w.cancelWait)", c.field)
		}
		b.WriteByte('\n')
		p.finishCase(b, c.next, i.cases[j+1:])
	}
	if fallback != -2 {
		fmt.Fprintf(b, "f.PC=%d\n", p.pc(fallback))
		return
	}
	for j, c := range i.cases {
		if c.method == "close" {
			continue
		}
		v := c.field + ".Slots[id].Value"
		if c.method == "send" {
			v = c.value.render(p.frame)
		}
		fmt.Fprintf(b, "%s.view().Park(id,%d,%t,%s)\n", c.field, j+1, c.method == "send", v)
	}
	b.WriteString("return\n")
}
