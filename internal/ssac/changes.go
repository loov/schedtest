package ssac

import (
	"fmt"
	"go/types"
	"strconv"

	"golang.org/x/tools/go/ssa"
)

// Name slots only when all shared storage consists of source scalars
// and scalar arrays. Lane packing changes indices and a view can give
// the same cell several paths. Leave those layouts to the default
// snapshot reporter until their source paths are known.
func (e *emitter) changeLabels() []string {
	if e.lanes != nil || len(e.types) == 0 {
		return nil
	}
	labels := make([]string, len(e.types))
	counts := map[string]int{"clock": 1, "heap": 1}
	for v, id := range e.fields {
		var name string
		switch v := v.(type) {
		case *ssa.Alloc:
			name = v.Comment
		case *ssa.Global:
			name = v.Name()
		case *ssa.Parameter:
			name = "input"
		default:
			continue
		}
		if name == "" || labels[id] != "" {
			return nil
		}
		labels[id] = name
		counts[name]++
	}
	for id, t := range e.types {
		if a, ok := t.(*types.Array); ok {
			t = a.Elem()
		}
		name := labels[id]
		if name == "" || !scalar(t) {
			return nil
		}
		// As in program.distinguishLabels, separate loop captures and
		// reserved names. The stable address here is the world slot.
		if counts[name] > 1 {
			labels[id] = name + "#" + strconv.Itoa(id)
		}
	}
	return labels
}

// Formatting belongs to diagnostic replay. The search stores neither
// names nor formatted values in the snapshot.
func (e *emitter) bindChanges(labels []string) {
	if len(labels) == 0 && !e.clock {
		return
	}
	e.line("m.Changes=func(a,b worldSSA)[]st.Change{var diff []st.Change")
	if e.clock {
		e.line(`if a.Clock.Now!=b.Clock.Now{diff=append(diff,st.Change{Field:"clock",Before:fmt.Sprint(a.Clock.Now),After:fmt.Sprint(b.Clock.Now)})}`)
	}
	for id, label := range labels {
		t := e.types[id]
		field := fmt.Sprintf("W%d", id)
		name := strconv.Quote(label)
		array, ok := t.(*types.Array)
		if ok {
			t = array.Elem()
			e.line("for i:=range a.%s{", field)
			field += "[i]"
			index := "i"
			if shift := e.arrayShift[id]; shift != 0 {
				index += "<<" + strconv.Itoa(shift)
			}
			name = fmt.Sprintf(`fmt.Sprint(%s,"[",%s,"]")`, name, index)
		}
		show := "fmt.Sprint(%s)"
		if t.(*types.Basic).Info()&types.IsString != 0 {
			show = `fmt.Sprintf("%%q",%s)`
		}
		e.line("if a.%s!=b.%s{diff=append(diff,st.Change{Field:%s,Before:%s,After:%s})}", field, field, name, fmt.Sprintf(show, "a."+field), fmt.Sprintf(show, "b."+field))
		if ok {
			e.line("}")
		}
	}
	e.line("return diff}")
}
