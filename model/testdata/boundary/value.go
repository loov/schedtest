package boundary

import "sync/atomic"

type Value struct{ n atomic.Int32 }

func (v *Value) Add(x int32) int32 { return v.n.Add(x) }
func (v *Value) Read() int32       { return v.n.Load() }

var ready = make(chan struct{})
var limit = 17

func init()                  { close(ready) }
func Ready() <-chan struct{} { return ready }
func Limit() int             { return limit }
