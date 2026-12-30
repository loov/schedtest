//go:build !schedtest_ssa

package fixturetest

import (
	"fmt"
	"path/filepath"
	"reflect"
	"runtime"

	"golang.org/x/tools/go/ssa"
)

type frameSpec struct {
	name, prefix  string
	index         int
	err           error
	setup, helper declaration
}

// Frame requests both inline and framed layouts for calls to helper.
func Frame(setup Setup, helper any, others ...any) Option {
	return func(h *host) {
		for i, target := range append([]any{helper}, others...) {
			h.frames = append(h.frames, frameSpec{setup: location(setup), helper: location(target), index: i})
		}
	}
}

type declaration struct {
	file string
	line int
}

func location(fn any) declaration {
	value := reflect.ValueOf(fn)
	if value.Kind() != reflect.Func || value.IsNil() {
		panic("fixturetest.Frame requires two functions")
	}
	f := runtime.FuncForPC(value.Pointer())
	file, line := f.FileLine(f.Entry())
	return declaration{filepath.Clean(file), line}
}

func (d declaration) matches(fn *ssa.Function) bool {
	pos := fn.Prog.Fset.Position(fn.Pos())
	// The PC at entry can point to the first instruction in the body,
	// particularly when the compiler emits no prologue.
	if d.line != pos.Line && (fn.Syntax() == nil || d.line < pos.Line || d.line > fn.Prog.Fset.Position(fn.Syntax().End()).Line) {
		return false
	}
	// A -trimpath host records the import path in place of the directory.
	return d.file == filepath.Clean(pos.Filename) ||
		d.file == filepath.Join(fn.Pkg.Pkg.Path(), filepath.Base(pos.Filename))
}

func (d declaration) resolve(fn *ssa.Function) (*ssa.Function, error) {
	var helper *ssa.Function
	for _, member := range fn.Pkg.Members {
		if f, ok := member.(*ssa.Function); ok && d.matches(f) {
			if helper != nil {
				return nil, fmt.Errorf("%s: ambiguous frame helper at %s:%d", fn, d.file, d.line)
			}
			helper = f
		}
	}
	if helper == nil {
		return nil, fmt.Errorf("%s: no frame helper at %s:%d", fn, d.file, d.line)
	}
	// The actor calls a concrete instantiation. The package member for
	// a generic function is the origin and will never be expanded.
	if helper.TypeParams().Len() == 0 {
		return helper, nil
	}
	var instance *ssa.Function
	for _, actor := range fn.AnonFuncs {
		for _, block := range actor.Blocks {
			for _, instr := range block.Instrs {
				call, ok := instr.(*ssa.Call)
				if !ok {
					continue
				}
				f := call.Call.StaticCallee()
				if f == nil || f.Origin() != helper {
					continue
				}
				if instance != nil && instance != f {
					return nil, fmt.Errorf("%s: multiple instantiations of frame helper %s", fn, helper)
				}
				instance = f
			}
		}
	}
	if instance == nil {
		return nil, fmt.Errorf("%s: missing instantiation of frame helper %s", fn, helper)
	}
	return instance, nil
}
