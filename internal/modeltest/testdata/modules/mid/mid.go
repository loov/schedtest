// Package mid has no contracts. Its types lead to some that do.
package mid

import (
	"app/core"
	"dep"
)

type (
	// Alias stands for a type of dep.
	Alias = dep.T
	// Holder stores a type of dep.
	Holder struct {
		Name string
		T    dep.T
	}
	// Pointer stores a pointer to one.
	Pointer struct{ T *dep.T }
	// Box stores any type.
	Box[E any] struct{ Items [2]E }
	// Boxed stores an instance with a type of dep.
	Boxed struct{ Box[dep.T] }
	// Core stores a type from the module of the scenario.
	Core struct{ C core.C }
)
