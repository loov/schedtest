package compiler

import (
	"bytes"
	"fmt"
)

// snapshot names the copyable form of the shared world.
func (p *program) snapshot() string {
	if p.controlled {
		return lowerFirst(p.world) + "Snapshot"
	}
	return p.world
}

// writeSnapshot emits the shared fields with locks and waiters represented as
// values.
func (p *program) writeSnapshot(b *bytes.Buffer) {
	fmt.Fprintf(b, "\n// %[1]s holds shared data and synchronization state by value.\ntype %[1]s struct{\n", p.snapshot())
	for _, v := range p.fields {
		typ := v.typ
		if t := primitiveType[typ]; t != "" {
			typ = t
		}
		switch typ {
		case "sync.Mutex":
			typ = "schedtest.LockState"
		case "sync.Cond":
			typ = "schedtest.Waiters"
		}
		fmt.Fprintf(b, "%s %s\n", v.name, typ)
	}
	b.WriteString("}\n")
}

// lock returns the expression for the world's mutex, or an empty string if
// absent.
func (p *program) lock() string {
	for _, v := range p.fields {
		if v.typ == "sync.Mutex" {
			return "w." + v.name
		}
	}
	return ""
}

// syncOffer emits choices for synchronization gates. Wait has already released
// the lock and only needs to reacquire it. Signal yields when it can choose
// among waiters.
func (p *program) syncOffer(i instruction) string {
	if i.ready != "" {
		return "return " + i.label + "," + i.ready
	}
	switch i.method {
	case "Lock":
		return fmt.Sprintf("return %q,%s.Ready()", "lock "+i.receiver, "w."+i.receiver)
	case "Wait":
		return fmt.Sprintf("return %q,w.%s.Ready(%s,id)", "reacquire "+i.receiver, i.receiver, p.lock())
	case "Signal":
		return fmt.Sprintf("return %q,w.%s.Count(%s)", "signal "+i.receiver, i.receiver, p.lock())
	}
	return fmt.Sprintf("return %s,%d", i.label, i.variants)
}

// writeResumeHeader starts a resume method with an actor ID when the operation
// needs one.
func (p *program) writeResumeHeader(b *bytes.Buffer, name string, withID bool) {
	id, args := "", "w"
	if withID {
		id, args = "id,", "w,id"
	}
	fmt.Fprintf(b, "\n// Resume applies the selected variant and stops at the next gate or return.\nfunc(f *%s) Resume(w *%s,%svariant int){\n", name, p.snapshot(), id)
	fmt.Fprintf(b, "if _,n:=f.Offer(%s);variant<0||variant>=n{panic(\"invalid variant\")}\n", args)
}

// writeSyncResume emits the state changes that complete a synchronization
// gate.
func (p *program) writeSyncResume(b *bytes.Buffer, name string) {
	fmt.Fprintf(b, "\n// Offer reports the pending operation and its enabled choice count.\nfunc(f *%s) Offer(w *%s,id int)(string,int){switch f.PC{\n", name, p.snapshot())
	for pc, i := range p.code {
		if i.gate() {
			fmt.Fprintf(b, "case %d:%s\n", p.pc(pc), p.syncOffer(i))
		}
	}
	b.WriteString("case -1:return \"\",0\ndefault:panic(\"invalid frame position\")}}\n")
	p.writeResumeHeader(b, name, true)
	p.writeTemps(b)
	b.WriteString("switch f.PC{\n")
	for pc, i := range p.code {
		if !i.gate() {
			continue
		}
		fmt.Fprintf(b, "case %d:\n", p.pc(pc))
		switch i.method {
		case "Lock":
			i.stmt = "w." + i.receiver + ".Lock()"
		case "Wait":
			i.stmt = p.lock() + ".Lock()"
		case "Signal":
			i.stmt = fmt.Sprintf("w.%s.Signal(%s,variant)", i.receiver, p.lock())
		}
		i.next = p.pc(i.next)
		i.writeAction(b)
	}
	b.WriteString("}\nfor f.PC>=0{switch f.PC{\n")
	unlock := ""
	for pc, i := range p.code {
		fmt.Fprintf(b, "case %d:\n", p.pc(pc))
		if i.gate() {
			p.clearDead(b, i)
			switch i.method {
			case "Wait":
				fmt.Fprintf(b, "w.%s.Wait(&%s,id)\n", i.receiver, p.lock())
			case "Signal":
				fmt.Fprintf(b, "if w.%s.Count(%s)>1{return}\nw.%s.Signal(%s,0)\nf.PC=%d\n", i.receiver, p.lock(), i.receiver, p.lock(), p.pc(i.next))
				continue
			}
			b.WriteString("return\n")
			continue
		}
		if i.deferred {
			unlock = i.stmt[len("defer "):]
			i.stmt = ""
		}
		if i.method == "Broadcast" {
			i.stmt = fmt.Sprintf("w.%s.Broadcast(%s)", i.receiver, p.lock())
		}
		i.next, i.other = p.pc(i.next), p.pc(i.other)
		i.writeAction(b)
	}
	b.WriteString("default:panic(\"invalid frame position\")}}\n")
	if unlock != "" {
		fmt.Fprintln(b, unlock)
	}
	fmt.Fprintf(b, "*f=%s{PC:-1}}\n", name)
}
