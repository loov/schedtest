// Package broken has a directive that no tool reads.
package broken

// B holds a number.
//
//schedtest:invarient b.N >= 0
type B struct{ N int }
