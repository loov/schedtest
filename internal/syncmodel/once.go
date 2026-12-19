// Package syncmodel holds Go versions of sync functions that the
// interpreter runs in place of the originals. The interpreter loads this
// file as source, so it may only use what the model supports. It builds as
// an ordinary package so that the compiler checks it.
//
// A panic in the callback fails the actor, so unlike Go these versions
// never need to repeat the panic to later callers.
package syncmodel

import "sync"

// OnceFunc runs in place of sync.OnceFunc.
func OnceFunc(f func()) func() {
	var once sync.Once
	return func() { once.Do(f) }
}

// ValueFunc carries the type argument of sync.OnceValue. The model has no
// way to instantiate a generic function on demand, but it can build the
// method of an instantiated type.
type ValueFunc[T any] func() T

// Once runs in place of sync.OnceValue.
func (f ValueFunc[T]) Once() func() T {
	var once sync.Once
	var value T
	return func() T {
		once.Do(func() { value = f() })
		return value
	}
}

// ValuesFunc carries the type arguments of sync.OnceValues.
type ValuesFunc[T1, T2 any] func() (T1, T2)

// Once runs in place of sync.OnceValues.
func (f ValuesFunc[T1, T2]) Once() func() (T1, T2) {
	var once sync.Once
	var v1 T1
	var v2 T2
	return func() (T1, T2) {
		once.Do(func() { v1, v2 = f() })
		return v1, v2
	}
}
