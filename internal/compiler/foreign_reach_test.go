package compiler

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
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
		_, err := rewriteNative("package box\n" + fmt.Sprintf(header, "; \"testing\"; st \"github.com/loov/schedtest\"") + "func hit() {}\n" + row.decl + `
//schedtest:native
func TestX(t *testing.T) {
	st.Search(t, func(r *st.Run) {
		b := new(Box)
		r.Go(func(a *st.Actor) { b.Add(1) })
		` + row.setup + `
		r.Go(func(a *st.Actor) { ` + row.body + ` })
	}, st.Options{})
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
