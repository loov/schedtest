package schedtest

import (
	"go/ast"
	"go/token"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ast/astutil"
)

// studyDiagnostics instruments only the serial smoke search. Keep this
// overlay out of timed binaries, including the zero-counter case.
func studyDiagnostics(t *testing.T) map[string]string {
	edits := map[string]string{}
	edit := func(file, suffix string, funcs map[string]func(*ast.BlockStmt)) {
		path, src := studyEdit(t, file, func(f *ast.File) {
			for _, d := range f.Decls {
				if fn, ok := d.(*ast.FuncDecl); ok {
					if apply := funcs[fn.Name.Name]; apply != nil {
						apply(fn.Body)
						delete(funcs, fn.Name.Name)
					}
				}
			}
			if len(funcs) != 0 {
				t.Fatal("missing diagnostic target", file)
			}
		}, suffix)
		edits[path] = src
	}
	prefix := func(s string) func(*ast.BlockStmt) {
		return func(b *ast.BlockStmt) {
			b.List = append(studyStatements(t, s), b.List...)
		}
	}
	edit("model_blocks.go", "", map[string]func(*ast.BlockStmt){
		"CountOnPanic": func(b *ast.BlockStmt) {
			guard := b.List[0].(*ast.IfStmt)
			prefix("studyFault(e.t.top(),pc,*pc-first+1)")(guard.Body)
		},
		"bindBlocks": prefix("studyOriginal[f]=append([]instruction(nil),f.fast...)"),
	})
	edit("model_transition.go", "", map[string]func(*ast.BlockStmt){
		"lookup": func(b *ast.BlockStmt) {
			astutil.Apply(b, func(c *astutil.Cursor) bool {
				if r, ok := c.Node().(*ast.ReturnStmt); ok {
					if x, ok := r.Results[0].(*ast.Ident); ok && x.Name == "tr" {
						c.InsertBefore(studyStatements(t, "StudyCounts.Hits++")[0])
					}
				}
				return true
			}, nil)
		},
	})
	edit("model_exec.go", studyCounters, nil)
	edit("model_interpreter.go", "", map[string]func(*ast.BlockStmt){
		"stepSSA": prefix("StudyCounts.Slow++;if f.fast[f.pc].kind==nativeRegion||f.fast[f.pc].kind==nativeBlock{StudyCounts.Budget++}"),
		"runFrames": func(b *ast.BlockStmt) {
			fused, compiled := 0, 0
			astutil.Apply(b, func(c *astutil.Cursor) bool {
				switch x := c.Node().(type) {
				case *ast.SwitchStmt:
					c.InsertBefore(studyStatements(t, "if op.kind!=nativeBlock && op.kind!=nativeRegion && op.kind!=slow {StudyCounts.Register++}")[0])
				case *ast.IncDecStmt:
					if id, ok := x.X.(*ast.Ident); ok && c.Index() >= 0 && id.Name == "steps" {
						c.InsertBefore(studyStatements(t, "StudyCounts.Register++")[0])
						fused++
					}
				case *ast.AssignStmt:
					if x.Tok == token.ADD_ASSIGN {
						c.InsertBefore(studyStatements(t, "beforeStudy:=steps")[0])
						c.InsertAfter(studyStatements(t, "studyExit(f,op.kind,steps-beforeStudy+1)")[0])
						compiled++
					}
				}
				return true
			}, nil)
			if compiled != 2 || fused != 2 {
				t.Fatal("check diagnostic sites", compiled, fused)
			}
		},
	})
	return edits
}

const studyCounters = `
var studyOriginal=map[*function][]instruction{}
type StudyReport struct{
 Block,Region,Entries,Register,Slow,Budget,Hits,Faults int
 Exits map[string]int
}
var StudyCounts StudyReport
func studyFault(f *frame,pc *int,n int){
 k:=nativeRegion
 if pc==&f.pc{k=nativeBlock}
 StudyCounts.Faults++
 studyExit(f,k,n)
}
func studyExit(f *frame,k opcode,n int){
 StudyCounts.Entries++
 if k==nativeBlock{StudyCounts.Block+=n}else{StudyCounts.Region+=n}
 if StudyCounts.Exits==nil {StudyCounts.Exits=map[string]int{}}
 if f.pc<len(f.code) {
  ins:=f.code[f.pc]
  pos:=f.fn.Prog.Fset.Position(ins.Pos())
  tag:=fmt.Sprintf("%d/%T/%s/%s:%d",studyOriginal[f.function][f.pc].kind,ins,f.fn.Name(),filepath.Base(pos.Filename),pos.Line)
  StudyCounts.Exits[tag]++
 }
}
`

// Calibrate counts against differences so changes to setup and teardown
// cannot mask a missed back edge. Run this in the real generated overlay.
func TestStudyCounters(t *testing.T) {
	const dir = "internal/ssac/testdata/loops"
	meta, err := gosource.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	files, err := meta.TestFiles(meta.TestGoFiles[0])
	if err != nil {
		t.Fatal(err)
	}
	src, _, err := GenerateBlocks(dir, files)
	if err != nil {
		t.Fatal(err)
	}
	edits := studyDiagnostics(t)
	path, err := filepath.Abs(filepath.Join(dir, "regions_ssa_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(t.TempDir(), "regions.go")
	studyWrite(t, tmp, src)
	edits[path] = tmp
	bin := studyBuild(t, dir, []byte(`package loops
 import("testing";st "github.com/loov/schedtest")
 func TestCounters(t *testing.T){
  m,err:=st.Compile(boundary)
  if err!=nil||m.CompiledBlocks==0{t.Fatal("unbound loop",err)}
  var counts []int
  for n:=0;n<=4;n++{
    m,err:=st.CompileCase(n,calibrate)
    if err!=nil{t.Fatal(err)}
    st.StudyCounts=st.StudyReport{}
    if _,err:=m.Explore(st.Options{});err!=nil{t.Fatal(err)}
    r:=st.StudyCounts
    t.Log(n,r)
    if (r.Faults==1)!=(n==4)||r.Region==0{t.Fatal(n,r)}
    counts=append(counts,r.Region)
  }
  stride:=counts[1]-counts[0]
  if stride<=0 || counts[2]-counts[1]!=stride || counts[3]-counts[2]!=stride{t.Fatal(counts)}
 }`), edits)
	studyRun(t, dir, bin, "-test.run=^Test(Counters|CompiledBoundary)$", "-test.v")
}
