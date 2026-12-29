package schedtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// wholeStudy generates the general storage variant. For comparison with
// fixed layouts we retain the existing model heap, type tables, access
// probes, operand decoding and continuation snapshots. Each shape gets
// a Go function. The sequence of typed operations is fixed at build time.
type wholeStudy struct {
	shapes map[string][]string
}

func (w *wholeStudy) add(root *ssa.Function, cfg ModelConfig) error {
	a, err := analyze(root, cfg)
	if err != nil {
		return err
	}
	p := program{analysis: a, funcs: map[*ssa.Function]*function{}, strings: map[string]int64{}}
	p.interpret = true
	if w.shapes == nil {
		w.shapes = map[string][]string{}
	}
	for _, fn := range a.functions {
		f := p.compiledFunction(fn)
		var ops []string
		for _, ins := range f.code {
			kind := reflect.TypeOf(ins).Elem().Name()
			if channelOp(ins) {
				kind = "Communication"
			}
			ops = append(ops, kind)
		}
		w.shapes[strings.Join(ops, " ")] = ops
	}
	return nil
}

// studyEdit applies structural edits to a temporary copy. In particular
// the production compiler and reference tests keep their original code.
func studyEdit(t *testing.T, name string, change func(*ast.File), suffix string) (string, string) {
	t.Helper()
	path, err := filepath.Abs(name)
	if err != nil {
		t.Fatal(err)
	}
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	change(file)
	var buf bytes.Buffer
	if err := format.Node(&buf, fs, file); err != nil {
		t.Fatal(err)
	}
	buf.WriteString(suffix)
	data, err := format.Source(buf.Bytes())
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	dest := filepath.Join(t.TempDir(), name)
	studyWrite(t, dest, data)
	return path, dest
}

func studyStatements(t *testing.T, body string) []ast.Stmt {
	f, err := parser.ParseFile(token.NewFileSet(), "", "package p;func f(){"+body+"}", 0)
	if err != nil {
		t.Fatal(err)
	}
	return f.Decls[0].(*ast.FuncDecl).Body.List
}

// Extract a typed runtime primitive from each arm of the current
// interpreter. This keeps both sides of the comparison on identical
// operation semantics without maintaining a second copy of the runtime.
// The generated functions contain no instruction type switch.
func primitives(t *testing.T, file *ast.File, out *strings.Builder) map[string]bool {
	interpreter, err := parser.ParseFile(token.NewFileSet(), "model_interpreter.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]bool{}
	for _, decl := range slices.Concat(file.Decls, interpreter.Decls) {
		f, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		name := f.Name.Name
		switch name {
		case "run":
			f.Body.List = studyStatements(t, `
 v.compiledPrefix=0
 for v.executeStudy(){}
 if len(v.mapEdits)!=0{v.publishMaps()}`)
		case "stepSSA", "value":
			for _, stmt := range f.Body.List {
				sw, ok := stmt.(*ast.TypeSwitchStmt)
				if !ok {
					continue
				}
				for _, arm := range sw.Body.List {
					c := arm.(*ast.CaseClause)
					if len(c.List) == 0 {
						continue
					}
					if len(c.List) != 1 {
						t.Fatalf("compound case in %s", name)
					}
					var typ bytes.Buffer
					if err := format.Node(&typ, token.NewFileSet(), c.List[0]); err != nil {
						t.Fatal(err)
					}
					kind := strings.TrimPrefix(strings.TrimPrefix(typ.String(), "*"), "ssa.")
					values[kind] = name == "value"
					if name == "value" {
						fmt.Fprintf(out, "func(v *Executor) study%s(i %s,op *operands)int64{\n", kind, typ.String())
					} else {
						fmt.Fprintf(out, "func(v *Executor) study%s(f *frame,i %s)bool{\n", kind, typ.String())
					}
					for _, line := range c.Body {
						if err := format.Node(out, token.NewFileSet(), line); err != nil {
							t.Fatal(err)
						}
						out.WriteByte('\n')
					}
					if name == "value" {
						out.WriteString("panic(limitation(\"unsupported compiled value\"))\n}\n")
					} else {
						out.WriteString("return false\n}\n")
					}
				}
			}
		}
	}
	return values
}

const studyExecution = `
// Charge before a possible panic. Recovery continues with the remaining
// budget and the frame still points at the offending operation.
func (v *Executor) chargeStudy(){
 if v.compiledPrefix >= v.stepLimit {panic(limitation(fmt.Sprintf("no scheduling point within %d instructions",v.stepLimit)))}
 v.compiledPrefix++
}
func (v *Executor) executeStudy()(unwound bool){
 defer v.recoverFailure(&unwound)
 for len(v.t.frames)>0{
 f:=v.t.top()
 if f.unwind!=0{
 if len(f.defers)>0 { v.chargeStudy() }else{v.compiledPrefix++}
 if v.unwind(f){return false}
 continue
 }
 if f.executeStudy(v,f){return false}
 }
 return false
}
`

// A signature records only the sequence of helper calls. All operand
// metadata, including branch targets, is bound to the current function.
// It is never shared across machines.
func (w *wholeStudy) emit(t *testing.T, values map[string]bool, out *strings.Builder) {
	// Bound the Go compiler's work for huge unrolled loops. Repeated
	// chunks share code, while retaining their own bound literals.
	const span = 8
	parts := map[string][]string{}
	for _, ops := range w.shapes {
		for group := range slices.Chunk(ops, span) {
			parts[strings.Join(group, " ")] = group
		}
	}
	keys := slices.Sorted(maps.Keys(parts))
	t.Log("compiled chunks", len(keys))
	fmt.Fprintf(out, `const studySpan=%d
 func bindStudy(f *function)func(*Executor,*frame)bool{
 if len(f.code)<=studySpan{return bindPart(f,0)}
 blocks:=make([]func(*Executor,*frame)bool,0,(len(f.code)+studySpan-1)/studySpan)
 for i:=0;i<len(f.code);i+=studySpan{blocks=append(blocks,bindPart(f,i))}
 return func(v *Executor,f *frame)bool{return blocks[f.pc/studySpan](v,f)}
 }
 func bindPart(f *function,start int)func(*Executor,*frame)bool{
 var key string
 for pc,x:=range f.code[start:min(start+studySpan,len(f.code))]{
 if pc!=0{key+=" "}
 if channelOp(x){key+="Communication";continue}
 switch x.(type){
 `, span)
	for _, kind := range append(slices.Sorted(maps.Keys(values)), "Phi") {
		fmt.Fprintf(out, "case *%s:key+=%q\n", studyType(kind), kind)
	}
	out.WriteString(`default:panic(limitation(fmt.Sprintf("missing compiled operation %T",x))) }}
 switch key{
 `)
	for n, key := range keys {
		fmt.Fprintf(out, "case %q:return studyBody%d(f,start)\n", key, n)
	}
	out.WriteString(`}; panic(limitation(fmt.Sprintf("%s: missing compiled body for %s (%s)",f.fn.Prog.Fset.Position(f.fn.Pos()),f.fn,key))) }
 `)
	for n, key := range keys {
		ops := parts[key]
		fmt.Fprintf(out, "func studyBody%d(fn *function,start int)func(*Executor,*frame)bool{\n", n)
		for pc, k := range ops {
			if k == "Phi" {
				continue
			}
			fmt.Fprintf(out, "i%d:=fn.code[start+%d]", pc, pc)
			if k != "Communication" {
				fmt.Fprintf(out, ".(*%s)", studyType(k))
			}
			out.WriteByte('\n')
		}
		out.WriteString("return func(v *Executor,f *frame)bool{switch f.pc-start{\n")
		for pc, k := range ops {
			if k != "Phi" {
				fmt.Fprintf(out, "case %d:goto L%d\n", pc, pc)
			}
		}
		out.WriteString("};panic(\"invalid compiled continuation\")\n")
		for pc, k := range ops {
			if k == "Phi" {
				continue
			}
			fmt.Fprintf(out, `L%d: v.chargeStudy()
 if v.sharedMemory && (v.mode==inActor || v.mode==inContract && v.outer==inActor && v.keeps) && v.memoryGate(i%d){return true}
 `, pc, pc)
			if k == "Communication" {
				out.WriteString("return v.communicate()\n")
				continue
			}
			value, ok := values[k]
			if !ok {
				t.Fatalf("no lowering for %s", k)
			}
			if value {
				fmt.Fprintf(out, "f.regs[fn.ops[start+%d].dst]=v.study%s(i%d,&fn.ops[start+%d]);f.pc++\n", pc, k, pc, pc)
			} else {
				switch k {
				case "MapUpdate", "Store", "Defer", "operandCheck":
					fmt.Fprintf(out, "v.study%s(f,i%d)\n", k, pc)
				default:
					fmt.Fprintf(out, "return v.study%s(f,i%d)\n", k, pc)
				}
			}
		}
		out.WriteString("return false}}\n")
	}
}

func studyType(k string) string {
	if k == "operandCheck" {
		return k
	}
	return "ssa." + k
}

// overlay binds every reachable function before setup, including helpers
// that might first be called in a later step.
func (w *wholeStudy) overlay(t *testing.T) map[string]string {
	edit := map[string]string{}
	var src strings.Builder
	path, dest := studyEdit(t, "model_exec.go", func(file *ast.File) {
		values := primitives(t, file, &src)
		src.WriteString(studyExecution)
		w.emit(t, values, &src)
	}, "")
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	data, err = format.Source(append(data, src.String()...))
	if err != nil {
		t.Fatal(err)
	}
	studyWrite(t, dest, data)
	edit[path] = dest
	path, dest = studyEdit(t, "model_compile.go", func(file *ast.File) {
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.TypeSpec:
				if x.Name.Name == "function" {
					s := x.Type.(*ast.StructType)
					expr, err := parser.ParseExpr("func(*Executor,*frame)bool")
					if err != nil {
						t.Fatal(err)
					}
					s.Fields.List = append(s.Fields.List, &ast.Field{Names: []*ast.Ident{ast.NewIdent("executeStudy")}, Type: expr})
				}
			case *ast.FuncDecl:
				if x.Name.Name == "compiledFunction" {
					at := len(x.Body.List) - 1
					x.Body.List = slices.Insert(x.Body.List, at, studyStatements(t, "f.executeStudy=bindStudy(f)")...)
				}
			}
			return true
		})
	}, "")
	edit[path] = dest
	prebindStudy(t, edit)
	return edit
}

func prebindStudy(t *testing.T, edit map[string]string) {
	path, dest := studyEdit(t, "model_state.go", func(file *ast.File) {
		for _, decl := range file.Decls {
			if f, ok := decl.(*ast.FuncDecl); ok && f.Name.Name == "initialize" {
				// Insert before setup runs, after it has loaded globals.
				for i, stmt := range f.Body.List {
					a, ok := stmt.(*ast.AssignStmt)
					if !ok {
						continue
					}
					if ident, ok := a.Lhs[0].(*ast.Ident); ok && ident.Name == "args" {
						f.Body.List = slices.Insert(f.Body.List, i, studyStatements(t, "for _,fn:=range a.functions{p.compiledFunction(fn)}")...)
						return
					}
				}
			}
		}
		t.Fatal("missing setup")
	}, "")
	edit[path] = dest
}

func TestStudyGeneral(t *testing.T) {
	dir := "examples/race"
	pkg := studyPackage(t, dir)
	var w wholeStudy
	if err := w.add(pkg.Func("PageHits"), ModelConfig{}); err != nil {
		t.Fatal(err)
	}
	over := w.overlay(t)
	addExamplePlan(t, dir, over)
	src, err := os.ReadFile("internal/ssac/testdata/baseline/race_replay.txt")
	if err != nil {
		t.Fatal(err)
	}
	bin := studyBuild(t, dir, src, over)
	names := []string{"TestGenerated", "TestPlanConfiguredReplay", "TestRegisteredCheck", "TestRegisteredReplay"}
	pattern := "^(" + strings.Join(names, "|") + ")$"
	cmd := exec.CommandContext(t.Context(), "go", "tool", "test2json", bin, "-test.v=test2json", "-test.run="+pattern)
	if result, log := studyTestResult(cmd, dir, names...); result != "pass" {
		t.Fatalf("%s: %s", result, log)
	}
}

// A first build enumerates the layouts the corpus driver requests,
// including replacements that only exist in the driver's temporary
// packages. Keep an independent second build for execution.
func recordShapes(t *testing.T, dir string) map[string]string {
	edits := map[string]string{}
	prebindStudy(t, edits)
	path, dest := studyEdit(t, "model_compile.go", func(file *ast.File) {
		for _, decl := range file.Decls {
			if f, ok := decl.(*ast.FuncDecl); ok && f.Name.Name == "compiledFunction" {
				at := len(f.Body.List) - 1
				f.Body.List = slices.Insert(f.Body.List, at, studyStatements(t, "recordShape(f)")...)
				return
			}
		}
		t.Fatal("missing function binder")
	}, "")
	edits[path] = dest
	src := `package schedtest
import ("sync";"os";"reflect";"strings")
var recordedShapes sync.Map
func recordShape(f *function){
 var shape []string
 for _,x:=range f.code{
 kind:=reflect.TypeOf(x).Elem().Name()
 if channelOp(x){kind="Communication"}
 shape=append(shape,kind)
 }
 key:=strings.Join(shape," ")
 if _,loaded:=recordedShapes.LoadOrStore(key,true);loaded{return}
 out,err:=os.CreateTemp(` + fmt.Sprintf("%q", dir) + `,"shape*");if err!=nil{panic(err)}
 if _,err:=out.WriteString(key);err!=nil{panic(err)}
 if err:=out.Close();err!=nil{panic(err)}
}
`
	aux, err := filepath.Abs("record_study.go")
	if err != nil {
		t.Fatal(err)
	}
	dest = filepath.Join(t.TempDir(), "record.go")
	studyWrite(t, dest, []byte(src))
	edits[aux] = dest
	return edits
}

// TestStudyCorpus compares native Go, the interpreter and the production
// RunTestWithVariants compiler. Only the last build traps legacy dispatch.
func TestStudyCorpus(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_CORPUS") == "" {
		t.Skip("set SCHEDTEST_STUDY_CORPUS to compile the Go corpus")
	}
	guards := map[string]string{}
	guardRunners(t, guards)
	data, err := json.Marshal(map[string]any{"Replace": guards})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "guards.json")
	studyWrite(t, file, data)
	for _, name := range []string{"TestGoCorpus", "TestGoStdlib", "TestXSyncCorpus"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", "-timeout=30m", "-run", "^"+name+"$", ".")
			report := filepath.Join(t.TempDir(), "results.json")
			cmd.Env = append(os.Environ(), "SCHEDTEST_CORPUS_GUARD="+file, "SCHEDTEST_CORPUS_REPORT="+report)
			outcome, log := studyTestResult(cmd, "internal/modeltest", name)
			if outcome != "pass" {
				t.Fatalf("%s: %s", outcome, log)
			}
			data, err := os.ReadFile(report)
			if err != nil {
				t.Fatal(err)
			}
			var rows studyInventory
			if err := json.Unmarshal(data, &rows); err != nil {
				t.Fatal(err)
			}
			if len(rows) == 0 {
				t.Fatal("empty corpus report")
			}
			counts := map[string]int{}
			for i := range rows {
				r := &rows[i]
				r.Config = "RunTestWithVariants"
				r.Fixture = r.Declaration
				counts[r.Outcome]++
			}
			slices.SortFunc(rows, func(a, b studyResult) int {
				if a.Package != b.Package {
					return strings.Compare(a.Package, b.Package)
				}
				return strings.Compare(a.Declaration, b.Declaration)
			})
			t.Logf("%d native passes, %d model matches, %d rejections, %d model limits", len(rows), counts["pass"], counts["rejected"], counts["model-limit"])
			rows.report(t, name)
		})
	}
}

const workflowPattern = "^Test.*(Binding|Case|Linear|History|Script|Overlay|Replac|Shared|Timer|Alias|Suspend|Contract|Replay|Panic|Cancel|Select|Recover|Channel|Mutex|Checkpoint|Reduce|Budget|Inline)"

// Run the model workflows through the same variant builder as the
// full package audit. The examples already call RunTest directly.
func TestStudyWorkflows(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_WORKFLOWS") == "" {
		t.Skip("set SCHEDTEST_STUDY_WORKFLOWS to compare model callers")
	}
	var rows studyInventory
	add := func(pkg, name, outcome string) {
		decl, sub, _ := strings.Cut(name, "/")
		rows = append(rows, studyResult{
			Package: pkg, Declaration: decl, Subtest: sub, Fixture: name,
			Config: "workflow", Outcome: outcome,
		})
	}
	t.Run("model", func(t *testing.T) {
		cmd := exec.CommandContext(t.Context(), "go", "test", "-list", workflowPattern, "./internal/modeltest")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		var names []string
		for line := range strings.Lines(string(out)) {
			if strings.HasPrefix(line, "Test") {
				names = append(names, strings.TrimSpace(line))
			}
		}
		if len(names) == 0 {
			t.Fatal("no model workflows")
		}
		for name := range studyDeclared(t, names) {
			add("github.com/loov/schedtest/internal/modeltest", name, "pass")
		}
	})
	t.Run("examples", func(t *testing.T) {
		edits := map[string]string{}
		guardRunners(t, edits)
		results := runStudyWorkflows(t, edits, "compiled", "./examples/...")
		if len(results) == 0 {
			t.Fatal("no example workflows")
		}
		for name, result := range results {
			add(name.pkg, name.test, result)
			if result != "pass" {
				t.Errorf("%s/%s: %s", name.pkg, name.test, result)
			}
		}
	})
	slices.SortFunc(rows, func(a, b studyResult) int {
		if a.Package != b.Package {
			return strings.Compare(a.Package, b.Package)
		}
		return strings.Compare(a.Fixture, b.Fixture)
	})
	rows.report(t, "workflows")
}

type studyWorkflow struct{ pkg, test string }

func TestStudyBinding(t *testing.T) {
	t.Setenv("GOFLAGS", "-tags=studybinding")
	t.Setenv("SCHEDTEST_STUDY_STALE", "")
	compareStudy(t, func(t *testing.T, edits map[string]string, label string) map[studyWorkflow]string {
		if label == "compiled" {
			t.Setenv("SCHEDTEST_STUDY_STALE", "1")
		}
		return runStudyWorkflows(t, edits, label, "./internal/ssac/testdata/binding")
	})
}

func runStudyWorkflows(t *testing.T, edits map[string]string, label, pkg string) map[studyWorkflow]string {
	t.Helper()
	buf, err := json.Marshal(map[string]any{"Replace": edits})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "overlay.json")
	studyWrite(t, file, buf)

	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", "-timeout=15m", "-overlay="+file, "-run", workflowPattern, pkg)
	var stderr bytes.Buffer
	// Forward traps to children launched by RunTest as well.
	cmd.Env = append(os.Environ(), "GOFLAGS="+os.Getenv("GOFLAGS")+" \"-overlay="+file+"\"")
	cmd.Stderr = &stderr
	data, runErr := cmd.Output()
	dec := json.NewDecoder(bytes.NewReader(data))
	result := map[studyWorkflow]string{}
	records := map[studyWorkflow]*strings.Builder{}
	var passed, skipped int
	for dec.More() {
		var ev struct{ Package, Action, Test, Output string }
		if err := dec.Decode(&ev); err != nil {
			t.Fatal(err)
		}
		key := studyWorkflow{ev.Package, ev.Test}
		switch ev.Action {
		case "output", "build-output":
			if records[key] == nil {
				records[key] = new(strings.Builder)
			}
			records[key].WriteString(ev.Output)
		case "fail":
			if log := records[key]; log != nil {
				t.Log(key, log.String())
			}
		case "skip", "pass":
			if ev.Test != "" {
				result[key] = ev.Action
				if !strings.Contains(ev.Test, "/") {
					if ev.Action == "pass" {
						passed++
					} else {
						skipped++
					}
				}
			}
		}
	}
	if runErr != nil {
		t.Fatal(label, runErr, stderr.String())
	}
	t.Log(label, "top-level passes", passed, "skips", skipped)
	return result
}

func compareStudy(t *testing.T, run func(*testing.T, map[string]string, string) map[studyWorkflow]string) {
	dir := t.TempDir()
	reference := run(t, recordShapes(t, dir), "reference")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	w := wholeStudy{shapes: map[string][]string{}}
	ops := 0
	for _, file := range entries {
		b, err := os.ReadFile(filepath.Join(dir, file.Name()))
		if err != nil {
			t.Fatal(err)
		}
		key := string(b)
		if _, ok := w.shapes[key]; !ok {
			w.shapes[key] = strings.Fields(key)
			ops += len(w.shapes[key])
		}
	}
	t.Log("shapes", len(w.shapes), "operations", ops, "programs", len(reference))
	if len(w.shapes) == 0 || len(reference) == 0 {
		t.Fatal("empty corpus")
	}
	candidate := run(t, w.overlay(t), "compiled")
	if !maps.Equal(reference, candidate) {
		for k, v := range reference {
			if candidate[k] != v {
				t.Errorf("%s/%s: %s vs %s", k.pkg, k.test, v, candidate[k])
			}
		}
		t.Fatalf("different results for %d reference and %d candidate programs", len(reference), len(candidate))
	}
}

func TestStudyDynamic(t *testing.T) {
	const dir = "internal/ssac/testdata/dynamic"
	pkg := studyPackage(t, dir)
	var w wholeStudy
	for _, name := range []string{"exercise", "race", "timer"} {
		if err := w.add(pkg.Func(name), ModelConfig{}); err != nil {
			t.Fatal(err)
		}
	}
	run := func(edits map[string]string) []string {
		bin := studyBuild(t, dir, []byte("package dynamic\n"), edits)
		result := studyRun(t, dir, bin, "-test.run=^TestDynamic$", "-test.v")
		var rows []string
		for _, s := range strings.Split(result, "\n") {
			if strings.HasPrefix(s, "budget ") || strings.HasPrefix(s, "trace ") || strings.HasPrefix(s, "failure ") || strings.HasPrefix(s, "search ") {
				rows = append(rows, s)
			}
		}
		if len(rows) < 116 {
			t.Fatal("incomplete observations", len(rows))
		}
		return rows
	}
	want := run(nil)
	got := run(w.overlay(t))
	for i, x := range got {
		if i >= len(want) {
			t.Fatalf("extra observation %s", x)
		}
		if x != want[i] {
			t.Fatalf("observation %d: compiled %q, reference %q", i, x, want[i])
		}
	}
	if len(got) != len(want) {
		t.Fatal("missing", want[len(got)])
	}
}
