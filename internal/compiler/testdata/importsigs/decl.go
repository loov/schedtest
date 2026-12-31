// Package importsigs mixes named setups and helpers with similar signatures.
package importsigs

import "github.com/loov/schedtest"

type S = *schedtest.Scenario
type H = *schedtest.History[int, int]

func ordinary(S)             {}
func withCase(S, *int)       {}
func linear(S, H)            {}
func linearCase(S, H, *int)  {}
func empty()                 {}
func other(*int)             {}
func helper(S, int, int)     {}
func extra(S, H, *int, *int) {}
func generic[T any](S, T)    {}
func variadic(S, ...int)     {}
func result(S) int           { return 0 }
