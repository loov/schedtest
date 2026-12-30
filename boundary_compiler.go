package schedtest

import (
	"errors"
	"fmt"
	"go/types"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/gosource"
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
	aliases   compiler.Source
}

func (l *testLinker) compiler(host *ssa.Package) *packageCompiler {
	return &packageCompiler{testLinker: l, host: host, machineNames: l.names(host), index: make(setupIndex), factories: make(map[string]string)}
}

func (c *packageCompiler) finish() error {
	if len(c.index) == 0 {
		return nil
	}
	var src compiler.Source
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
	var specialize snapshotEmitter
	if pkg == c.host && !testingSchedtest(pkg) && !c.shadow {
		specialize = emitTypedTemplate
		// Layout fixtures name fields of the original generated structs.
		if compiler.TestHost != nil || frames != nil {
			specialize = emitFixedTemplate
		}
	}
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
	layout, err := r.layout(c.blocks)
	var prefix string
	if compiler.TestHost != nil && r.specialize != nil && r.variant == nil {
		prefix = compiler.TestHost.Bind(r.host, compiler.TestLayout{
			Shared: r.shared, Fixed: layout.fixed != nil, Rejected: errors.Join(err, layout.rejection),
		})
	}
	if err != nil {
		// Defer a source diagnostic until the test selects this setup.
		c.index.add(addr, key, compiler.Fragment("@st.Rejected(%q,%s)", err.Error(), gosource.Bool(errors.As(err, new(Limitation)))))
		return nil
	}
	return c.register(addr, key, layout, prefix)
}

func (c *packageCompiler) register(addr setupAddress, key selection, layout setupLayout, prefix string) error {
	if layout.fixed != nil {
		var err error
		prefix, err = c.factory(layout.fixed, layout.inputs, prefix)
		if err != nil {
			return err
		}
	}
	c.index.add(addr, key, layout.binding(c, addr, key.shared, prefix))
	return nil
}

type snapshotEmitter func(fn *ssa.Function, a *analysis, frame *ssa.Function) (compiler.Source, error)

type setupRequest struct {
	host, frame *ssa.Function
	variant     *variantBuild
	shared      bool
	specialize  snapshotEmitter
}

type setupLayout struct {
	offset, inputs    int
	linear, unchanged bool
	features          frameFeatures
	fixed             compiler.Source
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
	if err != nil || r.specialize == nil || out.linear || len(fn.FreeVars) != 0 || cfg.FreshGlobals || len(cfg.Pools) != 0 {
		return out, err
	}
	if v != nil {
		out.fixed, err = v.emitFixed(fn, a, r.specialize)
	} else {
		out.fixed, err = r.specialize(fn, &a, r.frame)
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
		return compiler.Fragment("@st.Unchanged()")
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
		panicField = compiler.Fragment(",Panic:@%s(%s)", name, v.Value.ExactString())
	}
	return compiler.Fragment("%s.At(%d,%d,@st.NativeProjection{Reject:%q,Invariant:%q,Assertion:%q,NilPanic:%s%s})", prefix+"factorySSA", layout.offset, layout.features, plan.Reject, plan.Invariant, plan.Assertion, gosource.Bool(plan.NilPanic), panicField)
}

// Intern only complete, byte-identical Go artifacts. Each distinct
// factory keeps its own import scope and its own private declarations.
func (c *packageCompiler) factory(src compiler.Source, inputs int, prefix string) (string, error) {
	// Layout probes refer to private fields by setup. Name those factories
	// independently even if two setups produce identical source.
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
