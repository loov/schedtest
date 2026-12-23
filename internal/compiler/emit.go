package compiler

import (
	"bytes"
	"fmt"
	"go/types"
	"strings"
)

// worldType names the shared state used by the actor's generated code.
func (p *program) worldType() string {
	if p.controlled {
		return lowerFirst(p.world) + "Controlled"
	}
	return p.world
}

// writeWorld emits shared storage and the code that records it for state
// comparison.
func (p *program) writeWorld(b *bytes.Buffer) {
	if !p.controlled {
		encoderHeader(b, p.world)
		for _, v := range p.fields {
			p.writeShared(b, v)
		}
		b.WriteString("}\n")
		return
	}
	p.writeSnapshot(b)
	if p.extended {
		fmt.Fprintf(b, "\n// EncodeState records shared data and synchronization state for replay.\nfunc(w *%s)EncodeState(s *schedtest.State){s.Add(\"world\",w)}\n", p.snapshot())
		return
	}
	name := p.worldType()
	fmt.Fprintf(b, "\n// %[1]s uses scheduler-controlled locks during replay.\ntype %[1]s struct{\n", name)
	for _, v := range p.fields {
		typ := v.typ
		if typ == "sync.Mutex" {
			typ = "*schedtest.Mutex"
		}
		if typ == "sync.Cond" {
			typ = "*schedtest.Cond"
		}
		fmt.Fprintf(b, "%s %s\n", v.name, typ)
	}
	fmt.Fprintf(b, "}\n\n// new%[1]s binds the world's synchronization objects to r.\nfunc new%[1]s(r *schedtest.Run)*%s{ w:=new(%s)\n", upperFirst(name), name, name)
	for _, v := range p.fields {
		if v.typ == "sync.Mutex" {
			fmt.Fprintf(b, "w.%s=r.NewMutex(%q)\n", v.name, v.name)
		}
	}
	for _, v := range p.fields {
		if v.typ == "sync.Cond" {
			fmt.Fprintf(b, "w.%s=w.%s.NewCond(%q)\n", v.name, p.lockers[v.name].field, v.name)
		}
	}
	b.WriteString("return w}\n")
	fmt.Fprintf(b, "\n// EncodeState records the data fields. The scheduler tracks locks separately.\nfunc(w *%s) EncodeState(s *schedtest.State){\n", name)
	for _, v := range p.fields {
		if !strings.HasPrefix(v.typ, "sync.") {
			p.writeShared(b, v)
		}
	}
	b.WriteString("}\n")
}

// writeFrame emits an actor's saved program counter and locals that cross
// scheduling points.
func (p *program) writeFrame(b *bytes.Buffer) {
	name := p.name + "Frame"
	pcType := "int"
	if len(p.code) <= 128 {
		pcType = "int8"
	} else if len(p.code) <= 32768 {
		pcType = "int16"
	}
	// Keep word-aligned locals together. The runtime can hash a frame
	// of integers as a single block when it has no padding.
	for _, v := range p.locals {
		if v.typ != "bool" {
			pcType = "int"
			break
		}
	}
	fmt.Fprintf(b, "\n// %[1]s holds a suspended actor. A negative PC marks completion.\ntype %[1]s struct{ PC %s\n", name, pcType)
	for _, v := range p.locals {
		fmt.Fprintf(b, "%s %s\n", v.name, v.typ)
	}
	fmt.Fprintf(b, "}\n\n// EncodeState appends the saved continuation to the state key.\nfunc (f *%s) EncodeState(s *schedtest.State){ s.Int(int(f.PC))\n", name)
	for _, v := range p.locals {
		p.writeValue(b, "f", v)
	}
	b.WriteString("}\n")
	if p.extended {
		p.writeAwaitLoop(b, name)
		p.writeSyncResume(b, name)
		return
	}
	if !p.controlled {
		p.writeResumable(b, name)
		return
	}
	fmt.Fprintf(b, "\n// Run executes the actor using scheduler-controlled synchronization.\nfunc(f *%s) Run(a *schedtest.Actor,w *%s){a.Track(f)\n", name, p.worldType())
	p.writeTemps(b)
	b.WriteString("for f.PC>=0 {switch f.PC {\n")
	for pc, i := range p.code {
		fmt.Fprintf(b, "case %d:\n", p.pc(pc))
		i.next, i.other = p.pc(i.next), p.pc(i.other)
		if i.gate() {
			p.clearDead(b, i)
		}
		if i.variants != 0 {
			fmt.Fprintf(b, "variant:=a.Choose(%s,%d)\nif variant<0{return}\n", i.label, i.variants)
		}
		i.writeAction(b)
	}
	fmt.Fprintf(b, "}}\n*f=%s{PC:-1}}\n", name)
	p.writeSyncResume(b, name)
}

// writeAwaitLoop emits a retry loop so a blocked operation rechecks readiness
// after another actor runs.
func (p *program) writeAwaitLoop(b *bytes.Buffer, name string) {
	params, init, args := "", "", "w"
	if p.extended {
		params, args = ",id int", "w,id"
	} else if p.queued {
		init, args = "id:=a.Index()\n", "w,id"
	}
	fmt.Fprintf(b, "\n// Run waits for each operation to become ready before resuming the actor.\nfunc(f *%s) Run(a *schedtest.Actor,w *%s%s){a.Track(f)\n%s", name, p.snapshot(), params, init)
	fmt.Fprintf(b, ` for f.PC>=0{
 label,_:=f.Offer(%[1]s)
%[2]s v:=a.Await(label,func()int{_,n:=f.Offer(%[1]s);return n})
 if v<0{return}
 f.Resume(%[1]s,v)
 }
}
`, args, p.memberLabel())
}

// memberLabel emits the statement that names a group member at its entry
// step, matching the plan's Offer.
func (p *program) memberLabel() string {
	if p.member == "" {
		return ""
	}
	return "if f.PC==0{id:=a.Index();label=" + p.member + "}\n"
}

// writeValue emits state encoding for one world or frame field.
func (p *program) writeValue(b *bytes.Buffer, receiver string, v variable) {
	// valueName records every array type, and lowering has already
	// rejected fields and locals encode cannot represent, so the node only
	// positions an internal error.
	if t := p.values[v.typ]; t != nil && !scalar(t) {
		p.encode(b, p.files[0], t, receiver+"."+v.name, v.name, 0, map[types.Type]bool{})
		return
	}
	fmt.Fprintf(b, "s.%s(%s.%s)\n", strings.ToUpper(v.typ[:1])+v.typ[1:], receiver, v.name)
}

// writeAction emits an instruction's effect and the branch to its successor.
func (i instruction) writeAction(b *bytes.Buffer) {
	if i.condition != nil {
		fmt.Fprintf(b, "if %s{ f.PC=%d }else{ f.PC=%d }\n", i.test, i.next, i.other)
	} else {
		if i.stmt != "" {
			fmt.Fprintln(b, i.stmt)
		}
		if !i.panics {
			fmt.Fprintf(b, "f.PC=%d\n", i.next)
		}
	}
}

// writeResumable shares one transition function between Run and the copying
// scheduler for value-only worlds. Entry uses PC zero so a fresh frame can
// offer its first operation.
func (p *program) writeResumable(b *bytes.Buffer, name string) {
	args := ""
	if p.channels() {
		args = "w *" + p.world
		if p.queued {
			args += ",id int"
		}
	}
	fmt.Fprintf(b, "\n// Offer reports the pending operation and its enabled choice count.\nfunc(f *%s) Offer(%s) (string,int){ switch f.PC{\n", name, args)
	for pc, i := range p.code {
		if len(i.cases) > 0 {
			fmt.Fprintf(b, "case %d:\n", p.pc(pc))
			if p.queued {
				i.queuedOffers(b)
			} else {
				i.writeOffers(b)
			}
			continue
		}
		if i.variants > 0 {
			fmt.Fprintf(b, "case %d: return %s,%d\n", p.pc(pc), i.label, i.variants)
		}
	}
	b.WriteString("case -1:return \"\",0\ndefault:panic(\"invalid frame position\")}}\n")
	if p.channels() {
		p.writeAwaitLoop(b, name)
		p.writeResumeHeader(b, name, p.queued)
	} else {
		fmt.Fprintf(b, `
// Run asks the scheduler to choose a variant at each suspension point.
func(f *%s) Run(a *schedtest.Actor,w *%s){
 a.Track(f)
 for f.PC>=0{
  label,n:=f.Offer()
%s  v:=a.Choose(label,n)
  if v<0{return}
  f.Resume(w,v)
 }
}

// Resume applies the selected variant and stops at the next gate or return.
func(f *%s) Resume(w *%s, variant int){
`, name, p.world, p.memberLabel(), name, p.world)
		if p.recordsIndices() {
			fmt.Fprintf(b, "f.resume(w,variant,nil)}\n\n// resume records indexed writes when the search supplies a journal.\nfunc(f *%s)resume(w *%s,variant int,j *schedtest.Journal){\n", name, p.world)
		}
		b.WriteString("if _,n:=f.Offer();variant<0||variant>=n{panic(\"invalid variant\")}\n")
	}
	p.writeTemps(b)
	b.WriteString("switch f.PC{\n")
	for pc, i := range p.code {
		if i.variants == 0 {
			continue
		}
		fmt.Fprintf(b, "case %d:\n", p.pc(pc))
		if len(i.cases) > 0 {
			if p.queued {
				p.queuedSelection(b, i)
			} else {
				p.writeSelection(b, i)
			}
			continue
		}
		i.next = p.pc(i.next)
		i.writeAction(b)
	}
	b.WriteString("}\nfor f.PC>=0{switch f.PC{\n")
	for pc, i := range p.code {
		if i.variants != 0 {
			fmt.Fprintf(b, "case %d:\n", p.pc(pc))
			p.clearDead(b, i)
			b.WriteString("return\n")
			continue
		}
		fmt.Fprintf(b, "case %d:\n", p.pc(pc))
		i.next, i.other = p.pc(i.next), p.pc(i.other)
		i.writeAction(b)
	}
	fmt.Fprintf(b, "default:return}}\n*f=%s{PC:-1}\n}\n", name)
}

// pc maps an instruction index to its generated program counter, with zero
// reserved for entry.
func (p *program) pc(pc int) int {
	if pc == p.entry {
		return 0
	}
	if pc == 0 {
		return p.entry
	}
	return pc
}
