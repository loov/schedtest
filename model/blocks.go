package model

import "github.com/loov/schedtest/internal/model"

// Executor provides checked loads and stores to a compiled register block.
type Executor = model.Executor

// RegisterBlock installs a block emitted by schedtest -compiled.
func RegisterBlock(key string, fn func(*Executor, *int, []int64, []int64)) {
	model.Register(key, fn)
}
