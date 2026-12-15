package model

import (
	"fmt"
	"reflect"
	"slices"
)

// The first word counts events. Each group of four records an invocation,
// response, input and output. Intern the whole sequence so two states with
// different histories cannot merge before the terminal check.
func (v *vm) operation(args []word) word {
	addr := args[0]
	if addr == 0 || addr != v.historyAddr {
		panic("use the history passed to CompileLinear")
	}
	data := slices.Clone(v.values[v.get(addr)])
	if len(data) == 0 {
		data = []word{0}
	}
	data[0]++
	var id word
	if len(args) == 2 {
		id = word(len(data) / 4)
		if id == 64 {
			panic("history exceeds 64 calls")
		}
		data = append(data, data[0], 0, args[1], 0)
	} else {
		id = args[1]
		if id < 0 || id >= word(len(data)/4) || data[4*id+2] != 0 {
			panic("invalid history index")
		}
		data[4*id+2], data[4*id+4] = data[0], args[2]
	}
	v.put(addr, v.pack(data...))
	return id
}

func historyWidth(t reflect.Type) int {
	switch t.Kind() {
	case reflect.Array:
		return t.Len() * historyWidth(t.Elem())
	case reflect.Struct:
		if t.NumField() == 0 {
			return 1
		}
		n := 0
		for i := range t.NumField() {
			field := t.Field(i)
			if !field.IsExported() {
				panic("history fields must be exported")
			}
			n += historyWidth(field.Type)
		}
		return n
	case reflect.Bool, reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return 1
	default:
		panic(fmt.Sprintf("unsupported history value %s", t))
	}
}

func (p *program) operations(state State, out reflect.Value) {
	p.mu.Lock()
	defer p.mu.Unlock()
	data := p.values[p.images[state].load(p.historyAddr)]
	out.Set(reflect.MakeSlice(out.Type(), len(data)/4, len(data)/4))
	for i := range out.Len() {
		op := out.Index(i)
		entry := data[1+4*i:]
		op.FieldByName("Start").SetInt(entry[0])
		op.FieldByName("End").SetInt(entry[1])
		p.unpackOperation(op.FieldByName("Input"), entry[2])
		p.unpackOperation(op.FieldByName("Output"), entry[3])
	}
}

func (p *program) unpackOperation(dst reflect.Value, x word) {
	if x == 0 {
		return
	}
	data := []word{x}
	if historyWidth(dst.Type()) > 1 {
		data = p.values[x]
	}
	var decode func(reflect.Value)
	decode = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Struct:
			if v.NumField() == 0 {
				data = data[1:]
				return
			}
			for i := range v.NumField() {
				decode(v.Field(i))
			}
			return
		case reflect.Array:
			for i := range v.Len() {
				decode(v.Index(i))
			}
			return
		case reflect.Bool:
			v.SetBool(data[0] != 0)
		case reflect.String:
			v.SetString(p.text[data[0]])
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			v.SetInt(data[0])
		default:
			v.SetUint(uint64(data[0]))
		}
		data = data[1:]
	}
	decode(dst)
}
