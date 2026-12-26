// Package plain has no contracts, so its functions stay out of the model.
package plain

// P is a type to share.
type P struct{ N int }

// Double needs a replacement in a scenario.
func Double(v int) int { return 2 * v }
