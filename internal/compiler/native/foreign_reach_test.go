package native

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// reachRow is a call that code of another package makes from an actor.
type reachRow struct {
	name, decl, setup, body string
	may                     bool // depends on more than the types, so only the rewrite refuses it
}

// lockedBody starts a method that counts the call and takes a lock.
const lockedBody = "{ hit(); shared.Lock(); shared.Unlock(); "

// checkReach runs each row and checks that the rewrite refuses the ones in
// which the installed packages call a method that locks, and only those.
func checkReach(t *testing.T, imports string, rows []reachRow) {
	files := map[string]string{}
	var list, calls strings.Builder
	header := "import (" + imports + "; \"io\"; \"strings\"; \"sync\"%s)\nvar _ = io.EOF; var _ = strings.NewReader; var shared sync.Mutex\n"
	for i, row := range rows {
		files[fmt.Sprintf("r%d/r.go", i)] = fmt.Sprintf("package r%d\n", i) + fmt.Sprintf(header, "") +
			"var hits int\nfunc hit() { hits++ }\n" + row.decl + "func Run() bool { " + row.setup + "; " + row.body + "; return hits > 0 }\n"
		fmt.Fprintf(&list, "import \"example.test/overlay/r%d\"\n", i)
		fmt.Fprintf(&calls, "println(\"called\", r%d.Run())\n", i)
	}
	files["main.go"] = "package main\n" + list.String() + "func main() {\n" + calls.String() + "}\n"
	overlayModule(t, files)
	out, err := exec.Command("go", "run", ".").CombinedOutput()
	called := strings.Split(string(out), "called ")[1:]
	if err != nil || len(called) != len(rows) {
		t.Fatalf("%v\n%s", err, out)
	}
	for i, row := range rows {
		_, err := rewriteNative("package box\n" + fmt.Sprintf(header, "; \"testing\"; \"github.com/loov/schedtest/native\"") + "func hit() {}\n" + row.decl + `
//schedtest:native
func TestX(t *testing.T) {
	native.Search(t, func(r *native.Scheduler) {
		b := new(Box)
		r.Go(func(a *native.Actor) { b.Add(1) })
		` + row.setup + `
		r.Go(func(a *native.Actor) { ` + row.body + ` })
	}, native.Options{})
}
`)
		if err != nil && !strings.Contains(err.Error(), "may run") {
			t.Errorf("%s: %v", row.name, err)
		} else if runs := strings.HasPrefix(called[i], "true"); (err != nil) != (runs || row.may) {
			t.Errorf("%s: the installed package calls a method: %v, but the rewrite says %v", row.name, runs, err)
		}
	}
}

// TestNativePrintReach compares the methods that the rewrite expects fmt to
// call with the ones that the installed version does call.
func TestNativePrintReach(t *testing.T) {
	const (
		item  = "type Item struct{ N int }\nfunc (x *Item) String() string " + lockedBody + "return `` }\n"
		val   = "type Val struct{ N int }\nfunc (x Val) String() string " + lockedBody + "return `` }\n"
		fault = "type Fault struct{ I *Item }\nfunc (f Fault) Error() string { return `` }\n"
		shape = "type shape interface{ Area() int }\ntype Sq struct{ I *Item }\nfunc (*Sq) Area() int { return 1 }\n"
	)
	checkReach(t, `"fmt"`, []reachRow{
		{name: "pointer", decl: item, setup: "v := new(Item)", body: "_ = fmt.Sprint(v)"},
		{name: "elements without an address", decl: item, setup: "v := make([]Item, 1)", body: "_ = fmt.Sprint(v)"},
		{name: "field", decl: val + "type Outer struct{ V Val }\n", setup: "v := new(Outer)", body: "_ = fmt.Sprint(v)"},
		{name: "unexported field", decl: val + "type Outer struct{ v Val }\n", setup: "v := new(Outer)", body: "_ = fmt.Sprint(v)"},
		{name: "unexported embedded", decl: val + "type inner struct{ V Val }\ntype Outer struct{ inner }\n", setup: "v := new(Outer)", body: "_ = fmt.Sprint(v)"},
		{name: "unexported embedded twice", decl: val + "type deep struct{ V Val }\ntype inner struct{ deep }\ntype Outer struct{ inner }\n", setup: "v := new(Outer)", body: "_ = fmt.Sprint(v)"},
		{name: "unexported embedded pointer", decl: val + "type inner struct{ V Val }\ntype Outer struct{ *inner }\n", setup: "v := Outer{new(inner)}", body: "_ = fmt.Sprint(v)"},
		{name: "unexported embedded slice", decl: val + "type inner []Val\ntype Outer struct{ inner }\n", setup: "v := Outer{make(inner, 1)}", body: "_ = fmt.Sprint(v)"},
		{name: "unexported embedded with a method", decl: "type inner struct{ N int }\nfunc (x inner) String() string " + lockedBody + "return `` }\ntype other struct{ N int }\nfunc (other) String() string { return `` }\ntype Outer struct{ inner; other }\n", setup: "var v Outer", body: "_ = fmt.Sprint(v)"},
		{name: "nested pointer", decl: val + "type inner struct{ V Val }\ntype Outer struct{ I *inner }\n", setup: "v := Outer{new(inner)}", body: "_ = fmt.Sprint(v)"},
		{name: "field behind an interface", decl: item + shape, setup: "var v shape = &Sq{new(Item)}", body: "_ = fmt.Sprint(v)"},
		{name: "field behind an interface element", decl: item + shape, setup: "v := []shape{&Sq{new(Item)}}; s := v[0]", body: "_ = fmt.Sprint(map[int]shape{1: s})", may: true},
		{name: "field of an error", decl: item + fault, setup: "err := error(Fault{new(Item)})", body: "_ = fmt.Sprint(err)"},
		{name: "field of an error pointer", decl: item + fault, setup: "err := error(&Fault{new(Item)})", body: "_ = fmt.Sprint(err)"},
		{name: "field of an error with a verb", decl: item + fault, setup: "err := error(Fault{new(Item)})", body: "_ = fmt.Sprintf(`%d`, err)", may: true},
		{name: "field behind a pointer method", decl: item + "type Q struct{ I *Item }\nfunc (*Q) String() string { return `` }\n", setup: "v := Q{new(Item)}", body: "_ = fmt.Sprint(v)"},
		{name: "field behind a method", decl: item + "type Q struct{ I *Item }\nfunc (*Q) String() string { return `` }\n", setup: "v := &Q{new(Item)}", body: "_ = fmt.Sprint(v)"},
		{name: "recursive", decl: val + "type Node struct{ Next *Node; All []Node }\n", setup: "v := new(Node)", body: "_ = fmt.Sprint(v)"},
	})
}

// TestNativeUnknownReach checks the values that a package which the rewrite
// does not know can get to with reflection.
func TestNativeUnknownReach(t *testing.T) {
	const (
		item  = "type Item struct{ N int }\nfunc (x *Item) MarshalXML(e *xml.Encoder, s xml.StartElement) error " + lockedBody + "return nil }\n"
		text  = "type Text struct{ N int }\nfunc (x *Text) MarshalText() ([]byte, error) " + lockedBody + "return nil, nil }\n"
		shape = "type shape interface{ Area() int }\ntype Sq struct{ I *Item }\nfunc (*Sq) Area() int { return 1 }\n"
	)
	checkReach(t, `"encoding/xml"`, []reachRow{
		{name: "pointer", decl: item, setup: "v := new(Item)", body: "xml.Marshal(v)"},
		{name: "field", decl: item + "type Outer struct{ I Item }\n", setup: "v := new(Outer)", body: "xml.Marshal(v)"},
		{name: "elements", decl: item, setup: "v := make([]Item, 1)", body: "xml.Marshal(v)"},
		{name: "array", decl: item, setup: "v := new([1]Item)", body: "xml.Marshal(v)"},
		{name: "nested pointers", decl: item + "type Outer struct{ I **Item }\n", setup: "p := new(Item); v := &Outer{&p}", body: "xml.Marshal(v)"},
		{name: "embedded", decl: item + "type inner struct{ I Item }\ntype Outer struct{ inner }\n", setup: "v := new(Outer)", body: "xml.Marshal(v)"},
		{name: "embedded pointer", decl: item + "type inner struct{ I Item }\ntype Outer struct{ *inner }\n", setup: "v := &Outer{new(inner)}", body: "xml.Marshal(v)"},
		{name: "attribute", decl: text + "type Outer struct{ T Text `xml:\",attr\"` }\n", setup: "v := new(Outer)", body: "xml.Marshal(v)"},
		{name: "behind an interface", decl: item + shape, setup: "var v shape = &Sq{new(Item)}", body: "xml.Marshal(v)"},
		{name: "generic", decl: item + "type Cell[T any] struct{ V T; Next *Cell[T] }\n", setup: "v := new(Cell[Item])", body: "xml.Marshal(v)"},
		{name: "alias", decl: item + "type A = []Item\n", setup: "v := make(A, 1)", body: "xml.Marshal(v)"},
		{name: "helper", decl: item + "func enc(v []Item) { xml.Marshal(v) }\n", setup: "v := make([]Item, 1)", body: "enc(v)"},
		{name: "closure in a loop", decl: item, setup: "v := make([]Item, 1)", body: "for range 2 { func() { xml.Marshal(v) }() }"},
		{name: "saved function", decl: item, setup: "v := make([]Item, 1); f := xml.Marshal", body: "f(v)"},
		{name: "value without an address", decl: item, setup: "var v Item", body: "xml.Marshal(v)", may: true},
		{name: "map", decl: item, setup: "v := map[string]*Item{}", body: "xml.Marshal(v)", may: true},
		{name: "map key", decl: item, setup: "v := map[*Item]int{}", body: "xml.Marshal(v)", may: true},
		{name: "channel", decl: item, setup: "v := make(chan *Item)", body: "xml.Marshal(v)", may: true},

		{name: "unexported field", decl: item + "type Outer struct{ i *Item; N int }\n", setup: "v := &Outer{i: new(Item)}", body: "xml.Marshal(v)"},
		{name: "unexported embedded slice", decl: item + "type inner []Item\ntype Outer struct{ inner; N int }\n", setup: "v := &Outer{inner: make(inner, 1)}", body: "xml.Marshal(v)"},
		{name: "plain data", decl: item + "type Outer struct{ N int; L []string; M *Outer }\n", setup: "v := new(Outer)", body: "xml.Marshal(v)"},
		{name: "quiet method in a field", decl: item + "type Q struct{ N int }\nfunc (*Q) MarshalText() ([]byte, error) { return nil, nil }\ntype Outer struct{ Q *Q }\n", setup: "v := &Outer{new(Q)}", body: "xml.Marshal(v)"},
		{name: "error without fields", decl: item + "type Fault struct{ i *Item }\nfunc (Fault) Error() string { return `` }\n", setup: "err := error(Fault{new(Item)})", body: "xml.Marshal(err)"},
	})
}

// TestNativeUnknownElements checks interfaces inside the parameter types of
// another package.
func TestNativeUnknownElements(t *testing.T) {
	for _, tt := range []struct {
		name, expr string
		safe       bool
	}{
		{"callback", "other.Call(func() other.Adder{return b})", false},
		{"stored callback", "f:=func() other.Adder{return b};other.Call(f)", false},
		{"nested callback", "other.More(func() func() other.Adder{return func() other.Adder{return b}})", false},
		{"boxed callback", "other.Boxed(func() other.Adder{return b})", false},
		{"safe callback", "other.Count(func() int{return 1})", true},
		{"slice", "other.Slice([]other.Adder{b})", false},
		{"slice variable", "list := []other.Adder{b}; other.Slice(list)", false},
		{"variadic slices", "other.Slices([]other.Adder{b})", false},
		{"map", "other.Map(map[string]other.Adder{`a`: b})", false},
		{"array pointer", "other.Array(&[1]other.Adder{b})", false},
		{"struct", "other.Invoke(other.Args{Target: b})", false},
		{"pointer to struct", "other.Indirect(&other.Args{Target: b})", false},
		{"recursive struct", "other.Indirect(&other.Args{Next: &other.Args{Target: b}})", false},
		{"nested struct", "x := other.Args{Target:b}; func(){other.Nested([]other.Args{x})}()", false},
		{"other fields", "other.Skip(other.SkipArgs{})", true},
		{"other method", "other.Names([]other.Namer{})", true},
		{"other elements", "other.Ints([]int{1})", true},
	} {
		overlayModule(t, map[string]string{
			"box.go": overlayBox,
			"other/other.go": `package other
type Adder interface{ Add(int) int }
type Namer interface{ Name() string }
func Call(f func() Adder){f().Add(1)}
func More(f func() func() Adder){f()().Add(1)}
func Boxed(i any){i.(func()Adder)().Add(1)}
func Count(f func()int){f()}
func Slice(xs []Adder) { xs[0].Add(1) }
func Slices(xs ...[]Adder) { xs[0][0].Add(1) }
func Map(xs map[string]Adder) { xs["a"].Add(1) }
func Array(xs *[1]Adder) { xs[0].Add(1) }
type Args struct{ Target Adder; Next *Args }
func Invoke(x Args) { x.Target.Add(1) }
func Indirect(x *Args) { if x.Next != nil { x = x.Next }; Invoke(*x) }
func Nested(xs []Args) { for _, x := range xs { Invoke(x) } }
type SkipArgs struct{ Target Namer; Next *SkipArgs }
func Skip(x SkipArgs) {}
func Names(xs []Namer) {}
func Ints(xs []int) {}
`,
			"box_test.go": `package box
import ("testing";"example.test/overlay/other";"github.com/loov/schedtest/native")
//schedtest:native
func TestX(t *testing.T) {
	native.Search(t, func(r *native.Scheduler) {
		b := new(Box)
		r.Go(func(a *native.Actor){ b.Add(1); ` + tt.expr + ` })
	},native.Options{})
}
`,
		})
		_, err := Overlay(gosource.Build{}, ".", t.TempDir())
		if tt.safe && err != nil || !tt.safe && (err == nil || !strings.Contains(err.Error(), "may run Box.Add")) {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
}
