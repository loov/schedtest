package machine

import (
	"reflect"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

// A missing callback can turn a failure into a successful search. Exercise
// the conversion with a nonzero, distinguishable value in each field.
func TestEngineFields(t *testing.T) {
	var m Machine[int]
	v := reflect.ValueOf(&m).Elem()
	for _, hook := range search.MachineHooks {
		f := v.FieldByName(hook.Name)
		if !f.IsValid() {
			t.Fatalf("missing Machine.%s", hook.Name)
		}
		switch f.Kind() {
		case reflect.Int:
			f.SetInt(int64(len(hook.Name)))
		case reflect.Func:
			f.Set(reflect.MakeFunc(f.Type(), func([]reflect.Value) []reflect.Value { panic(hook.Name) }))
		case reflect.Slice:
			f.Set(reflect.MakeSlice(f.Type(), 1, 1))
		case reflect.Pointer:
			f.Set(reflect.New(f.Type().Elem()))
		default:
			t.Fatalf("unhandled Machine.%s", hook.Name)
		}
	}
	got := reflect.ValueOf(m.engine())
	for f := range v.Type().Fields() {
		if !f.IsExported() {
			continue
		}
		a, b := v.FieldByName(f.Name), got.FieldByName(f.Name)
		if !b.IsValid() || a.IsZero() || b.IsZero() {
			t.Errorf("dropped Machine.%s", f.Name)
			continue
		}
		if a.Kind() == reflect.Slice {
			if a.Pointer() != b.Pointer() {
				t.Errorf("changed Machine.%s", f.Name)
			}
		} else if reflect.ValueOf(a.Interface()) != reflect.ValueOf(b.Interface()) && !reflect.DeepEqual(a.Interface(), b.Interface()) {
			t.Errorf("changed Machine.%s", f.Name)
		}
	}
}
