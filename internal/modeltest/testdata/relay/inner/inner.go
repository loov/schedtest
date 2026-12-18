// Package inner holds a hook that only package relay names.
package inner

func one() int { return 1 }

var hook = one

// SetHook replaces the hook.
func SetHook(f func() int) { hook = f }

// Hook calls the hook.
func Hook() int { return hook() }
