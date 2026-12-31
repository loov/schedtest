package schedtest

import (
	"fmt"
	"go/types"
	"reflect"
	"slices"

	"github.com/loov/schedtest/internal/modelruntime"
	"github.com/loov/schedtest/internal/search"
	"golang.org/x/tools/go/ssa"
)

// operation interns the event count and each call's invocation, response,
// input and output. Distinct histories must survive until the terminal check.
func (v *executor) operation(args []int64) int64 {
	addr := args[0]
	if addr == 0 || addr != v.historyAddr {
		panic(search.Misuse("use the history passed to CompileLinear"))
	}
	data := append(v.parts[:0], v.values[v.Load(addr)]...)
	if len(data) == 0 {
		data = append(data, 0)
	}
	data[0]++
	var id int64
	if len(args) == 2 {
		id = int64(len(data) / 4)
		if id == 64 {
			panic(modelruntime.Limitation("history exceeds 64 calls"))
		}
		data = append(data, data[0], 0, args[1], 0)
	} else {
		id = args[1]
		if id < 0 || id >= int64(len(data)/4) || data[4*id+2] != 0 {
			panic(search.Misuse("invalid history index"))
		}
		data[4*id+2], data[4*id+4] = data[0], args[2]
	}
	v.parts = data
	v.Store(addr, v.pack(data...))
	return id
}

// historyWidth counts the words needed to represent a history input or result.
// It mirrors width: an empty struct or array still takes one word.
func historyWidth(t reflect.Type) int {
	switch t.Kind() {
	case reflect.Array:
		return max(1, t.Len()*historyWidth(t.Elem()))
	case reflect.Struct:
		if t.NumField() == 0 {
			return 1
		}
		n := 0
		for field := range t.Fields() {
			if !field.IsExported() {
				panic(search.Misuse("history fields must be exported"))
			}
			n += historyWidth(field.Type)
		}
		return n
	case reflect.Bool, reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return 1
	default:
		panic(modelruntime.Limitation(fmt.Sprintf("unsupported history value %s", t)))
	}
}

// decode unpacks the changed suffix and returns the number of calls shared
// with the previous history.
func (h *linearPrefix[S, I, O]) decode(p *modelExecution, state ModelState) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	data := p.values[p.view(state).load(p.historyAddr)]
	n := len(data) / 4
	common := 0
	for common < min(len(h.calls), n) {
		offset := 1 + 4*common
		if !slices.Equal(h.previous[offset:offset+4], data[offset:offset+4]) {
			break
		}
		common++
	}
	h.previous = data
	h.calls = slices.Grow(h.calls[:common], n-common)
	for i := common; i < n; i++ {
		entry := data[1+4*i:]
		h.calls = append(h.calls, Operation[I, O]{Start: int(entry[0]), End: int(entry[1])})
		op := &h.calls[i]
		p.unpackOperation(reflect.ValueOf(&op.Input).Elem(), entry[2])
		p.unpackOperation(reflect.ValueOf(&op.Output).Elem(), entry[3])
	}
	return common
}

// unpackOperation reconstructs a typed history input or result from its packed
// word.
func (p *modelExecution) unpackOperation(dst reflect.Value, x int64) {
	if x == 0 {
		return
	}
	data := []int64{x}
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
			for _, field := range v.Fields() {
				decode(field)
			}
			return
		case reflect.Array:
			if v.Len() == 0 {
				data = data[1:]
				return
			}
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

func historyArgs(root *ssa.Function) *types.TypeList {
	return historySignature(root.Signature)
}

func historySignature(sig *types.Signature) *types.TypeList {
	// A receiver occupies the first SSA parameter but is separate
	// from the declared parameters in the signature.
	i := 1
	if sig.Recv() != nil {
		i = 0
	}
	if sig.Params().Len() <= i {
		return nil
	}
	ptr, ok := types.Unalias(sig.Params().At(i).Type()).(*types.Pointer)
	if !ok || !isSpecial(ptr.Elem(), "github.com/loov/schedtest", "History") {
		return nil
	}
	return types.Unalias(ptr.Elem()).(*types.Named).TypeArgs()
}

// historyLayout checks the source types against the test binary before
// decoding calls by field offset. An overlay can change either argument.
func (p *modelExecution) historyLayout(root *ssa.Function) bool {
	args := historyArgs(root)
	if args.Len() != len(p.historyTypes) {
		return false
	}
	for i, t := range p.historyTypes {
		if !p.sameType(args.At(i), t) {
			return false
		}
	}
	return true
}
