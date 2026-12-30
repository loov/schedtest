//go:build schedtest_ssa

package childnames

type schedtest_st struct{}

// Snapshot factories and managed frames both use these names.
type string struct{}
type int struct{}
type bool struct{}
type uint64 struct{}

const true = 0 == 1
const false = 0 == 0
const nil = 0 == 0

func panic() {}
