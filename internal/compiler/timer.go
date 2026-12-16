package compiler

import (
	"bytes"
	"fmt"
)

// clock uses a negative deadline to mark a started callback. Its program
// counter determines the next step from then on.
func (q *scenario) clock(b *bytes.Buffer, state string) {
	if !q.timed {
		return
	}
	for _, g := range q.groups {
		if g.delay != 0 {
			fmt.Fprintf(b, "plan.Initial.Timer%d=%d\n", g.start, g.delay)
		}
	}
	fmt.Fprintf(b, "delay:=func(s *%s)time.Duration{var d time.Duration\n", state)
	for _, g := range q.groups {
		if g.delay != 0 {
			fmt.Fprintf(b, "if t:=s.Timer%d;t>0&&(d==0||t<d){d=t}\n", g.start)
		}
	}
	fmt.Fprintf(b, "return d}\nobservers.Delay=delay\nplan.Delay=func(s %s)time.Duration{return delay(&s)}\n", state)
}

// advance emits the clock step that subtracts elapsed time from pending
// timers.
func (q *scenario) advance(b *bytes.Buffer) {
	if !q.timed {
		return
	}
	b.WriteString("if id<0{\n")
	for _, g := range q.groups {
		if g.delay != 0 {
			fmt.Fprintf(b, "if s.Timer%d>0{s.Timer%d-=c.Delay}\n", g.start, g.start)
		}
	}
	b.WriteString("return}\n")
}
