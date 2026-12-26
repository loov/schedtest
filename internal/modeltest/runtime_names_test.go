package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func localValue[T any]() any {
	type item struct{ X T }
	type alias = item
	return alias{}
}

func (boxOf[T]) localValue() any {
	type local[U any] struct{ X U }
	return func() any { return &local[byte]{} }()
}

func checkLocalSlice[T any](a *schedtest.Actor) {
	type values []T
	var x any = values(nil)
	panicProgram(a, "runtime runtime error: comparing uncomparable type modeltest.values[int]", func() { _ = x == x })
	panicProgram(a, "runtime interface conversion: interface {} is nil, not modeltest.values[int]", func() { var y any; _ = y.(values) })
}

func TestGenericLocalName(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("names", func(a *schedtest.Actor) {
			check := func(x any, name string) {
				panicProgram(a, "runtime interface conversion: interface {} is "+name+", not int", func() { _ = x.(int) })
			}
			check(localValue[int](), "modeltest.item[int]")
			check(localValue[string](), "modeltest.item[string]")
			check(boxOf[bool]{}.localValue(), "*modeltest.local[bool;uint8]")
			checkLocalSlice[int](a)
			check(boxOf[int]{}, "modeltest.boxOf[int]")
		})
	})
}
