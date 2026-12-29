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
	built         bool
	err           error
	setup, helper declaration
}

// Frame requests both inline and framed layouts for calls to helper.
func Frame(setup Setup, helper any) Option {
	return func(h *host) {
		h.frames = append(h.frames, frameSpec{setup: location(setup), helper: location(helper)})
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
	if d.line != pos.Line {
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
	return helper, nil
}
