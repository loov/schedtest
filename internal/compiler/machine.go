package compiler

import (
	"fmt"
	"go/types"
	"path/filepath"
	"strconv"

	"golang.org/x/tools/go/ssa"
)

// Machine builds a snapshot and its factory. The linker binds all
// package-level names when it adds the source to the test overlay.
func (cfg Config) Machine(fn *ssa.Function) (Source, error) {
	c, err := cfg.prepare(fn)
	if err != nil {
		return nil, err
	}
	var src Source
	src.Line("package %s", fn.Pkg.Pkg.Name())
	src.Line("import @st %q", "github.com/loov/schedtest")
	if c.zeroInput {
		src.Line("import @reflect %q", "reflect")
	}
	if c.bits {
		src.Line("import @bits %q", "math/bits")
	}
	if c.clock {
		src.Line("import @time %q", "time")
	}
	if c.dynamicBuffer || len(c.shared) > 0 || c.prints || c.formats.UsesFmt() || c.clock || c.groupSize != "" {
		src.Line("import @fmt %q", "fmt")
	}
	c.formats.Declare(&src)
	j := c.journal()
	src.Line("%s", c.emit())
	actors := "len(initial.Actors)"
	labels, offer, valueOffer := Fragment("@worldSSALabels"), Fragment("(*@worldSSA).Offer"), "s.Offer(id)"
	if c.inputType == "" {
		src.Line("func @machineSSA() @st.Machine[@worldSSA]{var initial @worldSSA;initial.Init()")
	} else {
		src.Line("func @machineSSA(input %s)(@st.Machine[@worldSSA],error){var initial @worldSSA", c.inputType)
		args := "input"
		if c.dynamicLabels {
			// Freeze a private copy for this case. All snapshots share the
			// same labels, but compiling a second case cannot overwrite them.
			src.Line("labels:=@worldSSALabels")
			src.Line("offer:=func(w *@worldSSA,id int)(string,int){return w.Offer(id,labels[:])}")
			labels, offer, valueOffer = "labels", "offer", "offer(&s,id)"
			args += ",labels[:]"
		}
		src.Line("count,err:=initial.Init(%s);if err!=nil{return @st.Machine[@worldSSA]{},err}", args)
		actors = "count"
	}
	if c.groupSize != "" {
		call := c.entries[c.groupStart].call
		pos := call.Parent().Prog.Fset.Position(call.Pos())
		site := fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
		limit := len(c.entries) - c.groupStart
		src.Line(`if count<1||count>%d{return @st.Machine[@worldSSA]{},@fmt.Errorf("%%s: group size %%d outside 1..%d",%q,count)}`, limit, limit, site)
		src.Line("active:=%d+count;for i:=active;i<len(initial.Actors);i++{initial.Actors[i].pc=%d}", c.groupStart, c.lastPC+1)
		actors = "active"
	}
	c.emitAccess(&src, j)
	apply := "s.Resume(c.Actor,c.Variant)"
	tracked := apply
	if len(c.tracked) > 0 {
		tracked = "s.resume(c.Actor,c.Variant,j)"
	}
	if c.clock {
		advance := "if c.Actor<0{s.Now+=int64(c.Delay)"
		if len(c.timers) > 0 {
			advance += ";s.expire()"
		}
		advance += "}else{"
		apply = advance + apply + "}"
		tracked = advance + tracked + "}"
	}
	src.Line(`
  m := @st.Machine[@worldSSA]{
   Initial:initial,
   Unstarted:func(w @worldSSA,id int)bool{return w.Actors[id].pc==0},
   Actors: %[3]s,
   Access: func(s @worldSSA,id int)@st.Access{return access(&s,id)},
   Mutation: &@st.Mutation[@worldSSA]{
    Bind: bind,
    Offer: %[4]s,
    Access: access,
    Apply: func(s *@worldSSA,c @st.Choice){%[1]s},
    ApplyTracked: func(s *@worldSSA,c @st.Choice,j *@st.Journal){%[2]s},
   },
   Offer: func(s @worldSSA, id int)(string,int){return %[5]s},
   Resume: func(s @worldSSA,c @st.Choice) @worldSSA {%[1]s;return s},
  }
 `, apply, tracked, actors, offer, valueOffer)
	if c.views.pool != nil || len(c.nodes.kinds) > 0 {
		src.Line("m.Mutation.SharedFrames=true")
	}
	c.bindObservers(&src)
	if !c.memory {
		c.bindGroups(&src)
		c.bindChannelHistory(&src)
	}
	c.bindChoices(&src)
	c.bindLanes(&src)
	src.Line(`
  @st.BindLabels(&m,%s[:m.Actors])
  initial.Predicates(func(name string,cover bool,f func(*@worldSSA)bool){
   @st.BindPredicate(&m,name,func(s @worldSSA)bool{return f(&s)},cover)
  })
 `, labels)
	for i, item := range c.checks {
		switch item.kind {
		case eventualCheck:
			src.Line("m.Eventually=func(w @worldSSA)bool{return w.check%d()}", i)
		case responseCheck:
			src.Line("m.Responses=append(m.Responses,@st.Response[@worldSSA]{Name:%q,When:func(w @worldSSA)bool{return w.check%d()},Then:func(w @worldSSA)bool{return w.check%d()}})", item.name, i-1, i)
		}
	}
	cfg.observations(c, &src, labels)
	c.bindEntry(&src)
	if c.inputType == "" {
		src.Line("return m}")
	} else {
		src.Line("return m,nil}")
	}
	return src, nil
}

// Starting an actor early is safe when its first instruction only
// parks the actor. A preceding load, even for an argument, could see
// another actor's write and must keep its place in the schedule.
func (c *compiler) independentEntry(fn *ssa.Function) bool {
	for _, ins := range c.code(fn.Blocks[0]) {
		if _, debug := ins.(*ssa.DebugRef); debug {
			continue
		}
		x, ok := ins.(*ssa.Call)
		if !ok || !c.gates[x] || c.gaps[x] {
			return false
		}
		if use := c.mutex.uses[x]; use.cell != nil {
			return use.op == c.mutex.lock
		}
		target := c.callee(x)
		return target != nil && target.Object() == c.choose && c.dynamic[ins] == nil
	}
	return false
}

func (c *compiler) bindEntry(src *Source) {
	var ids []int
	if !c.memory && !c.clock && len(c.checks) == 0 && len(c.ops) == 0 && c.lanes == nil {
		for id, e := range c.entries {
			if c.independentEntry(e.fn) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		src.Line("@st.BindEntry(&m,nil)")
		return
	}
	src.Line("@st.BindEntry(&m,func(id int)bool{switch id{")
	for _, id := range ids {
		src.Line("case %d:return true", id)
	}
	src.Line("};return false})")
}

func (c *compiler) bindObservers(src *Source) {
	canFail := c.metered || c.depth == c.limit || len(c.faults) > 0
	check := canFail
	for _, item := range c.checks {
		check = check || item.kind == invariantCheck
	}
	canBlock := len(c.blocked) > 0 || len(c.ops) > 0 || len(c.timerReceive) > 0
	if !check && !canBlock && !c.clock {
		return
	}
	src.Line("var observe @st.Observers[@worldSSA]")
	if c.clock {
		c.bindClock(src)
	}
	if check {
		src.Line("check:=func(w *@worldSSA)error{")
		if canFail {
			src.Line(`for i:=range w.Actors{
     s:=&w.Actors[i]
     if s.pc<=%d {continue}
     if limit:=s.limit();limit!="" {return @st.Limitation(limit)}
     msg,panicType,assertion:=s.Fault()
     if assertion {return @st.Violation(msg)}
     if panicType!="" {return @st.NewModelPanic(msg,panicType)}
     return @st.Fault(msg)
    }`, c.lastPC+1)
		}
		src.Line(`if site:=w.Invariant();site!=""{return @st.Violation(site)}
    return nil
   }
   observe.Check=check
   m.Check=func(w @worldSSA)error{return check(&w)}`)
	}
	if canBlock {
		src.Line(`terminal:=func(w *@worldSSA)error{
    for i:=range w.Actors{if !w.Actors[i].Done(){return @st.Deadlock(i)}}
    return nil
   }
   observe.Terminal=terminal
   m.Terminal=func(w @worldSSA)error{return terminal(&w)}`)
	}
	src.Line("m.BindObservers(observe)")
}

func (cfg Config) observations(c *compiler, src *Source, labels string) {
	site := func(ins ssa.Instruction) string {
		fset := ins.Parent().Prog.Fset
		pos := fset.Position(ins.Pos())
		text := fmt.Sprintf(" ./%s:%d", filepath.Base(pos.Filename), pos.Line)
		if cfg.Source != nil {
			if line := cfg.Source(fset.PositionFor(ins.Pos(), false)); line != "" {
				text += "  " + line
			}
		}
		return text
	}
	src.Line("m.Site=func(w @worldSSA,id int)string{label:=%s[id];switch w.Actors[id].pc{case 0:switch id{", labels)
	for i, v := range c.entries {
		src.Line("case %d:return label+%q", i, site(v.call))
	}
	src.Line("}")
	for _, g := range c.offers {
		src.Line("case %d:return label+%q", g.pc, site(g.ins))
	}
	src.Line("};return label}")
	if len(c.shared) == 0 && !c.clock {
		return
	}
	src.Line("m.Changes=func(a,b @worldSSA)[]@st.Change{var diff []@st.Change")
	if c.clock {
		src.Line(`if a.Now!=b.Now{diff=append(diff,@st.Change{Field:"clock",Before:@fmt.Sprint(a.Now),After:@fmt.Sprint(b.Now)})}`)
	}
	fields := make([]string, len(c.shared))
	for i, v := range c.shared {
		fields[i] = v.label
	}
	distinguishLabels(fields)
	for i, v := range c.shared {
		emitChange(src.Line, fields[i], "Shared."+v.field, v.typ.Underlying(), v.shift)
	}
	src.Line("return diff}")
}

// distinguishLabels reserves runtime paths and gives repeated captures
// a stable identity based on their slot in the snapshot.
func distinguishLabels(labels []string) {
	counts := map[string]int{"clock": 1, "heap": 1}
	for _, name := range labels {
		counts[name]++
	}
	for id, name := range labels {
		if counts[name] > 1 {
			labels[id] = name + "#" + strconv.Itoa(id)
		}
	}

}

// emitChange formats a scalar or array slot during diagnostic replay.
func emitChange(line func(string, ...any), label, field string, t types.Type, shift int) {
	name := strconv.Quote(label)
	array, ok := t.(*types.Array)
	if ok {
		t = array.Elem()
		line("for i:=range a.%s{", field)
		field += "[i]"
		index := "i"
		if shift != 0 {
			index += "<<" + strconv.Itoa(shift)
		}
		name = Fragment(`@fmt.Sprint(%s,"[",%s,"]")`, name, index)
	}
	show := pattern("@fmt.Sprint(%s)")
	if basic, ok := t.Underlying().(*types.Basic); ok && basic.Info()&types.IsString != 0 {
		show = pattern(`@fmt.Sprintf("%%q",%s)`)
	}
	line("if a.%s!=b.%s{diff=append(diff,@st.Change{Field:%s,Before:%s,After:%s})}", field, field, name, fmt.Sprintf(show, "a."+field), fmt.Sprintf(show, "b."+field))
	if ok {
		line("}")
	}
}
