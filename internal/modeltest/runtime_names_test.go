package modeltest

import (
	"context"
	"runtime/trace"
	"strings"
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

func firstLocal() any {
	type item int
	return boxOf[*item]{}
}

func secondLocal() any {
	type item int
	return boxOf[*item]{}
}

func TestLocalTypeArgument(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("names", func(a *schedtest.Actor) {
			message := func(x any) string { return recoveredText(func() { _ = x.(int) }) }
			first, second := message(firstLocal()), message(secondLocal())
			if first == second || !strings.Contains(first, "modeltest.item·") || !strings.Contains(second, "modeltest.item·") {
				a.Fatalf("local type arguments %q and %q", first, second)
			}
		})
	})
}

type aliasReceiver struct{}

func (aliasReceiver) act() {}

type receiverAlias = aliasReceiver
type genericAlias = box[int]

func TestNilMethodAlias(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("method", func(a *schedtest.Actor) {
			const pkg = "runtime value method github.com/loov/schedtest/internal/modeltest."
			call := opaque((*receiverAlias).act)
			panicProgram(a, pkg+"aliasReceiver.act called using nil *aliasReceiver pointer", func() { call(nil) })
			call(&receiverAlias{})
			type aliasPointer = *receiverAlias
			panicProgram(a, pkg+"aliasReceiver.act called using nil *aliasReceiver pointer", func() {
				opaque[interface{ act() }](aliasPointer(nil)).act()
			})
			panicProgram(a, pkg+"box[...].Error called using nil *box[...] pointer", func() { _ = opaque((*genericAlias).Error)(nil) })
		})
	})
}

type traceKeyParent struct{ context.Context }

func (traceKeyParent) Value(key any) any {
	_ = key.(int)
	return nil
}

func TestTraceKeyName(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("trace", func(a *schedtest.Actor) {
			panicProgram(a, "runtime interface conversion: interface {} is trace.traceContextKey, not int", func() {
				_, task := trace.NewTask(traceKeyParent{context.Background()}, "key")
				task.End()
			})
		})
	})
}
