package gosource

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// TestCheckDirectives checks that a comment meant as a directive is either
// one the tools read or an error.
func TestCheckDirectives(t *testing.T) {
	for _, tt := range []struct{ comment, want string }{
		{"//schedtest:actor", ""},
		{"//schedtest:requires n > 0", ""},
		{"//schedtest:requires\tn > 0", ""},
		{"// The schedtest:actor directive marks an actor.", ""},
		{"//schedtest:require n > 0", "unknown directive //schedtest:require,"},
		{"//schedtest:", "unknown directive"},
		{"//schedtest: actor", "unknown directive"},
		{"// schedtest:requires n > 0", "without a space"},
		{"//\tschedtest:actor", "without a space"},
		{"/*schedtest:actor*/", "write //schedtest:actor as a line comment"},
		{"/*schedtest:requires n > 0*/", "write //schedtest:requires as a line comment"},
		{"/* schedtest:requires n > 0 */", "write //schedtest:requires as a line comment"},
		{"/* schedtest:requires is checked before the call. */", ""},
		{"/*schedtest:requires\nn > 0*/", "write //schedtest:requires as a line comment"},
		{"///schedtest:requires false", "write //schedtest:requires with two slashes"},
		{"////schedtest:actor", "write //schedtest:actor with two slashes"},
		{"/// schedtest:requires n > 0", "write //schedtest:requires with two slashes"},
		{"/// schedtest:requires is checked before the call.", ""},
		{"///schedtest:require n > 0", "unknown directive //schedtest:require,"},
		{"/// The schedtest:actor directive marks an actor.", ""},
		{"// //schedtest:actor", ""},
		{"////////////////", ""},
		{"/*schedtest:foo*/", "unknown directive //schedtest:foo, want"},
		{"/*schedtest: some prose */", "unknown directive //schedtest:, want"},
	} {
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, "a.go", "package a\n\n"+tt.comment+"\nfunc f() {}\n", parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		err = CheckDirectives(fs, file)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want) || !strings.HasPrefix(err.Error(), "a.go:3:1:")) {
			t.Errorf("%q: got %v, want %q", tt.comment, err, tt.want)
		}
	}
}

// TestDirectiveProse checks that a comment line may start with the name of a
// directive where that directive would have no effect, and only there.
func TestDirectiveProse(t *testing.T) {
	const doc, spec, body, detached = "%s\nfunc f() {}\n", "type (\n\t%s\n\tt struct{}\n)\n", "func f() {\n\t%s\n}\n", "%s\n\nfunc f() {}\n"
	const group = "%s\ntype (\n\tt struct{}\n)\n"
	for _, tt := range []struct {
		comment, place string
		reject         bool
	}{
		{"// schedtest:actor marks an actor.", doc, false},
		{"// schedtest:actor", doc, true},
		{"// schedtest:actor", detached, false},
		{"// schedtest:actor", spec, false},
		{"// schedtest:queued", doc, true},
		{"// schedtest:state", spec, true},
		{"// schedtest:state", doc, false},
		{"// schedtest:native", detached, true},
		{"// schedtest:native wraps the calls.", detached, false},
		{"// schedtest:scenario", doc, true},
		{"// schedtest:scenario", detached, false},
		{"// schedtest:scenario Fill Box.Put*2", detached, true},
		{"// schedtest:scenario Fill Box.Put*+2", detached, true},
		{"/* schedtest:scenario Fill put@+1s */", detached, true},
		{"// schedtest:scenario Fill put Box.Put@1.5ms", detached, true},
		{"// schedtest:scenario directives name the actors.", detached, false},
		{"// schedtest:scenario lists an actor (or more)", doc, false},
		{"// schedtest:scenario directives", detached, false},
		{"// schedtest:atomic Box.Put", detached, true},
		{"// schedtest:atomic runs a method in one step.", detached, false},
		{"// schedtest:atomic methods", doc, false},
		{"// schedtest:atomic", doc, true},
		{"// schedtest:requires", doc, true},
		{"// schedtest:requires n > 0", doc, true},
		{"// schedtest:requires n > 0 // not empty", doc, true},
		{"// schedtest:requires is checked before the call.", doc, false},
		{"// schedtest:ensures old(n) < n && c.mu.Held()", doc, true},
		{"// schedtest:ensures runs after it, see n > 0", doc, false},
		{"// schedtest:ensures n > 0", detached, false},
		{"// schedtest:invariant n > 0", spec, true},
		{"// schedtest:invariant holds between steps.", detached, false},
		{"// schedtest:invariant n > 0", group, false},
		{"// schedtest:state", group, true},
		{"// schedtest:lockorder a.mu by id", group, true},
		{"// schedtest:invariant holds between steps.", spec, false},
		{"// schedtest:assert n > 0", body, true},
		{"// schedtest:assert would fail here.", body, false},
		{"// schedtest:assert n > 0", detached, false},
		{"// schedtest:snapshot before = n", body, true},
		{"/* schedtest:snapshot before = n */", body, true},
		{"// schedtest:snapshot before = n", detached, false},
		{"// schedtest:snapshot before = the value of n.", body, false},
		{"// schedtest:snapshot of n", body, false},
		{"/*schedtest:assert n > 0*/", body, true},
		{"/* schedtest:assert n > 0 */", body, true},
		{"/* schedtest:assert would fail here. */", body, false},
		{"/*\nschedtest:assert n > 0\n*/", body, true},
		{"/*\n\t * schedtest:assert n > 0\n\t */", body, true},
		{"/* schedtest:assert n > 0 &&\n\tn < 9 */", body, true},
		{"/* Checks n.\n\tschedtest:assert n > 0\n\tHere n is set. */", body, true},
		{"/*\nschedtest:assert would fail here.\n*/", body, false},
		{"/*\n//schedtest:assert n > 0\n*/", body, false},
		{"/* schedtest:native\n*/", detached, true},
		{"/*\nPackage a has\nschedtest:actor directives.\n*/", detached, false},
		{"// schedtest:lockorder a.mu < b.mu", detached, true},
		{"// schedtest:lockorder a.mu<b.mu < c.mu // see c", doc, true},
		{"// schedtest:lockorder a.mu by id", spec, true},
		{"// schedtest:lockorder a.mu < b.mu", body, false},
		{"// schedtest:lockorder is declared in store.go.", detached, false},
		{"// schedtest:lockorder declared by hand", doc, false},
		{"//schedtest:actr", detached, true},
	} {
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, "a.go", "package a\n\n"+strings.Replace(tt.place, "%s", tt.comment, 1), parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		if err := CheckDirectives(fs, file); (err != nil) != tt.reject {
			t.Errorf("%q in %q: got %v, want an error: %v", tt.comment, tt.place, err, tt.reject)
		}
	}
}

// TestDirectivePosition checks that an error in a block comment names the
// line of the directive.
func TestDirectivePosition(t *testing.T) {
	const src = "package a\n\n/*\nf runs once.\n\n\tschedtest:actor\n*/\nfunc f() {}\n"
	for _, sep := range []string{"\n", "\r\n"} {
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, "a.go", strings.ReplaceAll(src, "\n", sep), parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		if err, want := CheckDirectives(fs, file), "a.go:6:2: write //schedtest:actor as a line comment"; err == nil || err.Error() != want {
			t.Errorf("%q: got %v, want %s", sep, err, want)
		}
	}
}

// TestSnapshot checks how the arguments of a snapshot split.
func TestSnapshot(t *testing.T) {
	for _, tt := range []struct {
		args, name, expr string
		ok               bool
	}{
		{"a = b.n", "a", "b.n", true},
		{"a=b == c", "a", "b == c", true},
		{"a = ", "a", "", false},
		{"= b", "", "b", false},
		{"a := b", "a :", "b", false},
		{"a == b", "a", "= b", false},
		{"a, b = c, d", "a, b", "c, d", false},
		{"func = b", "func", "b", false},
		{"a", "a", "", false},
	} {
		if name, expr, ok := Snapshot(tt.args); name != tt.name || expr != tt.expr || ok != tt.ok {
			t.Errorf("%q: got %q, %q, %v", tt.args, name, expr, ok)
		}
	}
}

// TestDirective checks how a directive splits into its name and arguments.
func TestDirective(t *testing.T) {
	for _, tt := range []struct {
		comment, name, args string
		ok                  bool
	}{
		{"//schedtest:scenario Pair Inc*2", "scenario", "Pair Inc*2", true},
		{"//schedtest:requires\t n > 0 ", "requires", "n > 0", true},
		{"//schedtest:actor", "actor", "", true},
		{"// schedtest:actor", "", "", false},
	} {
		if name, args, ok := Directive(tt.comment); name != tt.name || args != tt.args || ok != tt.ok {
			t.Errorf("%q: got %q, %q, %v", tt.comment, name, args, ok)
		}
	}
}

// TestPlainBlockComment checks that scanning prose does not copy each suffix.
func TestPlainBlockComment(t *testing.T) {
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, "a.go", "package a\n/*"+strings.Repeat("plain text\n", 256)+"*/", parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	if n := testing.AllocsPerRun(10, func() {
		if err := CheckDirectives(fs, file); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("plain comment took %v allocations", n)
	}
}
