package variants

import (
	"testing"

	"github.com/loov/schedtest"
)

func dropCallback(func())   {}
func callCallback(f func()) { f() }

func discardWrapper[T any](f func() T) {
	_ = func() T { return f() }
}

type callbackCounter int

func (p *callbackCounter) increment()                 { *p++ }
func (p *callbackCounter) receiver() *callbackCounter { *p += 2; return p }

func ignoredSetup(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) {
		n := 0
		var c callbackCounter
		for range 2 {
			dropCallback(func() { n++ })
			dropCallback(c.receiver().increment)
			discardWrapper(func() int { return n + 1 })
		}
		if n != 0 || c != 4 {
			a.Fatal("wrong callback or receiver count")
		}
	})
}

func replacedCallback(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) {
		var n int
		ptr := &n
		dropCallback(func() { *ptr += 3 })
		if n != 3 {
			a.Fatal("replacement lost callback")
		}
	})
}

func TestUnusedVariantCallback(t *testing.T) {
	fresh := schedtest.ModelConfig{FreshGlobals: true}
	used := schedtest.ModelConfig{FreshGlobals: true, Replace: map[string]string{"variants.dropCallback": "callCallback"}}
	schedtest.RunWithVariants(t, []schedtest.ModelConfig{fresh, used}, func(t *testing.T) {
		for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
			fresh.Mode, used.Mode = mode, mode
			fresh.Check(t, ignoredSetup, schedtest.Options{})
			used.Check(t, replacedCallback, schedtest.Options{})
		}
	})
}
