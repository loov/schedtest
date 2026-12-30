package typed

import (
	"fmt"
	"path/filepath"

	link "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// Machine builds the overlay factory around the same declarations as
// Compile. Leave package-level identifiers for the linker to bind.
func (cfg Config) Machine(fn *ssa.Function) (link.Source, error) {
	c, err := cfg.prepare(fn, link.Fragment("@worldSSA"), true)
	if err != nil {
		return nil, err
	}
	var src link.Source
	src.Line("package %s", fn.Pkg.Pkg.Name())
	src.Line("import @st %q", "github.com/loov/schedtest")
	if c.clock {
		src.Line("import @time %q", "time")
	}
	if len(c.shared) > 0 || c.prints || c.formats.UsesFmt() || c.clock || c.groupSize != "" {
		src.Line("import @fmt %q", "fmt")
	}
	c.formats.Declare(&src)
	j := c.journal()
	src.Line("%s", c.emit())
	actors := "len(initial.Actors)"
	if c.groupSize != "" {
		call := c.entries[c.groupStart].call
		pos := call.Parent().Prog.Fset.Position(call.Pos())
		site := fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
		limit := len(c.entries) - c.groupStart
		src.Line("func @machineSSA(input %s)(@st.Machine[@worldSSA],error){var initial @worldSSA;count:=initial.Init(input)", c.inputType)
		src.Line(`if count<1||count>%d{return @st.Machine[@worldSSA]{},@fmt.Errorf("%%s: group size %%d outside 1..%d",%q,count)}`, limit, limit, site)
		src.Line("active:=%d+count;for i:=active;i<len(initial.Actors);i++{initial.Actors[i].pc=%d}", c.groupStart, c.lastPC+1)
		actors = "active"
	} else if c.inputType == "" {
		src.Line("func @machineSSA() @st.Machine[@worldSSA]{var initial @worldSSA;initial.Init()")
	} else {
		src.Line("func @machineSSA(input %s)(@st.Machine[@worldSSA],error){var initial @worldSSA;initial.Init(input)", c.inputType)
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
    Offer: (*@worldSSA).Offer,
    Access: access,
    Apply: func(s *@worldSSA,c @st.Choice){%[1]s},
    ApplyTracked: func(s *@worldSSA,c @st.Choice,j *@st.Journal){%[2]s},
   },
   Offer: func(s @worldSSA, id int)(string,int){return s.Offer(id)},
   Resume: func(s @worldSSA,c @st.Choice) @worldSSA {%[1]s;return s},
  }
 `, apply, tracked, actors)
	c.bindObservers(&src)
	if !c.memory {
		c.bindGroups(&src)
	}
	c.bindChoices(&src)
	c.bindLanes(&src)
	src.Line(`
  @st.BindLabels(&m,@worldSSALabels[:m.Actors])
  @st.BindEntry(&m,nil)
  initial.Predicates(func(name string,cover bool,f func(*@worldSSA)bool){
   @st.BindPredicate(&m,name,func(s @worldSSA)bool{return f(&s)},cover)
  })
 `)
	for i, item := range c.checks {
		switch item.kind {
		case eventualCheck:
			src.Line("m.Eventually=func(w @worldSSA)bool{return w.check%d()}", i)
		case responseCheck:
			src.Line("m.Responses=append(m.Responses,@st.Response[@worldSSA]{Name:%q,When:func(w @worldSSA)bool{return w.check%d()},Then:func(w @worldSSA)bool{return w.check%d()}})", item.name, i-1, i)
		}
	}
	cfg.observations(c, &src)
	if c.inputType == "" {
		src.Line("return m}")
	} else {
		src.Line("return m,nil}")
	}
	return src, nil
}

func (c *compiler) bindObservers(src *link.Source) {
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

func (cfg Config) observations(c *compiler, src *link.Source) {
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
	src.Line("m.Site=func(w @worldSSA,id int)string{label:=@worldSSALabels[id];switch w.Actors[id].pc{case 0:switch id{")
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
	for _, cell := range c.shared {
		if cell.array {
			src.Line(`for i,x:=range a.Shared.%s{if y:=b.Shared.%s[i];x!=y{
				diff=append(diff,@st.Change{Field:@fmt.Sprint(%q,"[",i<<%d,"]"),Before:@fmt.Sprint(x),After:@fmt.Sprint(y)})
			}}`, cell.field, cell.field, cell.label, cell.shift)
			continue
		}
		src.Line("if a.Shared.%[1]s!=b.Shared.%[1]s{diff=append(diff,@st.Change{Field:%[2]q,Before:@fmt.Sprint(a.Shared.%[1]s),After:@fmt.Sprint(b.Shared.%[1]s)})}", cell.field, cell.label)
	}
	src.Line("return diff}")
}
