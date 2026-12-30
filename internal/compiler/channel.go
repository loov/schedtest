package compiler

import (
	_ "embed"
	"strings"
)

//go:embed channel.tmpl
var channelRuntime string

// ChannelRuntime binds the transfer helpers to the record containing
// the channel buffers and parked operands.
func ChannelRuntime(prefix, world string) string {
	return strings.NewReplacer("@worldSSA", world, "@", prefix).Replace(channelRuntime)
}

// CaseCapacity bounds case-dependent buffers in a comparable snapshot.
// Charge the whole reservation against the layout budget even when
// the caller supplies zero for a rendezvous channel.
const CaseCapacity = 64

// EmitChannelHistory reads the same pending operation and transfer as
// Resume. The caller must prove that a single channel accounts for
// all communication and that each wait has just one endpoint.
func EmitChannelHistory(src *Source, prefix, buffers string) {
	src.Line(`@st.BindChannelHistory(&m,func(s *@worldSSA,c @st.Choice)@st.ChannelStep{
		w:=%[2]s
		p:=w.Wait[c.Actor]
		if p.op==0 || p.done {return @st.ChannelStep{}}
		op:=%[1]soperationsSSA[p.op].cases[0]
		b:=%[1]sbufferAtSSA(w,op.field)
		peer:=-1
		if c.Variant>=0 {
			t,_:=%[1]stransfersSSA(w,c.Actor,c.Variant)
			peer=t.peer
		}
		return @st.ChannelStep{Active:true,Send:op.send,Peer:peer,Len:int(*b.n),Cap:b.capacity}
	})`, prefix, buffers)
}
