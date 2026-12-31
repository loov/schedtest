package search

import (
	"reflect"
	"testing"
)

func TestBlockedSignature(t *testing.T) {
	a := Violation(DirectiveWait + "first")
	b := Violation(DirectiveWait + "second")
	if FailureSignature(a) == FailureSignature(b) {
		t.Fatal(FailureSignature(a))
	}
}

// Type aliases must agree. Distinct defined and composite types may
// produce the same panic text, especially when they hold nil.
func TestRecordedType(t *testing.T) {
	type code int
	type alias = code
	seen := map[string]reflect.Type{}
	for _, v := range []any{
		(*code)(nil), (*alias)(nil), (*int)(nil),
		[]code(nil), [1]code{}, [2]code{},
		map[code]int(nil), map[int]code(nil),
		(chan int)(nil), (<-chan int)(nil), (chan<- int)(nil),
		(func(...code))(nil), (func([]code))(nil), (func() code)(nil),
		(*interface{ f(code) })(nil), (*interface{ f(int) })(nil),
		struct{ code }{}, struct{ code code }{},
	} {
		typ := reflect.TypeOf(v)
		key, err := recordedType(typ)
		if err != nil {
			t.Fatal(err)
		}
		if prior := seen[key]; key == "" || prior != nil && prior != typ {
			t.Errorf("%v and %v recorded as %q", prior, typ, key)
		}
		seen[key] = typ
	}
}
