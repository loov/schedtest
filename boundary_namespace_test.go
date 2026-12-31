//lint:file-ignore U1000 These declarations reserve names in the compiled test package.

package schedtest_test

// The internal tests of schedtest place their lookup in the external
// test package. The names have to avoid declarations in this package.
type schedtest_st int
type schedtest__st int
type schedtest___st int
type schedtest____st int
