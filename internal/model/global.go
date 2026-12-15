package model

import (
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

type initializer struct {
	global  *ssa.Global
	value   *ssa.Const
	channel *ssa.MakeChan
	closed  bool
}

func (a *analysis) global(g *ssa.Global, cfg Config) bool {
	g.Pkg.Build()
	if isSentinel(g) || (slices.Contains(cfg.Sentinels, g.String()) && types.Identical(g.Type().(*types.Pointer).Elem(), types.Universe.Lookup("error").Type())) {
		return true
	}
	for _, init := range a.globals {
		if init.global == g {
			return true
		}
	}
	init := initializer{global: g}
	if !init.scan(g.Pkg.Func("init"), map[*ssa.Function]bool{}) || (init.channel == nil && init.value == nil) {
		return false
	}
	if init.channel != nil {
		a.hasBacking = true
	}
	a.globals = append(a.globals, init)
	return true
}

// Only accept a direct initializer and an optional unconditional close.
// A helper that references this variable could change its initial value.
func (init *initializer) scan(fn *ssa.Function, seen map[*ssa.Function]bool) bool {
	if fn == nil || seen[fn] {
		return true
	}
	seen[fn] = true
	for _, block := range fn.Blocks {
		for _, ins := range block.Instrs {
			if _, debug := ins.(*ssa.DebugRef); debug {
				continue
			}
			var args [4]*ssa.Value
			for _, arg := range ins.Operands(args[:0]) {
				if arg == nil {
					continue
				}
				if helper, ok := (*arg).(*ssa.Function); ok && helper.Pkg == fn.Pkg && !init.scan(helper, seen) {
					return false
				}
				if *arg == init.global && !init.accept(fn, ins) {
					return false
				}
			}
		}
	}
	return true
}

func (init *initializer) accept(fn *ssa.Function, ins ssa.Instruction) bool {
	switch op := ins.(type) {
	case *ssa.Store:
		if fn.Name() != "init" || op.Addr != init.global || init.channel != nil || init.value != nil {
			return false
		}
		switch x := op.Val.(type) {
		case *ssa.Const:
			basic, ok := x.Type().Underlying().(*types.Basic)
			if !ok || basic.Info()&(types.IsBoolean|types.IsInteger|types.IsString) == 0 {
				return false
			}
			init.value = x
		case *ssa.MakeChan:
			if _, ok := x.Size.(*ssa.Const); !ok {
				return false
			}
			init.channel = x
		default:
			return false
		}
		return true
	case *ssa.UnOp:
		if op.Op != token.MUL || !strings.HasPrefix(fn.Name(), "init#") || len(fn.Blocks) != 1 || init.closed {
			return false
		}
		for _, ref := range *op.Referrers() {
			if _, debug := ref.(*ssa.DebugRef); debug {
				continue
			}
			call, ok := ref.(*ssa.Call)
			if !ok {
				return false
			}
			b, ok := call.Call.Value.(*ssa.Builtin)
			if !ok || b.Name() != "close" || init.closed {
				return false
			}
			init.closed = true
		}
		return init.closed
	}
	return false
}

func (v *vm) initGlobals() {
	if len(v.globals) == 0 {
		return
	}
	v.globalValues = map[*ssa.Global]word{}
	for _, init := range v.globals {
		if ch := init.channel; ch != nil {
			addr := v.channel(v.constant(ch.Size.(*ssa.Const)), ch.Type().Underlying().(*types.Chan).Elem())
			if init.closed {
				v.closeChannel(addr)
			}
			v.globalValues[init.global] = addr
		} else {
			v.globalValues[init.global] = v.constant(init.value)
		}
	}
}
