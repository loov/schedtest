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
	c, err := cfg.prepare(fn, link.Fragment("@worldSSA"))
	if err != nil {
		return nil, err
	}
	var src link.Source
	src.Line("package %s", fn.Pkg.Pkg.Name())
	src.Line("import @st %q", "github.com/loov/schedtest")
	if len(c.shared) > 0 {
		src.Line("import @fmt %q", "fmt")
	}
	src.Line("%s", c.emit())
	src.Line(`func @machineSSA() @st.Machine[@worldSSA] {
  var initial @worldSSA
  initial.Init()
  access:=func(s *@worldSSA,id int)@st.Access{
   if s.HasShared(){return @st.Access{Write:1}}
   return @st.Access{}
  }
  m := @st.Machine[@worldSSA]{
   Initial:initial,
   Unstarted:func(w @worldSSA,id int)bool{return w.Actors[id].pc==0},
   Terminal:func(w @worldSSA)error{
    for i:=range w.Actors{if !w.Actors[i].Done(){return @st.Deadlock(i)}}
    return nil
   },
   Actors: len(initial.Actors),
   Access: func(s @worldSSA,id int)@st.Access{return access(&s,id)},
   Mutation: &@st.Mutation[@worldSSA]{
    Bind: func(j *@st.Journal,w *@worldSSA){
     if w.HasShared(){@st.TrackPart(j,&w.Shared)}
     for i:=range w.Actors{@st.TrackPart(j,&w.Actors[i])}
    },
    Offer: (*@worldSSA).Offer,
    Access: access,
    Apply: func(s *@worldSSA,c @st.Choice){s.Resume(c.Actor,c.Variant)},
   },
   Offer: func(s @worldSSA, id int)(string,int){return s.Offer(id)},
   Resume: func(s @worldSSA,c @st.Choice) @worldSSA {s.Resume(c.Actor,c.Variant);return s},
   Check: func(w @worldSSA)error {
    for i:=range w.Actors{
     s:=&w.Actors[i]
     if s.Limited {return @st.Limitation("typed execution limit")}
     msg,panicType,assertion:=s.Fault()
     if assertion {return @st.Violation(msg)}
     if panicType!="" {return @st.NewModelPanic(msg,panicType)}
     if msg!=""{return @st.Fault(msg)}
    }
    if site:=w.Invariant();site!=""{return @st.Violation(site)}
    return nil
   },
  }
  labels:=make([]string,m.Actors)
  for i:=range labels{labels[i],_=m.Initial.Offer(i)}
  @st.BindLabels(&m,labels)
  @st.BindEntry(&m,nil)
  initial.Predicates(func(name string,cover bool,f func(*@worldSSA)bool){
   @st.BindPredicate(&m,name,func(s @worldSSA)bool{return f(&s)},cover)
  })
 `)
	cfg.observations(c, &src)
	src.Line("return m}")
	return src, nil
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
	if len(c.shared) == 0 {
		return
	}
	src.Line("m.Changes=func(a,b @worldSSA)[]@st.Change{var diff []@st.Change")
	for _, cell := range c.shared {
		src.Line("if a.Shared.%[1]s!=b.Shared.%[1]s{diff=append(diff,@st.Change{Field:%[2]q,Before:@fmt.Sprint(a.Shared.%[1]s),After:@fmt.Sprint(b.Shared.%[1]s)})}", cell.field, cell.label)
	}
	src.Line("return diff}")
}
