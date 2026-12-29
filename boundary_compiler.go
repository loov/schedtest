package schedtest

import (
	"cmp"
	"errors"
	"fmt"
	"go/types"
	"path/filepath"
	"slices"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// Only typed factories need access to the host's private declarations.
// Imported setups use the same compiler, with specialization disabled.
type packageCompiler struct {
	*testLinker
	host      *ssa.Package
	index     setupIndex
	factories map[string]string
	aliases   []byte
}

func (l *testLinker) compiler(host *ssa.Package) *packageCompiler {
	return &packageCompiler{testLinker: l, host: host, index: make(setupIndex), factories: make(map[string]string)}
}

func (c *packageCompiler) finish() error {
	if len(c.index) == 0 {
		return nil
	}
	src := fmt.Appendf(nil, "package %s\nimport st %q\n", overlayPackage(c.host), "github.com/loov/schedtest")
	src = append(src, c.aliases...)
	return c.write(c.host, append(src, c.index.source()...))
}

func (c *packageCompiler) compilePackage(pkg *ssa.Package, meta gosource.Package, paths []string, sources sourceVariants, inputs overlayInputs) error {
	roots := setupRoots(pkg)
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
	var key selection
	if v != nil {
		key.variant, key.shared = v.id, v.config.SharedMemory
		if v.pkg != nil {
			prog = v.pkg.Prog
		}
	}
	programScopes.Store(prog, newScopes(prog))
	defer programScopes.Delete(prog)
	slices.SortFunc(roots, func(a, b *ssa.Function) int { return cmp.Compare(a.Pos(), b.Pos()) })
	for _, host := range roots {
		pos := pkg.Prog.Fset.Position(host.Pos())
		if !pos.IsValid() {
			continue
		}
		file := sourceFile{filepath.Join(meta.ImportPath, filepath.Base(pos.Filename)), filepath.Clean(pos.Filename)}
		key.literal = host.Parent() != nil
		specialize := pkg == c.host && !testingSchedtest(pkg) && historyArgs(host) == nil
		add := func(k selection) error {
			layout, err := c.layout(host, frames[host], v, k.shared, specialize)
			var expr string
			if err != nil {
				expr = fmt.Sprintf("st.Rejected(%q,%t)", err.Error(), errors.As(err, new(Limitation)))
			} else {
				expr, err = c.binding(layout, file.path, pos.Line, k)
				if err != nil {
					return err
				}
			}
			c.index.add(file, pos.Line, k, expr)
			return nil
		}
		if err := add(key); err != nil {
			return err
		}
		if v == nil && frames[host] == nil {
			memory := key
			memory.shared = true
			if err := add(memory); err != nil {
				return err
			}
		}
	}
	return nil
}

type setupLayout struct {
	offset, inputs    int
	linear, unchanged bool
	features          frameFeatures
	fixed             []byte
	native            nativeProjection
}

// Analyze exactly once per setup and configuration. The managed layout
// is always required for budgets, diagnostics and replays. Specializing
// the same graph is optional unless a test asks for a particular frame.
func (c *packageCompiler) layout(host, frame *ssa.Function, v *variantBuild, shared, specialize bool) (out setupLayout, err error) {
	defer recoverFixed(host, &err)
	fn, cfg := host, ModelConfig{SharedMemory: shared}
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
	out.features, err = c.blocks.collect(a)
	if err != nil || !specialize || len(fn.FreeVars) != 0 || cfg.FreshGlobals || len(cfg.Pools) != 0 {
		return out, err
	}
	if v != nil {
		out.fixed, err = v.emitFixed(fn, &a)
	} else {
		out.fixed, err = emitFixedCalls(fn, &a, frame)
	}
	if err != nil && frame == nil {
		out.fixed = nil
		return out, nil
	}
	if err == nil && !shared && v == nil {
		out.native = explicitProjection(&a)
	}
	return out, err
}

func (c *packageCompiler) binding(layout setupLayout, file string, line int, key selection) (string, error) {
	if layout.unchanged {
		return "st.Unchanged()", nil
	}
	if layout.fixed == nil {
		return managedExpr(layout.offset, layout.inputs, layout.linear), nil
	}
	factory, err := c.factory(layout.fixed, layout.inputs)
	if err != nil {
		return "", err
	}
	plan := layout.native
	if key.shared {
		plan.Reject = fmt.Sprintf("%s:%d: native projection does not support SharedMemory", file, line)
	} else if key.variant != "" {
		plan.Reject = fmt.Sprintf("%s:%d: native projection does not support source variants", file, line)
	}
	panicField := ""
	if v := plan.Panic; v != nil {
		// Keep the dynamic type of a named scalar even when its name
		// collides with an import or a local in the generated lookup.
		typ := types.TypeString(types.Unalias(v.Type()), func(*types.Package) string { return "" })
		name := fmt.Sprintf("panicType%d", len(c.aliases))
		c.aliases = fmt.Appendf(c.aliases, "type %s = %s\n", name, typ)
		panicField = ",Panic:" + name + "(" + v.Value.ExactString() + ")"
	}
	return fmt.Sprintf("%s.At(%d,%d,st.NativeProjection{Reject:%q,Invariant:%q,Assertion:%q,NilPanic:%t%s})", factory, layout.offset, layout.features, plan.Reject, plan.Invariant, plan.Assertion, plan.NilPanic, panicField), nil
}

// Intern only complete, byte-identical Go artifacts. Each distinct
// factory keeps its own import scope and its own private declarations.
func (c *packageCompiler) factory(src []byte, inputs int) (string, error) {
	if name, ok := c.factories[string(src)]; ok {
		return name, nil
	}
	ctor := "FixedFactory"
	if inputs == 1 {
		ctor = "CaseFactory"
	}
	name := machineName(len(c.files), c.host.Pkg.Scope(), "factorySSA")
	code := fmt.Appendf(src, "\nvar factorySSA = st.%s(machineSSA)\n", ctor)
	if err := c.write(c.host, code); err != nil {
		return "", err
	}
	c.factories[string(src)] = name
	return name, nil
}
