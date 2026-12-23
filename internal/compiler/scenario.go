package compiler

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/loov/schedtest/internal/gosource"
)

// group assigns consecutive actor IDs to instances of the same program.
type group struct {
	delay    time.Duration
	actor    *program
	label    string
	start, n int
}

// member names an actor from the table built by the plan. A replaying
// frame computes its own label once when it starts.
func (g group) member() string {
	return fmt.Sprintf("labels%d[id-%d]", g.start, g.start)
}

// scenario combines actor groups, checks and timers into one test plan.
type scenario struct {
	setup    bool
	timed    bool
	name     string
	groups   []group
	checks   []string
	eventual string
	count    int
}

// add reserves the next count actor IDs for p.
func (q *scenario) add(p *program, name string, count int) {
	q.groups = append(q.groups, group{actor: p, label: name, start: q.count, n: count})
	q.count += count
}

// position formats a source site using the file's base name and line number.
func (s *source) position(n ast.Node) string {
	pos := s.fs.Position(n.Pos())
	return fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
}

// count requires a positive constant actor count within the compiler's limit.
func (s *source) count(e ast.Expr) int {
	v := s.info.Types[e].Value
	if v != nil && v.Kind() == constant.Int {
		if n, ok := constant.Int64Val(v); ok && n > 0 && n <= 1<<20 {
			return int(n)
		}
	}
	s.fail(e, "expected a positive constant group size up to 1048576")
	return 0
}

// scenario uses go/types to distinguish scenario variables from other free
// variables. Only scenario variables can become shared fields.
func (s *source) scenario(b *bytes.Buffer, fn *ast.FuncDecl) {
	s.defined(fn)
	s.useCode(fn)
	sig := s.info.Defs[fn.Name].Type().(*types.Signature)
	if fn.Recv != nil || sig.Params().Len() != 1 || !schedtestPointer(sig.Params().At(0).Type(), "Scenario") || sig.Results().Len() != 0 {
		s.fail(fn, "expected func(*schedtest.Scenario)")
	}
	q := scenario{name: fn.Name.Name, setup: true}
	s.claim(fn.Name, q.name)
	world := program{queued: marked(fn.Doc, "queued"), source: s, world: lowerFirst(q.name) + "World", names: map[types.Object]string{}}
	for _, st := range fn.Body.List {
		if alloc, ok := st.(*ast.AssignStmt); ok && q.count == 0 {
			world.allocate(alloc)
			continue
		}
		if d, ok := st.(*ast.DeclStmt); ok {
			decl := d.Decl.(*ast.GenDecl)
			if decl.Tok != token.VAR {
				s.fail(d, "expected only var declarations in a scenario, got "+decl.Tok.String())
			}
			if q.count != 0 {
				s.fail(d, "declare shared variables before the first actor")
			}
			for _, spec := range decl.Specs {
				v := spec.(*ast.ValueSpec)
				if len(v.Values) != 0 {
					s.fail(v, "expected zero-initialized shared variables")
				}
				for _, id := range v.Names {
					obj := s.info.Defs[id]
					if !sharedType(obj.Type()) || id.Name == "_" {
						s.fail(id, "expected shared int, bool or string")
					}
					world.fields = append(world.fields, variable{id.Name, world.valueName(obj.Type())})
					world.names[obj] = "w." + id.Name
				}
			}
			continue
		}
		n := 1
		if loop, ok := st.(*ast.RangeStmt); ok {
			if loop.Key != nil || len(loop.Body.List) != 1 {
				s.fail(loop, "expected for range N with one Go call")
			}
			n = s.count(loop.X)
			st = loop.Body.List[0]
		}
		expr, ok := st.(*ast.ExprStmt)
		if !ok {
			s.fail(st, "expected Go, Group, AfterFunc, Invariant or Eventually")
		}
		call, ok := expr.X.(*ast.CallExpr)
		if !ok {
			s.fail(st, "expected a scenario call")
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			s.fail(call, "expected a scenario method")
		}
		recv, ok := sel.X.(*ast.Ident)
		if !ok || s.info.Uses[recv] != sig.Params().At(0) || len(call.Args) == 0 {
			s.fail(call, "expected scenario receiver")
		}
		lit, ok := call.Args[len(call.Args)-1].(*ast.FuncLit)
		if !ok {
			s.fail(call, "expected an inline function")
		}
		switch sel.Sel.Name {
		case "Invariant", "Eventually":
			if n != 1 || len(lit.Body.List) != 1 {
				s.fail(lit, "expected one return expression")
			}
			ret, ok := lit.Body.List[0].(*ast.ReturnStmt)
			if !ok || len(ret.Results) != 1 {
				s.fail(lit, "expected one return expression")
			}
			predicate := world.expr(ret.Results[0])
			check := predicate.render(nil)
			if sel.Sel.Name == "Eventually" {
				if q.eventual != "" {
					s.fail(call, "expected one eventual condition")
				}
				q.eventual = check
				continue
			}
			failure := "!(" + check + ")"
			if predicate.op == token.NOT {
				failure = predicate.x.render(nil)
			}
			// Like Scenario.Invariant, report only the position. The rendered
			// check names generated storage, not the source expression.
			q.checks = append(q.checks, fmt.Sprintf("if %s{return schedtest.Violation(%q)}\n", failure, s.position(call)))
		case "Group", "Go", "AfterFunc":
			if sel.Sel.Name == "Group" {
				if n != 1 {
					s.fail(st, "nested group")
				}
				n = s.count(call.Args[1])
			}
			label := s.info.Types[call.Args[0]].Value
			if label == nil || label.Kind() != constant.String {
				s.fail(call, "expected constant actor name")
			}
			if sel.Sel.Name == "Go" && constant.StringVal(label) == "" {
				label = constant.MakeString(fmt.Sprintf("actor%d", q.count))
			}
			p := &program{queued: world.queued, source: s, name: fmt.Sprintf("%sActor%d", lowerFirst(q.name), len(q.groups)), world: world.world, allocations: world.allocations, fields: world.fields, names: maps.Clone(world.names)}
			params := s.typeOf(lit).(*types.Signature).Params()
			if params.Len() != 1 {
				s.fail(lit, "generated actors require func(*schedtest.Actor)")
			}
			a := params.At(0)
			p.names[a] = "a"
			p.private(lit.Body)
			p.entry = p.block(lit.Body, -1, -1)
			if sel.Sel.Name != "AfterFunc" {
				// Like Scenario.Go, wait at a step named after the actor
				// before running its body.
				p.code = append(p.code, instruction{site: s.position(call), label: strconv.Quote(constant.StringVal(label)), variants: 1, next: p.entry})
				p.entry = len(p.code) - 1
			}
			p.validate(lit)
			// Name members like Scenario.Group and Scenario.Go do.
			switch {
			case sel.Sel.Name == "Group":
				p.member = fmt.Sprintf(`%s+"["+strconv.Itoa(id-%d)+"]"`, strconv.Quote(constant.StringVal(label)), q.count)
			case sel.Sel.Name == "Go" && n > 1 && constant.StringVal(s.info.Types[call.Args[0]].Value) == "":
				p.member = `"actor"+strconv.Itoa(id)`
			}
			q.add(p, constant.StringVal(label), n)
			if sel.Sel.Name == "AfterFunc" {
				v := s.info.Types[call.Args[1]].Value
				if n != 1 || v == nil || v.Kind() != constant.Int {
					s.fail(call, "expected one timer with constant duration")
				}
				delay, ok := constant.Int64Val(v)
				if !ok || delay <= 0 {
					s.fail(call, "expected positive timer duration")
				}
				q.timed = true
				q.groups[len(q.groups)-1].delay = time.Duration(delay)
			}
		default:
			s.fail(call, "unsupported scenario method")
		}
	}
	if q.count == 0 {
		s.fail(fn, "scenario has no actors")
	}
	for _, a := range world.allocations {
		if world.queued && a.channel {
			a.declareQueue(b, q.count)
		} else {
			a.declare(b)
		}
	}
	fmt.Fprintf(b, "\n// %[1]s holds the shared variables of the scenario.\ntype %[1]s struct{\n", world.world)
	for _, v := range world.fields {
		fmt.Fprintf(b, "%s %s\n", v.name, v.typ)
	}
	b.WriteString("}\n")
	if world.queued {
		if !world.channels() {
			s.fail(fn, "queued scenario requires a channel")
		}
		fmt.Fprintf(b, "\n// cancelWait removes the actor from every channel queue.\nfunc(w *%s)cancelWait(id int){\n", world.world)
		for _, a := range world.allocations {
			if a.channel {
				fmt.Fprintf(b, "w.%s.view().Cancel(id)\n", a.field)
			}
		}
		b.WriteString("}\n")
	}
	world.writeWorld(b)
	for _, g := range q.groups {
		g.actor.writeFrame(b)
	}
	q.write(b)
}

// plans assembles scenarios described by directives that name separately
// declared actors.
func (s *source) plans(b *bytes.Buffer, file *ast.File, resolve func(*ast.Comment, string) *program) {
	for _, doc := range file.Comments {
		for _, c := range doc.List {
			tag, list, _ := gosource.Directive(c.Text)
			if tag != "scenario" || list == "" {
				continue
			}
			args := strings.Fields(list)
			if len(args) < 2 || !token.IsIdentifier(args[0]) {
				s.fail(c, "expected scenario name and actors")
			}
			q := scenario{name: args[0]}
			s.claim(c, q.name)
			for _, arg := range args[1:] {
				arg, duration, timed := strings.Cut(arg, "@")
				name, count, many := strings.Cut(arg, "*")
				p := resolve(c, name)
				if q.count > 0 && q.groups[0].actor.worldObj != p.worldObj {
					s.fail(c, "expected actors sharing a world")
				}
				n := 1
				if many {
					v, err := strconv.Atoi(count)
					if err != nil || v < 1 || v > 1<<20 {
						s.fail(c, "invalid actor count")
					}
					n = v
				}
				q.add(p, name, n)
				if timed {
					d, err := time.ParseDuration(duration)
					if p.extended {
						s.fail(c, "use an explicit actor for extended synchronization timers")
					}
					if err != nil || d <= 0 || many {
						s.fail(c, "expected Actor@positive-duration")
					}
					q.timed = true
					q.groups[len(q.groups)-1].delay = d
				}
				if p.controlled && q.count > 64 {
					s.fail(c, "synchronized scenarios support up to 64 actors")
				}
			}
			q.write(b)
		}
	}
}

// claim reserves the generated names of the scenario called name. Plans
// differing only in the case of the first letter share them.
func (s *source) claim(n ast.Node, name string) {
	if prev := s.scenarios[lowerFirst(name)]; prev != nil {
		s.fail(n, "scenario "+name+" already declared at "+s.position(prev))
	}
	s.scenarios[lowerFirst(name)] = n
}

// dispatch emits a branch for each actor group with its corresponding frame
// expression.
func (q *scenario) dispatch(b *bytes.Buffer, body func(group, string) string) {
	b.WriteString("switch{\n")
	for j, g := range q.groups {
		fmt.Fprintf(b, "case id<%d:\n%s\n", g.start+g.n, body(g, fmt.Sprintf("s.A%d[id-%d]", j, g.start)))
	}
	b.WriteString("default:panic(\"invalid actor\")}\n")
}

// write emits the scenario's state and the functions the scheduler uses to
// explore it.
func (q *scenario) write(b *bytes.Buffer) {
	p := q.groups[0].actor
	state := lowerFirst(q.name) + "State"
	fmt.Fprintf(b, "\n// %[1]s pairs the shared world with each actor's saved frame.\ntype %[1]s struct{World %s\n", state, p.snapshot())
	for j, g := range q.groups {
		if g.delay != 0 {
			fmt.Fprintf(b, "Timer%d time.Duration\n", g.start)
		}
		fmt.Fprintf(b, "A%d [%d]%sFrame\n", j, g.n, g.actor.name)
	}
	if q.setup {
		fmt.Fprintf(b, "}\n\n// init registers the generated plan for %[1]s.\nfunc init(){schedtest.RegisterPlan(%[1]s,new%s)\n", q.name, upperFirst(q.name))
	}
	fmt.Fprintf(b, "}\n\n// new%[1]s builds the plan for exploring and replaying the %[1]s scenario.\nfunc new%[1]s() schedtest.Plan[%s]{\nvar plan schedtest.Plan[%s]\nplan.Actors=%d\n", upperFirst(q.name), state, state, q.count)
	for _, a := range p.allocations {
		if a.initial != 0 {
			fmt.Fprintf(b, "plan.Initial.World.%s.N=%d\n", a.field, a.initial)
		}
	}
	fmt.Fprintf(b, "var observers schedtest.Observers[%s]\n", state)
	writePercent := q.access(b, state)
	if !p.queued {
		q.symmetry(b, state)
	}
	for _, g := range q.groups {
		if g.actor.member != "" {
			fmt.Fprintf(b, "labels%[1]d:=make([]string,%[2]d)\nfor i:=range labels%[1]d{id:=i+%[1]d;labels%[1]d[i]=%[3]s}\n", g.start, g.n, g.actor.member)
		}
	}
	q.sites(b, state)
	q.clock(b, state)
	fmt.Fprintf(b, "offer:=func(s *%s,id int)(string,int){\n", state)
	q.dispatch(b, func(g group, f string) string {
		prefix := ""
		if g.delay != 0 {
			prefix = fmt.Sprintf("if s.Timer%d>0{return \"\",0};if s.Timer%d==0{return %q,1}\n", g.start, g.start, "fire "+g.label)
		}
		if g.actor.member != "" {
			prefix = fmt.Sprintf("if %s.PC==0{return %s,1}\n", f, g.member())
		}
		if p.controlled || p.queued {
			return prefix + "return " + f + ".Offer(&s.World,id)"
		}
		if p.channels() {
			return prefix + "return " + f + ".Offer(&s.World)"
		}
		return prefix + "return " + f + ".Offer()"
	})
	fmt.Fprintf(b, "}\nplan.Offer=func(s %s,id int)(string,int){return offer(&s,id)}\napply:=func(s *%s,c schedtest.Choice){id:=c.Actor\n", state, state)
	q.advance(b)
	q.dispatch(b, func(g group, f string) string {
		prefix := ""
		if g.delay != 0 {
			prefix = fmt.Sprintf("if s.Timer%d==0{s.Timer%d=-1;return}\n", g.start, g.start)
		}
		if p.controlled || p.queued {
			return prefix + f + ".Resume(&s.World,id,c.Variant)"
		}
		return prefix + f + ".Resume(&s.World,c.Variant)"
	})
	fmt.Fprintf(b, "}\nplan.Resume=func(s %s,c schedtest.Choice)%s{apply(&s,c);return s}\n", state, state)
	q.mutation(b, state, writePercent)
	if q.eventual != "" {
		fmt.Fprintf(b, "plan.Eventually=func(s %s)bool{w:=&s.World;_=w;return %s}\n", state, q.eventual)
	}
	if len(q.checks) > 0 {
		fmt.Fprintf(b, "check:=func(s *%s)error{w:=&s.World;_ = w\n%s return nil}\n", state, strings.Join(q.checks, ""))
		fmt.Fprintf(b, "observers.Check=check\nplan.Check=func(s %s)error{return check(&s)}\n", state)
	}
	if p.controlled || p.channels() {
		fmt.Fprintf(b, "terminal:=func(s *%s)error{\n", state)
		for j, g := range q.groups {
			fmt.Fprintf(b, "for i:=range s.A%d{if s.A%d[i].PC>=0{return schedtest.Deadlock(i+%d)}}\n", j, j, g.start)
		}
		fmt.Fprintf(b, "return nil}\nobservers.Terminal=terminal\nplan.Terminal=func(s %s)error{return terminal(&s)}\n", state)
	}
	b.WriteString("plan.BindObservers(observers)\n")
	q.replay(b, state)
	b.WriteString("return plan}\n")
}

// sites emits a lookup from actor ID and program counter to the original
// source location.
func (q *scenario) sites(b *bytes.Buffer, state string) {
	fmt.Fprintf(b, "plan.Site=func(s %s,id int)string{\n", state)
	q.dispatch(b, func(g group, f string) string {
		var buf strings.Builder
		if g.delay > 0 {
			fmt.Fprintf(&buf, "if s.Timer%d==0{return %q}\n", g.start, g.label+" timer")
		}
		label := strconv.Quote(g.label)
		site := func(at string) string { return strconv.Quote(g.label + " " + sitePath(at)) }
		if g.actor.member != "" {
			m := g.member()
			label = m
			site = func(at string) string { return m + "+" + strconv.Quote(" "+sitePath(at)) }
		}
		fmt.Fprintf(&buf, "switch %s.PC{\n", f)
		for pc, i := range g.actor.code {
			if i.gate() {
				fmt.Fprintf(&buf, "case %d:return schedtest.Location(%s,%s)\n", g.actor.pc(pc), site(i.site), f)
			}
		}
		return buf.String() + "};return " + label
	})
	b.WriteString("}\n")
}

// sitePath marks a name with spaces so Location can separate it from
// the actor label even when the label also contains spaces.
func sitePath(at string) string {
	if strings.Contains(at, " ") {
		return "./" + at
	}
	return at
}
