package contract

import (
	"strings"
	"testing"
)

// TestSnapshotErrors checks snapshots that the rewrite rejects, and where.
func TestSnapshotErrors(t *testing.T) {
	const f = "func f(q *queue, k int) {\n"
	for _, tt := range []struct{ name, code, want string }{
		{"no name", f + "//schedtest:snapshot = q.n\n}\n", "p.go:21:1: snapshot: want //schedtest:snapshot name = expression"},
		{"no expression", f + "//schedtest:snapshot a =\n}\n", "p.go:21:1: snapshot: want //schedtest:snapshot name = expression"},
		{"declaration", f + "//schedtest:snapshot a := q.n\n}\n", "p.go:21:1: snapshot: want //schedtest:snapshot name = expression"},
		{"comparison", f + "//schedtest:snapshot a == q.n\n}\n", "p.go:21:1: snapshot: want //schedtest:snapshot name = expression"},
		{"two names", f + "//schedtest:snapshot a, b = q.n, k\n}\n", "p.go:21:1: snapshot: want //schedtest:snapshot name = expression"},
		{"two values", f + "//schedtest:snapshot a = q.n, k\n}\n", "p.go:21:29: snapshot: "},
		{"blank name", f + "//schedtest:snapshot _ = q.n\n}\n", "p.go:21:22: snapshot: _ cannot be its name"},
		{"reserved name", f + "//schedtest:snapshot schedtest_old1 = q.n\n}\n", "p.go:21:22: snapshot: schedtest_old1 cannot be its name"},
		{"name of a parameter", f + "//schedtest:snapshot k = q.n\n}\n", "p.go:21:22: snapshot: k is already declared at p.go:20:18"},
		{"name of an outer variable", f + "a := 1\nif k > 0 {\n//schedtest:snapshot a = q.n\n}\n_ = a\n}\n", "p.go:23:22: snapshot: a is already declared at p.go:21:1"},
		{"name of a later variable", f + "//schedtest:snapshot a = q.n\n//schedtest:assert a == 0\na := 1\n_ = a\n}\n", "p.go:21:22: snapshot: a is already declared at p.go:23:1"},
		{"name of a constant", f + "const a = 1\n//schedtest:snapshot a = q.n\n}\n", "p.go:22:22: snapshot: a is already declared at p.go:21:7"},
		{"name of a function", f + "//schedtest:snapshot use = q.n\n}\n", "p.go:21:22: snapshot: use is already declared at p.go:18:6"},
		{"name of a package", f + "//schedtest:snapshot sync = q.n\n}\n", "p.go:21:22: snapshot: sync is already declared at p.go:4:2"},
		{"name of a type", f + "//schedtest:snapshot queue = q.n\n}\n", "p.go:21:22: snapshot: queue is already declared at p.go:10:6"},
		{"predeclared name", f + "//schedtest:snapshot len = q.n\n}\n", "p.go:21:22: snapshot: len is predeclared"},
		{"name of a snapshot", f + "//schedtest:snapshot a = q.n\n//schedtest:snapshot a = q.n\n}\n", "p.go:22:22: snapshot: a is already declared at p.go:21:22"},
		{"name of an outer snapshot", f + "//schedtest:snapshot a = q.n\nuse(func() {\n//schedtest:snapshot a = q.n\n})\n}\n", "p.go:23:22: snapshot: a is already declared at p.go:21:22"},
		{"unknown variable", f + "//schedtest:snapshot a = q.n + b\n}\n", "p.go:21:32: undefined: b"},
		{"own name", f + "//schedtest:snapshot a = a\n}\n", "undefined: a"},
		{"later snapshot", f + "//schedtest:snapshot a = b\n//schedtest:snapshot b = q.n\n}\n", "undefined: b"},
		{"type", f + "//schedtest:snapshot a = queue\n}\n", "p.go:21:26: snapshot: queue is not a value"},
		{"call without a result", f + "//schedtest:snapshot a = use(nil)\n}\n", "p.go:21:26: snapshot: use(nil) is not a value"},
		{"old", f + "//schedtest:snapshot a = old(q.n)\n}\n", "p.go:21:26: undefined: old"},
		{"pointer", f + "//schedtest:snapshot a = q\n}\n", "p.go:21:26: snapshot: a would share memory with *queue"},
		{"slice", f + "all := []int{k}\n//schedtest:snapshot a = all\n_ = all\n}\n", "p.go:22:26: snapshot: a would share memory with []int"},
		{"nil", f + "//schedtest:snapshot a = nil\n}\n", "p.go:21:26: snapshot: a would share memory with untyped nil"},
		{"any type", "func f[T any](x T) {\n//schedtest:snapshot a = x\n}\n", "p.go:21:26: snapshot: a would share memory with T"},
		{"type parameter in its own constraint", "func f[T interface{ [1]T }](x T) {\n//schedtest:snapshot a = x\n}\n", "p.go:21:26: snapshot: a would share memory with T"},
		{"doc comment", "//schedtest:snapshot a = 1\nfunc f() {}\n", "p.go:20:1: schedtest:snapshot belongs inside a function body"},
		{"package level", "//schedtest:snapshot a = 1\n\nfunc f() {}\n", "p.go:20:1: schedtest:snapshot belongs inside a function body"},
		{"package variable", "var _ = func() {\n//schedtest:snapshot a = 1\n}\n", "p.go:21:1: schedtest:snapshot belongs inside a declared function, not in the value of a package variable"},
		{"end of a line", f + "k++ //schedtest:snapshot a = q.n\n}\n", "p.go:21:5: schedtest:snapshot must be on its own line"},
		{"inside a statement", f + "use(\n//schedtest:snapshot a = q.n\nnil)\n}\n", "p.go:22:1: schedtest:snapshot must be a statement of its own"},
		{"after a label", f + "here:\n//schedtest:snapshot a = q.n\nfor k < 9 {\nk++\ncontinue here\n}\n}\n", "p.go:22:1: schedtest:snapshot must be a statement of its own"},
		{"before the first clause", f + "switch {\n//schedtest:snapshot a = q.n\ncase true:\n}\n}\n", "p.go:22:1: schedtest:snapshot must be a statement of its own"},
		{"after a return", f + "return\n//schedtest:snapshot a = q.n\n}\n", "p.go:22:1: schedtest:snapshot after return never runs"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if out, err := rewrite(t, "", decls+tt.code); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("want %q, got %v\n%s", tt.want, err, out)
			}
		})
	}
}

// Both old and snapshot must copy the entire value. A second embedding
// can rule out a reference admitted by one term of the first embedding.
func TestCopyConstraintIntersection(t *testing.T) {
	const prefix = `package p
type mixed interface{ ~int | ~[]byte }
type alias = mixed
func ok[T any](T) bool { return true }
`
	for _, tc := range []struct {
		constraint string
		copies     bool
	}{
		{"interface{~int | ~[]byte; comparable}", true},
		{"interface{comparable; alias}", true},
		{"interface{mixed; ~int | ~*int}", true},
		{"interface{~[2]bool | ~string | ~[]byte; comparable}", true},
		{"mixed", false},
		{"interface{~int | ~*int; comparable}", false},
		{"interface{~int | ~*int; ~string | ~*int}", false},
		{"interface{~int | ~[]byte | ~*int; comparable}", false},
	} {
		for _, test := range []string{
			"//schedtest:ensures ok(old(x))\nfunc f[T %s](x T){}\n",
			"func f[T %s](x T){\n//schedtest:snapshot before = x\n//schedtest:assert ok(before)\n}\n",
		} {
			src := prefix + strings.Replace(test, "%s", tc.constraint, 1)
			if _, err := rewrite(t, "", src); (err == nil) != tc.copies || err != nil && !strings.Contains(err.Error(), "would share memory") {
				t.Errorf("want copies=%t, got %v\n%s", tc.copies, err, src)
			}
		}
	}
}
