// Copyright 2022 The Go Authors. All rights reserved.
// Portions adapted from Go's src/sync/oncefunc.go. See LICENSE-Go.

// Package libmodel holds Go versions of standard library code that the
// model runs in place of the originals. The compiler loads the
// whole package as source, so every file may only use what the model
// supports. It builds as an ordinary package so that the compiler checks it.
package libmodel

import "sync"

// OnceFunc runs in place of sync.OnceFunc. As in Go, a panic in f
// repeats for every call.
func OnceFunc(f func()) func() {
	var once sync.Once
	var valid bool
	var p any
	g := func() {
		defer func() {
			p = recover()
			f = nil // Release captures even when the initializer panics.
			if !valid {
				panic(p)
			}
		}()
		f()
		valid = true
	}
	return func() {
		once.Do(g)
		if !valid {
			panic(p)
		}
	}
}

// ValueFunc carries the type argument of sync.OnceValue. The model has no
// way to instantiate a generic function on demand, but it can build the
// method of an instantiated type.
type ValueFunc[T any] func() T

// Once runs in place of sync.OnceValue.
func (f ValueFunc[T]) Once() func() T {
	var value T
	g := OnceFunc(func() { value = f() })
	return func() T {
		g()
		return value
	}
}

// ValuesFunc carries the type arguments of sync.OnceValues.
type ValuesFunc[T1, T2 any] func() (T1, T2)

// Once runs in place of sync.OnceValues.
func (f ValuesFunc[T1, T2]) Once() func() (T1, T2) {
	var v1 T1
	var v2 T2
	g := OnceFunc(func() { v1, v2 = f() })
	return func() (T1, T2) {
		g()
		return v1, v2
	}
}
