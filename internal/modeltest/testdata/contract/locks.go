package contract

import "sync"

//schedtest:lockorder First.Mu < Second.Mu

// First is locked before Second.
type First struct{ Mu sync.Mutex }

// Second is locked after First.
type Second struct{ Mu sync.Mutex }
