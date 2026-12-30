package compiler

import (
	"fmt"
	"go/types"
	"strconv"

	"golang.org/x/tools/go/ssa"
)

// A setup allocation or case parameter owns the whole record, including
// fields never addressed by setup. Derived addresses are aliases and
// cannot supply another name for the same slot.
func changeRoot(v ssa.Value) string {
	switch v := v.(type) {
	case *ssa.Alloc:
		return v.Comment
	case *ssa.Global:
		return v.Name()
	case *ssa.Parameter:
		return "input"
	}
	return ""
}

// Use the record bindings rather than computing offsets again. An
// opaque, zero-sized case field contributes no state to the report.
func (r *record) labelChanges(labels []string, name string, t types.Type) bool {
	if r.slot == r.end {
		return true
	}
	if r.fields == nil {
		if labels[r.slot] != "" {
			return false
		}
		labels[r.slot] = name
		return true
	}
	switch t := t.Underlying().(type) {
	case *types.Struct:
		if t.NumFields() != len(r.fields) {
			return false
		}
		for i, child := range r.fields {
			field := t.Field(i)
			if !child.labelChanges(labels, name+"."+field.Name(), field.Type()) {
				return false
			}
		}
	case *types.Array:
		if t.Len() != int64(len(r.fields)) {
			return false
		}
		for i, child := range r.fields {
			if !child.labelChanges(labels, name+"["+strconv.Itoa(i)+"]", t.Elem()) {
				return false
			}
		}
	default:
		return false
	}
	return true
}

// Name slots only when all shared storage has a known source path.
// Lane packing changes indices and a view can give a cell several paths.
func (e *emitter) changeLabels() []string {
	if e.lanes != nil || len(e.types) == 0 {
		return nil
	}
	labels := make([]string, len(e.types))
	for v, id := range e.fields {
		name := changeRoot(v)
		if name == "" {
			continue
		}
		if labels[id] != "" {
			return nil
		}
		labels[id] = name
	}
	for v, r := range e.records {
		name := changeRoot(v)
		if name == "" {
			continue
		}
		ptr, ok := types.Unalias(v.Type()).(*types.Pointer)
		if !ok || !r.labelChanges(labels, name, ptr.Elem()) {
			return nil
		}
	}
	for id, t := range e.types {
		if a, ok := t.(*types.Array); ok {
			t = a.Elem()
		}
		name := labels[id]
		if name == "" || !scalar(t) && !isMutex(t) {
			return nil
		}
	}
	DistinguishLabels(labels)
	return labels
}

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

// Formatting belongs to diagnostic replay. The search stores neither
// names nor formatted values in the snapshot.
func (e *emitter) bindChanges(labels []string) {
	if len(labels) == 0 && !e.clock {
		return
	}
	e.line("m.Changes=func(a,b @worldSSA)[]@st.Change{var diff []@st.Change")
	if e.clock {
		e.line(`if a.Clock.Now!=b.Clock.Now{diff=append(diff,@st.Change{Field:"clock",Before:@fmt.Sprint(a.Clock.Now),After:@fmt.Sprint(b.Clock.Now)})}`)
	}
	for id, label := range labels {
		EmitChange(e.line, label, fmt.Sprintf("W%d", id), e.types[id], e.arrayShift[id])
	}
	e.line("return diff}")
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
