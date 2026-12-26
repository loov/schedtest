package contract

import "testing"

func TestSliceDataReferences(t *testing.T) {
	const prefix = "package p\nimport(\"sync\";\"unsafe\")\nfunc data[T any](s []T)*T{return unsafe.SliceData(s)}\n" + guardedSlice
	for _, stmt := range []string{
		"*unsafe.SliceData(x.a)=1",
		"p:=unsafe.SliceData(x.a);*p=1",
		"p:=data(x.a);clear(unsafe.Slice(p,1))",
		"func(){*data(x.a)=1}()",
		"s:=[][]int{x.a};clear(*unsafe.SliceData(s))",
	} {
		checkGuardSource(t, prefix+stmt+";x.mu.Unlock()", true)
	}
	checkGuardSource(t, prefix+"p:=unsafe.SliceData(x.a);p=nil;_=p;x.mu.Unlock()", false)
	checkGuardSource(t, prefix+"s:=[][]int{x.a};*unsafe.SliceData(s)=nil;x.mu.Unlock()", false)
}
