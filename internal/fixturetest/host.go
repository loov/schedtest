//go:build !schedtest_ssa

package fixturetest

import (
	"errors"
	"fmt"
	"go/scanner"
	"go/token"
	"path/filepath"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// Option adds fixture checks to one package build.
type Option func(*host)

// Main builds all named fixtures along with the ordinary package tests.
func Main(opts ...Option) {
	h := new(host)
	for _, opt := range opts {
		opt(h)
	}
	compiler.TestHost = h
	schedtest.CompiledTestMain(nil)
}

// RequireAllSnapshots fails the package build if any default setup lacks a
// typed layout. SharedMemory can still use managed frames.
func RequireAllSnapshots() Option { return func(h *host) { h.requireAll = true } }

// WithLanes adds partition and replay checks only to packages that need
// them. Other fixtures avoid instantiating the extra code for every layout.
func WithLanes() Option { return func(h *host) { h.lanes = true } }

// CompileCaseProbe compiles a setup for inspecting initial offers. Under
// crosscheck each search probes one path through the group.
func CompileCaseProbe[C any](input C, setup func(*schedtest.Scenario, C)) (schedtest.Compiled, error) {
	return schedtest.CompileCase(input, setup)
}

// CompileSwap uses the normal factory for a declared invalid worker swap.
func CompileSwap(setup Setup, left int) (schedtest.Compiled, error) {
	return schedtest.Compile(setup)
}

type host struct {
	requireAll    bool
	seen          bool
	missing       error
	lanes         bool
	files         []compiler.Source
	registrations compiler.Source
}

func (h *host) Bind(fn *ssa.Function, layout compiler.TestLayout) string {
	// A generic helper may have the signature of a setup. Its callers
	// supply type arguments, but a fixture registration has none.
	if fn.TypeParams().Len() != 0 {
		return ""
	}
	shared, rejected := layout.Shared, layout.Rejected
	if h.requireAll && !shared {
		h.seen = true
		if !layout.Snapshot && h.missing == nil {
			if rejected != nil {
				h.missing = fmt.Errorf("%s: typed layout required: %w", fn, rejected)
			} else {
				h.missing = fmt.Errorf("%s: specialization skipped", fn)
			}
		}
	}
	if !layout.Snapshot && rejected == nil {
		return ""
	}
	if fn.Parent() != nil || fn.Signature.Recv() != nil {
		return ""
	}
	prefix := "snapshot_" + fn.Name() + "_"
	if shared {
		prefix = "shared_" + fn.Name() + "_"
	}
	// Cases use their own input-specific factories. Keep their source
	// diagnostics, but never refer to an uninstantiated helper by name.
	caseDiagnostic := len(fn.Params) == 2 && rejected != nil
	if len(fn.Params) != 1 && !caseDiagnostic {
		return prefix
	}
	if len(h.registrations) == 0 {
		h.registrations.Line("package %s", fn.Pkg.Pkg.Name())
		h.registrations.Line("import @fixture %q", "github.com/loov/schedtest/internal/fixturetest")
		h.registrations.Line("func init(){")
	}
	if rejected != nil {
		var pos token.Position
		if d, ok := errors.AsType[*compiler.Diagnostic](rejected); ok {
			pos = d.Pos
		} else if d, ok := errors.AsType[*scanner.Error](rejected); ok {
			pos = d.Pos
		}
		// A -trimpath child reports files relative to the import path.
		// Only source files beside the setup belong to this package.
		var trimmed string
		setup := fn.Prog.Fset.Position(fn.Pos())
		if filepath.Dir(pos.Filename) == filepath.Dir(setup.Filename) {
			trimmed = filepath.Join(fn.Pkg.Pkg.Path(), filepath.Base(pos.Filename))
		}
		h.registrations.Line("@fixture.Rejected(%s,%t,%q,%q,%q,%d)", fn.Name(), shared, rejected.Error(), pos.Filename, trimmed, pos.Line)
	} else if h.lanes && !shared {
		h.registrations.Line("@fixture.RegisterLanes(%s,%smachineSSA)", fn.Name(), prefix)
	} else {
		h.registrations.Line("@fixture.Register(%s,%t,%smachineSSA)", fn.Name(), shared, prefix)
	}
	return prefix
}

func (h *host) Files() ([]compiler.Source, error) {
	if h.requireAll && !h.seen {
		return nil, fmt.Errorf("no setups to specialize")
	}
	if h.missing != nil {
		return nil, h.missing
	}
	if len(h.registrations) != 0 {
		h.registrations.Line("}")
		h.files = append(h.files, h.registrations)
	}
	return h.files, nil
}
