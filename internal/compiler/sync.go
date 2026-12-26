package compiler

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/types"
	"slices"
	"strings"
)

// syncKind says which operation on a lock or condition of the world an
// instruction performs. Every switch over it lists all kinds that can reach
// it, so a new one fails until each place handles it.
type syncKind uint8

const (
	notSync syncKind = iota // anything else, including the gates of primitive
	lockMutex
	unlockLock
	deferUnlock // unlocks when the actor returns
	waitCond
	signalCond
	broadcastCond
)

// gate reports whether the scheduler can suspend the actor at the operation.
func (k syncKind) gate() bool {
	switch k {
	case lockMutex, waitCond, signalCond:
		return true
	case notSync, unlockLock, deferUnlock, broadcastCond:
		return false
	}
	panic(k.unexpected("gate"))
}

// unexpected describes a kind that the generated code named by what does
// not cover.
func (k syncKind) unexpected(what string) string {
	return fmt.Sprintf("schedgen: no %s for synchronization kind %d", what, k)
}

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

// callsTryLock reports whether the package's source calls TryLock or TryRLock
// on a sync.RWMutex.
func (p *source) callsTryLock() bool {
	return slices.ContainsFunc(p.files, func(file *ast.File) bool {
		found := false
		if !p.generated[file] {
			ast.Inspect(file, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && strings.HasPrefix(id.Name, "Try") {
					fn, ok := p.info.Uses[id].(*types.Func)
					if ok && fn.Signature().Recv() != nil && syncType(pointee(fn.Signature().Recv().Type())) == "sync.RWMutex" {
						found = true
					}
				}
				return !found
			})
		}
		return found
	})
}

// held returns a LockState that is locked while the condition's locker is
// held, for Count, Signal and Broadcast. A condition over RLocker accepts
// either side of the RWMutex, since writers usually notify readers.
func (p *program) held(cond string) string {
	l := p.lockers[cond]
	switch {
	case l.read:
		return "schedtest.LockState(w." + l.field + ".Writing||w." + l.field + ".Readers>0)"
	case l.rw:
		return "schedtest.LockState(w." + l.field + ".Writing)"
	}
	return "w." + l.field
}

// syncOffer emits choices for synchronization gates. Wait has already released
// the lock and only needs to reacquire it. Signal yields when it can choose
// among waiters.
func (p *program) syncOffer(i instruction) string {
	if i.ready != "" {
		return "return " + i.label + "," + i.ready
	}
	switch i.sync {
	case notSync:
		return fmt.Sprintf("return %s,%d", i.label, i.variants)
	case lockMutex:
		return fmt.Sprintf("return %q,%s.Ready()", "lock "+i.receiver, "w."+i.receiver)
	case waitCond:
		// A write locker only needs the notification here. Its lock
		// gate follows.
		l, m := p.lockers[i.receiver], p.held(i.receiver)
		switch {
		case l.read:
			m = "schedtest.LockState(w." + l.field + ".CanRead()==0)"
		case l.rw:
			m = "false"
		}
		return fmt.Sprintf("return %q,w.%s.Ready(%s,id)", "reacquire "+i.receiver, i.receiver, m)
	case signalCond:
		count := fmt.Sprintf("w.%s.Count(%s)", i.receiver, p.held(i.receiver))
		if p.lockers[i.receiver].read {
			// Another reader may wake every waiter while Signal is parked.
			count = "max(1," + count + ")"
		}
		return fmt.Sprintf("return %q,%s", "signal "+i.receiver, count)
	}
	panic(i.sync.unexpected("offer"))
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
		switch i.sync {
		case notSync:
		case lockMutex:
			i.stmt = "w." + i.receiver + ".Lock()"
		case waitCond:
			l := p.lockers[i.receiver]
			switch {
			case l.read:
				i.stmt = "w." + l.field + ".RLock()"
			case l.rw:
				i.stmt = "w." + l.field + ".Request()"
			default:
				i.stmt = "w." + l.field + ".Lock()"
			}
		case signalCond:
			i.stmt = fmt.Sprintf("w.%s.Signal(%s,variant)", i.receiver, p.held(i.receiver))
		default:
			panic(i.sync.unexpected("resumption"))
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
			switch i.sync {
			case notSync, lockMutex:
			case waitCond:
				switch l := p.lockers[i.receiver]; {
				case l.read:
					fmt.Fprintf(b, "w.%s.RUnlock()\nw.%s.Add(id)\n", l.field, i.receiver)
				case l.rw:
					fmt.Fprintf(b, "w.%s.Unlock()\nw.%s.Add(id)\n", l.field, i.receiver)
				default:
					fmt.Fprintf(b, "w.%s.Wait(&w.%s,id)\n", i.receiver, l.field)
				}
			case signalCond:
				m := p.held(i.receiver)
				fmt.Fprintf(b, "if w.%s.Count(%s)>1{return}\nw.%s.Signal(%s,0)\nf.PC=%d\n", i.receiver, m, i.receiver, m, p.pc(i.next))
				continue
			default:
				panic(i.sync.unexpected("suspension"))
			}
			b.WriteString("return\n")
			continue
		}
		switch i.sync {
		case notSync, unlockLock:
		case deferUnlock:
			unlock = i.stmt[len("defer "):]
			i.stmt = ""
		case broadcastCond:
			i.stmt = fmt.Sprintf("w.%s.Broadcast(%s)", i.receiver, p.held(i.receiver))
		default:
			panic(i.sync.unexpected("action"))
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
