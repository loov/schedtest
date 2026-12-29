package schedtest

import (
	"errors"
	"fmt"
	"go/types"

	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/ssac"
	"golang.org/x/tools/go/ssa"
)

// Only typed factories need access to the host's private declarations.
// Imported setups use the same compiler, with specialization disabled.
type packageCompiler struct {
	*testLinker
	machineNames
	host      *ssa.Package
	index     setupIndex
	factories map[string]string
	aliases   ssac.Source
}

func (l *testLinker) compiler(host *ssa.Package) *packageCompiler {
	return &packageCompiler{testLinker: l, host: host, machineNames: l.names(host), index: make(setupIndex), factories: make(map[string]string)}
}

func (c *packageCompiler) finish() error {
	if len(c.index) == 0 {
		return nil
	}
	var src ssac.Source
	src.Line("package %s\nimport @st %q", overlayPackage(c.host), "github.com/loov/schedtest")
	src = append(src, c.aliases...)
	return c.write(c.prefix+"_", append(src, c.index.source()...))
}

// The single block library shares its destination package's namespace.
func (c *packageCompiler) finishBlocks() error {
	if len(c.blocks) == 0 {
		return nil
	}
	return c.write(c.prefix+"_", c.blocks.source(overlayPackage(c.host)))
}

func (c *packageCompiler) compilePackage(pkg *ssa.Package, meta gosource.Package, paths []string, sources sourceVariants, inputs overlayInputs) error {
	roots := setupRoots(pkg)
	if pkg != c.host && gosource.TrimmedPaths() {
		if err := c.includeImportDir(meta, roots); err != nil {
			return err
		}
	}
	if err := c.compile(meta, pkg, nil, nil, roots); err != nil {
		return err
	}
	for _, source := range sources {
		selected := source.selectRoots(meta, roots)
		if len(selected) == 0 {
			continue
		}
		variant := loadVariant(pkg, meta, paths, source, inputs)
		if err := c.compile(meta, pkg, nil, variant, selected); err != nil {
			return err
		}
	}
	return nil
}

func (c *packageCompiler) compile(meta gosource.Package, pkg *ssa.Package, frames map[*ssa.Function]*ssa.Function, v *variantBuild, roots []*ssa.Function) error {
	if len(roots) == 0 {
		return nil
	}
	prog := pkg.Prog
	if v != nil && v.pkg != nil {
		prog = v.pkg.Prog
	}
	programScopes.Store(prog, newScopes(prog))
	defer programScopes.Delete(prog)
	// Fixed factories use predeclared identifiers in the host scope.
	specialize := pkg == c.host && !testingSchedtest(pkg) && !c.shadow
	for _, host := range roots {
		r := setupRequest{host: host, frame: frames[host], variant: v, specialize: specialize}
		if err := c.add(meta.ImportPath, r); err != nil {
			return err
		}
		if v == nil && r.frame == nil {
			r.shared = true
			if err := c.add(meta.ImportPath, r); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *packageCompiler) add(importPath string, r setupRequest) error {
	addr := setupPosition(importPath, r.host)
	if addr.line == 0 {
		return nil
	}
	key := selection{literal: r.host.Parent() != nil, shared: r.shared}
	if v := r.variant; v != nil {
		key.variant, key.shared = v.id, v.config.SharedMemory
	}
	if ssac.FrameHelper != nil && r.specialize && !r.shared && r.variant == nil && r.frame == nil {
		helper, err := ssac.FrameHelper(r.host)
		if err != nil {
			return err
		}
		r.compare = helper
	}
	layout, err := r.layout(c.blocks)
	if r.compare != nil {
		if err != nil {
			return err
		}
		if layout.framed == nil {
			return fmt.Errorf("%s: no fixed frame layout for %s", r.host, r.compare)
		}
		if err := c.write("frame_"+r.host.Name()+"_", layout.framed); err != nil {
			return err
		}
	}
	var prefix string
	if layout.fixed != nil && err == nil {
		var writeErr error
		prefix, writeErr = c.factory(layout.fixed, layout.inputs, r)
		if writeErr != nil {
			return writeErr
		}
	}
	if ssac.Inspect != nil && r.specialize && r.variant == nil {
		if src := ssac.Inspect(r.host, r.shared, prefix, errors.Join(err, layout.rejection)); len(src) > 0 {
			if err := c.write(c.prefix+"_", src); err != nil {
				return err
			}
		}
	}
	if err != nil {
		// Defer a source diagnostic until the test selects this setup.
		c.index.add(addr, key, ssac.Fragment("@st.Rejected(%q,%s)", err.Error(), gosource.Bool(errors.As(err, new(Limitation)))))
		return nil
	}
	c.index.add(addr, key, layout.binding(c, addr, key.shared, prefix))
	return nil
}

type setupRequest struct {
	host, frame, compare *ssa.Function
	variant              *variantBuild
	shared, specialize   bool
}

type setupLayout struct {
	offset, inputs    int
	linear, unchanged bool
	features          frameFeatures
	fixed, framed     ssac.Source
	rejection         error
	native            nativeProjection
}

// Analyze exactly once per setup and configuration. The managed layout
// is always required for budgets, diagnostics and replays. Specializing
// the same graph is optional unless a test asks for a particular frame.
func (r setupRequest) layout(blocks frameShapes) (out setupLayout, err error) {
	host, v := r.host, r.variant
	defer recoverFixed(host, &err)
	fn, cfg := host, ModelConfig{SharedMemory: r.shared}
	if v != nil {
		fn, err = v.resolve(host)
		if err != nil {
			return out, err
		}
		cfg = v.config
	}
	if err := checkSetupBindings(fn); err != nil {
		return out, err
	}
	a, err := analyze(fn, cfg)
	if err != nil {
		return out, err
	}
	if v != nil && v.reusesDefault(&a) {
		return setupLayout{unchanged: true}, nil
	}
	out.offset = fn.Prog.Fset.PositionFor(fn.Pos(), false).Offset
	out.inputs = len(host.Params) - 1
	out.linear = historyArgs(host) != nil
	out.features, err = blocks.collect(a)
	if err != nil || !r.specialize || out.linear || len(fn.FreeVars) != 0 || cfg.FreshGlobals || len(cfg.Pools) != 0 {
		return out, err
	}
	if v != nil {
		out.fixed, err = v.emitFixed(fn, a)
	} else if r.compare != nil {
		config, err := fixedConfig(fn, &a, nil)
		if err != nil {
			return out, err
		}
		out.fixed, err = ssac.FixedCall(fn, config, r.compare, false)
		if err != nil {
			return out, err
		}
		out.framed, err = ssac.FixedCall(fn, config, r.compare, true)
		if err != nil {
			return out, err
		}
	} else {
		out.fixed, err = emitFixedTemplate(fn, &a, r.frame)
	}
	if err != nil && r.frame == nil {
		out.rejection = err
		out.fixed = nil
		return out, nil
	}
	if err == nil && !cfg.SharedMemory && v == nil {
		out.native = explicitProjection(&a)
	}
	return out, err
}

func (layout setupLayout) binding(c *packageCompiler, addr setupAddress, shared bool, prefix string) string {
	if layout.unchanged {
		return ssac.Fragment("@st.Unchanged()")
	}
	if layout.fixed == nil {
		return layout.managedExpr()
	}
	plan := layout.native
	if shared {
		plan.Reject = fmt.Sprintf("%s:%d: native projection does not support SharedMemory", addr.reported.path, addr.line)
	}
	panicField := ""
	if v := plan.Panic; v != nil {
		// Keep the dynamic type of a named scalar even when its name
		// collides with an import or a local in the generated lookup.
		typ := types.TypeString(types.Unalias(v.Type()), func(*types.Package) string { return "" })
		name := fmt.Sprintf("panicType%d", len(c.aliases))
		c.aliases.Line("type @%s = %s", name, typ)
		panicField = ssac.Fragment(",Panic:@%s(%s)", name, v.Value.ExactString())
	}
	return ssac.Fragment("%s.At(%d,%d,@st.NativeProjection{Reject:%q,Invariant:%q,Assertion:%q,NilPanic:%s%s})", prefix+"factorySSA", layout.offset, layout.features, plan.Reject, plan.Invariant, plan.Assertion, gosource.Bool(plan.NilPanic), panicField)
}

// Intern only complete, byte-identical Go artifacts. Each distinct
// factory keeps its own import scope and its own private declarations.
func (c *packageCompiler) factory(src ssac.Source, inputs int, r setupRequest) (string, error) {
	// Layout probes refer to private fields by setup. Name those factories
	// independently even if two setups produce identical source.
	var prefix string
	if ssac.FixturePrefix != nil && r.variant == nil {
		prefix = ssac.FixturePrefix(r.host, r.shared)
	}
	if prefix == "" {
		if existing, ok := c.factories[string(src)]; ok {
			return existing, nil
		}
		prefix = fmt.Sprintf("%s%d_", c.prefix, len(c.files))
	}
	ctor := "FixedFactory"
	if inputs == 1 {
		ctor = "CaseFactory"
	}

	code := src
	code.Line("var @factorySSA = @st.%s(@machineSSA)", ctor)
	if err := c.write(prefix, code); err != nil {
		return "", err
	}
	c.factories[string(src)] = prefix
	return prefix, nil
}
