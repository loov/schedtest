package contract

import "testing"

func TestPromotedCallbackRead(t *testing.T) {
	const ptr = "type node struct{};func(n *node) ok()bool{return n!=nil};type box struct{mu sync.Mutex;*node}\n"
	const method = "\nfunc(x *box) f(){x.mu.Lock();x.node=&node{};x.mu.Unlock()"
	for _, expr := range []string{
		"slices.ContainsFunc([]*box{x}, (*box).ok)",
		"func()bool{f:=(*box).ok;return slices.ContainsFunc([]*box{x},f)}()",
		"func()bool{f:=slices.ContainsFunc[[]*box];return f([]*box{x},(*box).ok)}()",
	} {
		checkGuardSource(t, transferImports+ptr+"//schedtest:ensures "+expr+method, true)
	}
	checkGuardSource(t, transferImports+ptr+"//schedtest:ensures len(slices.Clone([]func(*box)bool{(*box).ok}))==1"+method, false)
	const value = "type stat struct{ n int };func (s stat) ok()bool{return s.n>0}; type box struct{mu sync.Mutex;stat}\n"
	checkGuardSource(t, transferImports+value+"//schedtest:ensures slices.ContainsFunc([]*box{x},(*box).ok)\nfunc(x *box) f(){x.mu.Lock();x.n++;x.mu.Unlock()", true)
}
