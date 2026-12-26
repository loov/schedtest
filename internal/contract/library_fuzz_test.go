package contract

import "testing"

// F.Fuzz takes its function as an any.
func TestFuzzCallback(t *testing.T) {
	const box = "package p\nimport(\"sync\";\"testing\")\ntype box struct{mu sync.Mutex;n int}\n//schedtest:ensures x.n>0\nfunc(x *box) f(f *testing.F){x.n++;"
	for code, want := range map[string]bool{
		"f.Fuzz(func(*testing.T,[]byte){x.mu.Unlock()})":          true,
		"g:=func(*testing.T,int){x.mu.Unlock()};f.Fuzz(g)":        true,
		"var g any=func(*testing.T,int){x.mu.Unlock()};f.Fuzz(g)": true,
		"fuzz:=f.Fuzz;fuzz(func(*testing.T,int){x.mu.Unlock()})":  true,
		"f.Fuzz(func(*testing.T,[]byte){})":                       false,
		"f.Add(1);f.Log(x.n)":                                     false,
	} {
		t.Run(code, func(t *testing.T) { checkGuardSource(t, box+code, want) })
	}
}
