// Package importsigs mixes named setups and helpers with similar signatures.
package importsigs

import "github.com/loov/schedtest"

func ordinary(*schedtest.Scenario)                                        {}
func withCase(*schedtest.Scenario, *int)                                  {}
func linear(*schedtest.Scenario, *schedtest.History[int, int])            {}
func linearCase(*schedtest.Scenario, *schedtest.History[int, int], *int)  {}
func empty()                                                              {}
func other(*int)                                                          {}
func helper(*schedtest.Scenario, int, int)                                {}
func extra(*schedtest.Scenario, *schedtest.History[int, int], *int, *int) {}
func generic[T any](*schedtest.Scenario, T)                               {}
func variadic(*schedtest.Scenario, ...int)                                {}
func result(*schedtest.Scenario) int                                      { return 0 }

// Imported setups may spell either parameter through an alias.
type setupContext = *schedtest.Scenario
type history = *schedtest.History[int, int]

func aliased(setupContext, history) {}
