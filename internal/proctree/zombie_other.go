//go:build unix && !linux

package proctree

// zombies reports whether only dead processes that nobody has waited for
// are left in a group. Without a cheap way to tell, the answer is false.
func zombies(int) bool { return false }
