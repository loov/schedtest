package contract

import "testing"

// A list returns what the program put there.
func TestLibraryValues(t *testing.T) {
	const box = "package p\nimport(\"sync\";\"container/list\";\"container/ring\";\"os\")\nvar _ list.List;var _ ring.Ring;var _ os.File\ntype rel interface{Release()}\ntype item struct{n int};func(*item) Release(){}\ntype box struct{mu sync.Mutex;n int;l list.List}\n//schedtest:ensures x.n>0\nfunc(x *box) f(r rel){x.n++;"
	for code, want := range map[string]bool{
		"x.l.PushBack(r);x.l.Front().Value.(rel).Release()":             true,
		"for e:=x.l.Front();e!=nil;e=e.Next(){e.Value.(rel).Release()}": true,
		"ring.New(1).Value.(rel).Release()":                             true,
		"x.l.Front().Value.(func())()":                                  true,
		"x.l.PushBack(1);_=x.l.Front().Value.(int)":                     false,
		"x.l.Front().Value.(*item).Release()":                           false,
		"_=os.Args;os.Stdout.Close()":                                   false,
	} {
		t.Run(code, func(t *testing.T) { checkGuardSource(t, box+code, want) })
	}
}
