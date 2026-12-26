// Package dep has contracts and belongs to another module than its user.
package dep

import (
	"sync"

	"plain"
)

// T counts down to zero.
//
//schedtest:invariant t.N >= 0
type T struct {
	Mu sync.Mutex
	N  int
}

// L is locked before T.
//
//schedtest:lockorder L.Mu < T.Mu
type L struct{ Mu sync.Mutex }

// Take removes n.
//
//schedtest:requires n > 0
//schedtest:ensures t.N == old(t.N)-n
func (t *T) Take(n int) { t.N -= n }

// Check only has a contract.
//
//schedtest:requires v > 0
func Check(v int) {}

// Double calls a package without contracts.
func Double(v int) int { return plain.Double(v) }
