package contract

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
)

// foreign is a package without an entry in libraries.
const foreign = `package foreign
import("sync";"unsafe")
type ByKey struct{Items []int}
func(b *ByKey) Len()int{return len(b.Items)}
func(b *ByKey) Less(i,j int)bool{return b.Items[i]<b.Items[j]}
func(b *ByKey) Swap(i,j int){b.Items[i],b.Items[j]=b.Items[j],b.Items[i]}
func(b *ByKey) Push(any){}
func(b *ByKey) Pop()any{return nil}
type Rows [][]int
func(b Rows) Len()int{return len(b)}
func(b Rows) Less(i,j int)bool{return false}
func(b Rows) Swap(i,j int){b[i][0],b[j][0]=1,1}
func Clear(b []int)bool{clear(b);return true}
func Compare(a,b []int)int{clear(a);return 0}
func Release(v interface{Release()})bool{v.Release();return true}
type Releaser=interface{Release()}
func Release2(v Releaser)bool{return Release(v)}
func Any[T any](T)bool{return true}
func Find()any{return nil}
func Drop(*sync.Mutex)bool{return true}
func Each(seq func(func([]byte)bool)){for l:=range seq{l[0]=1}}
func Quiet(){}
func Count()int{return 0}
func Raw(p unsafe.Pointer){}
`

// withForeign adds that package to an importer.
type withForeign struct {
	types.Importer
	cache map[string]*types.Package
}

func (w withForeign) Import(path string) (*types.Package, error) {
	if path != "foreign" {
		return w.Importer.Import(path)
	}
	if pkg := w.cache[path]; pkg != nil {
		return pkg, nil
	}
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, "foreign.go", foreign, 0)
	if err != nil {
		return nil, err
	}
	pkg, err := (&types.Config{Importer: w.Importer}).Check(path, fs, []*ast.File{file}, nil)
	w.cache[path] = pkg
	return pkg, err
}
