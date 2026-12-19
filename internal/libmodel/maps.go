package libmodel

// Map carries the key and value types of maps.Clone, which reaches the
// runtime.
type Map[K comparable, V any] map[K]V

// Clone runs in place of maps.Clone.
func (m Map[K, V]) Clone() Map[K, V] {
	if m == nil {
		return nil
	}
	r := make(Map[K, V], len(m))
	for k, v := range m {
		r[k] = v
	}
	return r
}
