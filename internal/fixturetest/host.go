//go:build !schedtest_ssa

package fixturetest

import (
	"errors"
	"fmt"
	"go/token"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// Option adds a layout or a frame request to one package build.
type Option func(*host)

// Main builds all named fixtures along with the ordinary package tests.
func Main(opts ...Option) {
	h := new(host)
	for _, opt := range opts {
		opt(h)
	}
	compiler.TestHost = h
	st.CompiledTestMain(nil)
}

// RequireAllFixed fails the package build if any default setup lacks a
// fixed layout. SharedMemory can still use managed frames.
func RequireAllFixed() Option { return func(h *host) { h.requireAll = true } }

// WithLanes adds partition and replay checks only to packages that need
// them. Other fixtures avoid instantiating the extra code for every layout.
func WithLanes() Option { return func(h *host) { h.lanes = true } }

// CompileCaseProbe compiles a setup for inspecting initial offers. Under
// crosscheck each search probes one path through the group.
func CompileCaseProbe[C any](input C, setup func(*st.Scenario, C)) (st.Machine[st.ModelState], error) {
	return st.CompileCase(input, setup)
}

// CompileSwap uses the normal factory for a declared invalid worker swap.
func CompileSwap(setup Setup, left int) (st.Machine[st.ModelState], error) {
	return st.Compile(setup)
}

type host struct {
	requireAll    bool
	seen          bool
	missing       error
	lanes         bool
	frames        []frameSpec
	files         []compiler.Source
	registrations compiler.Source
}

// Fixed shares the analysis and the ordinary inline factory with the
// package build. A frame request must actually change the selected call.
func (h *host) Fixed(fn *ssa.Function, cfg compiler.FixedConfig) (compiler.Source, error) {
	if cfg.SharedMemory || len(h.frames) == 0 || fn.Parent() != nil || fn.Signature.Recv() != nil {
		return compiler.Fixed(fn, cfg)
	}
	var inline compiler.Source
	frameNumber := 0
	for i := range h.frames {
		spec := &h.frames[i]
		if !spec.setup.matches(fn) {
			continue
		}
		helper, err := spec.helper.resolve(fn)
		if err != nil {
			return nil, err
		}
		// A setup can call multiple helpers. The ordinary layout must inline
		// each one. Compile a separate alternative for each requested frame.
		inline, err = compiler.FixedCall(fn, cfg, helper, false)
		if err != nil {
			return nil, err
		}
		frame, err := compiler.FixedCall(fn, cfg, helper, true)
		if err != nil {
			return nil, err
		}
		frameNumber++
		spec.prefix = "frame_" + fn.Name() + "_"
		if frameNumber > 1 {
			spec.prefix = fmt.Sprintf("frame%d_%s_", frameNumber, fn.Name())
		}
		spec.name = helper.Name()
		h.files = append(h.files, frame.Bind(spec.prefix))
	}
	if inline == nil {
		return compiler.Fixed(fn, cfg)
	}
	return inline, nil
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
		if !layout.Fixed && h.missing == nil {
			if rejected != nil {
				h.missing = fmt.Errorf("%s: fixed layout required: %w", fn, rejected)
			} else {
				h.missing = fmt.Errorf("%s: specialization skipped", fn)
			}
		}
	}
	if !layout.Fixed && rejected == nil {
		return ""
	}
	if fn.Parent() != nil || fn.Signature.Recv() != nil {
		return ""
	}
	if !shared && rejected != nil {
		for i := range h.frames {
			spec := &h.frames[i]
			if spec.setup.matches(fn) {
				spec.err = fmt.Errorf("%s: frame comparison failed: %w", fn, rejected)
			}
		}
	}
	prefix := "fixed_" + fn.Name() + "_"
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
		}
		h.registrations.Line("@fixture.Rejected(%s,%t,%q,%q,%d)", fn.Name(), shared, rejected.Error(), pos.Filename, pos.Line)
	} else if h.lanes && !shared {
		h.registrations.Line("@fixture.RegisterLanes(%s,%smachineSSA)", fn.Name(), prefix)
	} else {
		h.registrations.Line("@fixture.Register(%s,%t,%smachineSSA)", fn.Name(), shared, prefix)
	}
	if !shared && rejected == nil {
		for _, spec := range h.frames {
			if spec.prefix != "" && spec.setup.matches(fn) {
				h.registrations.Line("@fixture.RegisterFrame(%s,%q,%smachineSSA)", fn.Name(), spec.name, spec.prefix)
			}
		}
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
	for _, spec := range h.frames {
		if spec.err != nil {
			return nil, spec.err
		}
		if spec.prefix != "" {
			continue
		}
		pos := spec.setup
		return nil, fmt.Errorf("%s:%d: no compiled frame comparison", pos.file, pos.line)
	}
	if len(h.registrations) != 0 {
		h.registrations.Line("}")
		h.files = append(h.files, h.registrations)
	}
	return h.files, nil
}
