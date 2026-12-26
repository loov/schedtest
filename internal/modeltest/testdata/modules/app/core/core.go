// Package core has contracts and is reached only through another module.
package core

import "sync"

// C counts down to zero.
//
//schedtest:invariant c.N >= 0
type C struct {
	Mu sync.Mutex
	N  int
}
