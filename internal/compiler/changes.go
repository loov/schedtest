package compiler

import (
	"fmt"
	"go/types"
	"strconv"
)

// DistinguishLabels reserves runtime paths and gives repeated captures
// a stable identity based on their slot in the snapshot.
func DistinguishLabels(labels []string) {
	counts := map[string]int{"clock": 1, "heap": 1}
	for _, name := range labels {
		counts[name]++
	}
	for id, name := range labels {
		if counts[name] > 1 {
			labels[id] = name + "#" + strconv.Itoa(id)
		}
	}

}

// EmitChange formats a scalar or array slot during diagnostic replay.
func EmitChange(line func(string, ...any), label, field string, t types.Type, shift int) {
	name := strconv.Quote(label)
	array, ok := t.(*types.Array)
	if ok {
		t = array.Elem()
		line("for i:=range a.%s{", field)
		field += "[i]"
		index := "i"
		if shift != 0 {
			index += "<<" + strconv.Itoa(shift)
		}
		name = Fragment(`@fmt.Sprint(%s,"[",%s,"]")`, name, index)
	}
	show := pattern("@fmt.Sprint(%s)")
	if basic, ok := t.Underlying().(*types.Basic); ok && basic.Info()&types.IsString != 0 {
		show = pattern(`@fmt.Sprintf("%%q",%s)`)
	}
	line("if a.%s!=b.%s{diff=append(diff,@st.Change{Field:%s,Before:%s,After:%s})}", field, field, name, fmt.Sprintf(show, "a."+field), fmt.Sprintf(show, "b."+field))
	if ok {
		line("}")
	}
}
