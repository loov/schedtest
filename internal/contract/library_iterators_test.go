package contract

import (
	"strings"
	"testing"
)

const iteratorBox = `package p
import("sync";"bytes";"strings";"slices";"iter";"unicode";"foreign")
var _=bytes.Lines;var _=strings.Lines;var _=slices.Sort[[]int];var _ iter.Seq[int];var _=unicode.IsSpace;var _=foreign.Count
type box struct{mu sync.Mutex;a []byte;rows [][]byte;s string}
func first[T any](seq iter.Seq[T])(v T){for v=range seq{break};return}
func local(a []byte)iter.Seq[[]byte]{return func(yield func([]byte)bool){yield(a)}}
func pairs(a []byte)iter.Seq2[int,[]byte]{return func(yield func(int,[]byte)bool){yield(0,a)}}
func through(a []byte)iter.Seq[[]byte]{return func(yield func([]byte)bool){local(a)(yield)}}
func reads(x *box){for l:=range local(nil){_=l};for l:=range through(nil){_=l}}
`

// The iterators of package bytes yield parts of their argument.
func TestLibraryIterators(t *testing.T) {
	for _, seq := range []string{
		"bytes.Lines(x.a)",
		"bytes.SplitSeq(x.a,nil)",
		"bytes.SplitAfterSeq(x.a,nil)",
		"bytes.FieldsSeq(x.a)",
		"bytes.FieldsFuncSeq(x.a,unicode.IsSpace)",
		"bytes.Lines(bytes.TrimSpace(x.a))",
		"slices.Chunk(x.a,2)",
		"slices.Values([][]byte{x.a})",
		"local(x.a)",
		"through(x.a)",
	} {
		for _, tt := range []struct {
			use  string
			want bool
		}{
			{"for l:=range SEQ{l[0]=1}", true},
			{"for l:=range SEQ{m:=l;clear(m)}", true},
			{"var l []byte;for l=range SEQ{};l[0]=1", true},
			{"func(){for l:=range SEQ{l[0]=1}}()", true},
			{"seq:=SEQ;for range 2{for l:=range seq{l[0]=1}}", true},
			{"seq:=SEQ;p:=&seq;for l:=range *p{l[0]=1}", true},
			{"h:=struct{s iter.Seq[[]byte]}{SEQ};for l:=range h.s{l[0]=1}", true},
			{"slices.Collect(SEQ)[0][0]=1", true},
			{"slices.AppendSeq([][]byte(nil),SEQ)[0][0]=1", true},
			{"first(SEQ)[0]=1", true},
			{"SEQ(func(l []byte)bool{l[0]=1;return true})", true},
			{"next,stop:=iter.Pull(SEQ);defer stop();l,_:=next();l[0]=1", true},
			{"next,_:=iter.Pull(SEQ);for l,ok:=next();ok;l,ok=next(){l[0]=1}", true},
			{"pull:=iter.Pull[[]byte];next,_:=pull(SEQ);l,_:=next();l[0]=1", true},
			{"foreign.Each(SEQ)", true},
			{"seq:=SEQ;foreign.Each(seq)", true},

			{"for range SEQ{}", false},
			{"n:=0;for l:=range SEQ{n+=len(l)+int(l[0])}", false},
			{"for l:=range SEQ{l=nil;_=l}", false},
			{"for l:=range SEQ{m:=slices.Clone(l);m[0]=1}", false},
			{"slices.Collect(SEQ)[0]=nil", false},
			{"next,stop:=iter.Pull(SEQ);defer stop();l,_:=next();_=l[0]", false},
		} {
			t.Run(seq+" "+tt.use, func(t *testing.T) {
				use := strings.ReplaceAll(tt.use, "SEQ", seq)
				checkGuardSource(t, iteratorBox+"//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();"+use+";x.mu.Unlock()", tt.want)
			})
		}
	}
	for use, want := range map[string]bool{
		"next,_:=iter.Pull2(pairs(x.a));_,l,_:=next();l[0]=1":                  true,
		"next,_:=iter.Pull2(slices.All([][]byte{x.a}));_,l,_:=next();l[0]=1":   true,
		"next,_:=iter.Pull2(pairs(x.a));i,l,_:=next();_=l[i]":                  false,
		"for l:=range strings.Lines(x.s){_=[]byte(l)}":                         false,
		"for l:=range bytes.Lines(slices.Clone(x.a)){l[0]=1}":                  false,
		"for l:=range bytes.Lines(x.rows[0]){l[0]=1}":                          false,
		"next,_:=iter.Pull(slices.Values(x.rows));l,_:=next();l[0]=1;_=x.a":    false,
		"next,_:=iter.Pull(slices.Values([]int{1}));i,_:=next();x.rows[i]=nil": false,
	} {
		t.Run(use, func(t *testing.T) {
			checkGuardSource(t, iteratorBox+"//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();"+use+";x.mu.Unlock()", want)
		})
	}
}

// A lock can also be released by the callback of such an iterator, or by
// an iterator of the program that a library runs.
func TestIteratorUnlocks(t *testing.T) {
	for use, want := range map[string]bool{
		"_=bytes.FieldsFuncSeq(x.a,func(rune)bool{x.mu.Unlock();return true})":                          false,
		"_=strings.FieldsFuncSeq(x.s,func(rune)bool{x.mu.Unlock();return true})":                        false,
		"f:=bytes.FieldsFuncSeq;_=f(x.a,func(rune)bool{x.mu.Unlock();return true})":                     false,
		"f:=bytes.FieldsFuncSeq;for range f(x.a,func(rune)bool{x.mu.Unlock();return true}){}":           true,
		"seq:=bytes.FieldsFuncSeq(x.a,func(rune)bool{x.mu.Unlock();return true});_=slices.Collect(seq)": true,
		"for range bytes.FieldsFuncSeq(x.a,func(rune)bool{x.mu.Unlock();return true}){}":                true,
		"seq:=bytes.FieldsFuncSeq(x.a,func(rune)bool{x.mu.Unlock();return true});for range seq{}":       true,
		"for range strings.FieldsFuncSeq(x.s,func(rune)bool{x.mu.Unlock();return true}){}":              true,
		"for range bytes.FieldsFuncSeq(x.a,unicode.IsSpace){}":                                          false,
		"for range bytes.Lines(x.a){}": false,
		"next,stop:=iter.Pull(func(yield func(int)bool){x.mu.Unlock();yield(1)});next();stop()":    true,
		"next,stop:=iter.Pull(func(yield func(int)bool){yield(1)});next();stop()":                  false,
		"next,stop:=iter.Pull(slices.Values(x.rows));defer stop();next()":                          false,
		"next,stop:=iter.Pull2(slices.All(x.rows));defer stop();for{if _,_,ok:=next();!ok{break}}": false,
		"next,_:=iter.Pull(slices.Values([]func(){x.mu.Unlock}));f,_:=next();f()":                  true,
		"next,_:=iter.Pull(slices.Values([]func(){func(){}}));f,_:=next();f()":                     false,
	} {
		t.Run(use, func(t *testing.T) {
			checkGuardSource(t, iteratorBox+"//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.a[0]=1;"+use, want)
		})
	}
}
