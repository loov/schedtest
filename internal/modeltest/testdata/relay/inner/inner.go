// Package inner holds a hook that only package relay names.
package inner

func one() int { return 1 }

var hook = one

// SetHook replaces the hook.
func SetHook(f func() int) { hook = f }

// Hook calls the hook.
func Hook() int { return hook() }

type innerError struct{ _ int }

func (*innerError) Error() string { return "inner" }

// Err is an error with a type of its own.
var Err error = &innerError{}
