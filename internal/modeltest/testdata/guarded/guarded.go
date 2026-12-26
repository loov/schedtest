// Package guarded is a program that TestEnsuresPlainRead replaces.
package guarded

type Box struct{}

func New() *Box { return &Box{} }

func (x *Box) Run(v int) {}
