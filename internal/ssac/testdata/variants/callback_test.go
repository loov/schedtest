package variants

import (
	"testing"

	st "github.com/loov/schedtest"
)

func dropCallback(func())   {}
func callCallback(f func()) { f() }

func discardWrapper[T any](f func() T) {
	_ = func() T { return f() }
}

type callbackCounter int

func (p *callbackCounter) increment()                 { *p++ }
func (p *callbackCounter) receiver() *callbackCounter { *p += 2; return p }

func ignoredSetup(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) {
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

func replacedCallback(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) {
		var n int
		ptr := &n
		dropCallback(func() { *ptr += 3 })
		if n != 3 {
			a.Fatal("replacement lost callback")
		}
	})
}

func TestUnusedVariantCallback(t *testing.T) {
	fresh := st.ModelConfig{FreshGlobals: true}
	used := st.ModelConfig{FreshGlobals: true, Replace: map[string]string{"variants.dropCallback": "callCallback"}}
	st.RunTestWithVariants(t, []st.ModelConfig{fresh, used}, func(t *testing.T) {
		for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
			fresh.Mode, used.Mode = mode, mode
			fresh.Check(t, ignoredSetup, st.Options{})
			used.Check(t, replacedCallback, st.Options{})
		}
	})
}
