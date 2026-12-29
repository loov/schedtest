package schedtest

// Index returns the word address of slice element j and panics if j is out of
// bounds.
func (e *Executor) Index(id, j, width int64) int64 {
	if id == 0 || j < 0 || j >= e.values[id][1] {
		panic(e.indexError(j, e.Len(id)))
	}
	return e.values[id][0] + j*width
}

// ArrayIndex returns the word address of element j in a pointer to an
// array. Check the pointer before the index, including for empty arrays.
func (e *Executor) ArrayIndex(base, j, n, width int64) int64 {
	if base == 0 {
		panic(nilDereference)
	}
	if j < 0 || j >= n {
		panic(e.indexError(j, n))
	}
	return base + j*width
}

// Len reads a packed slice's length, treating a nil slice as empty.
func (e *Executor) Len(id int64) int64 {
	if id == 0 {
		return 0
	}
	return e.values[id][1]
}
