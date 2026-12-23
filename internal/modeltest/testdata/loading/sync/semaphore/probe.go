// Package semaphore models an x/sync dependency that predates Go 1.22.
package semaphore

// First returns the value observed by the first closure.
func First() int {
	var fs []func() int
	for _, x := range []int{1, 2} {
		fs = append(fs, func() int { return x })
	}
	return fs[0]()
}
