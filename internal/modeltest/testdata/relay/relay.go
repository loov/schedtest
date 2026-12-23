// Package relay lets an importer replace a hook of package inner without
// importing inner itself.
package relay

import "github.com/loov/schedtest/internal/modeltest/testdata/relay/inner"

func two() int { return 2 }

// Install replaces the hook of package inner.
func Install() { inner.SetHook(two) }

// Hook calls the hook of package inner.
func Hook() int { return inner.Hook() }

// Call invokes a method without importing the receiver's package.
func Call(x interface{ Change() }) { x.Change() }

// CallGeneric invokes the same method through a type parameter.
func CallGeneric[T interface{ Change() }](x T) { x.Change() }

// Keep accepts a receiver without calling it.
func Keep(x interface{ Retain() }) { _ = x }

// Callback wraps a receiver in a helper from a different package.
type Callback[T interface{ Change() }] struct{ receiver T }

// Run passes control to the receiver.
func (c Callback[T]) Run() { c.receiver.Change() }

// Wrap puts x in a callback.
func Wrap[T interface{ Change() }](x T) Callback[T] { return Callback[T]{x} }
