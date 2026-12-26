package gosource

import "go/types"

// SomeTerm checks the underlying type, including every possible term of a
// type parameter. A term of an intersected constraint may overapproximate it.
func SomeTerm(t types.Type, matches func(types.Type) bool) bool {
	switch u := t.Underlying().(type) {
	case *types.Interface:
		for e := range u.EmbeddedTypes() {
			if SomeTerm(e, matches) {
				return true
			}
		}
	case *types.Union:
		for term := range u.Terms() {
			if SomeTerm(term.Type(), matches) {
				return true
			}
		}
	default:
		return matches(u)
	}
	return false
}
