package modeltest

import (
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

var genericPool = sync.Pool{}

//lint:ignore U1000 only ModelConfig.Pools names it
func genericFactory[T ~uint8]() any {
	var n T
	for range 256 {
		n++
	}
	if n != 0 {
		panic("no wrap")
	}
	return "wrapped"
}

// TestGenericPoolFactory checks that a pool factory needs type arguments
// too. ModelConfig.Pools can name a function that Replacement refuses.
func TestGenericPoolFactory(t *testing.T) {
	cfg := schedtest.ModelConfig{Pools: map[string]string{"modeltest.genericPool": "genericFactory"}}
	_, err := cfg.Compile(func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { genericPool.Get() })
	})
	if err == nil || !strings.Contains(err.Error(), "pool factory must be func() any: genericFactory") {
		t.Fatal(err)
	}
}
