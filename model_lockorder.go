package schedtest

import (
	"cmp"
	"fmt"
	"go/constant"
	"go/types"
	"path/filepath"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/contract"
	"golang.org/x/tools/go/ssa"
)

// lockClass names the mutexes stored in one field of one type, such as
// Account.mu. The type is qualified by its package path. All instances of
// a generic type share one class.
type lockClass struct{ typ, field string }

func (c lockClass) String() string {
	return c.typ[strings.LastIndexByte(c.typ, '/')+1:] + "." + c.field
}

// lockOrder is the order that //schedtest:lockorder directives declare.
type lockOrder struct {
	// before holds a pair when an actor must take the first class before
	// the second, including pairs that follow from a chain, with the
	// directive that says so.
	before map[[2]lockClass]string
	// by orders two locks of one class by an integer field of their
	// values, lowest first.
	by map[lockClass]lockKey
}

// lockKey is the field that orders the locks of one class.
type lockKey struct{ field, site string }

// contractViolation stops the actor with a failed contract, see
// Executor.recoverFailure.
type contractViolation string

// readLockOrder collects the declared lock order from the functions the
// contract rewrite generated, see package contract. It reports a
// declared order that contradicts itself. It visits the functions in name
// order, so an order declared twice keeps the same site.
func readLockOrder(prog *ssa.Program) (lockOrder, error) {
	order := lockOrder{before: map[[2]lockClass]string{}, by: map[lockClass]lockKey{}}
	var fns []*ssa.Function
	for _, pkg := range prog.AllPackages() {
		for _, member := range pkg.Members {
			if fn, ok := member.(*ssa.Function); ok && strings.HasPrefix(fn.Name(), contract.LockOrderPrefix) && contractFunc(fn) {
				fns = append(fns, fn)
			}
		}
	}
	slices.SortFunc(fns, func(a, b *ssa.Function) int {
		return cmp.Or(strings.Compare(a.Pkg.Pkg.Path(), b.Pkg.Pkg.Path()), strings.Compare(a.Name(), b.Name()))
	})
	for _, fn := range fns {
		// Nothing calls fn, so a package that only declares types can
		// still be without bodies.
		buildPackage(fn)
		for _, block := range fn.Blocks {
			for _, ins := range block.Instrs {
				call, ok := ins.(*ssa.Call)
				if !ok || !contractFunc(call.Call.StaticCallee()) {
					continue
				}
				args := make([]string, len(call.Call.Args))
				for i, arg := range call.Call.Args {
					args[i] = constant.StringVal(arg.(*ssa.Const).Value)
				}
				switch call.Call.StaticCallee().Name() {
				case contract.LockBefore:
					pair := [2]lockClass{{args[0], args[1]}, {args[2], args[3]}}
					if _, ok := order.before[pair]; !ok {
						order.before[pair] = args[4]
					}
				case contract.LockBy:
					class, key := lockClass{args[0], args[1]}, lockKey{args[2], args[3]}
					first, ok := order.by[class]
					if ok && first.field != key.field {
						return order, fmt.Errorf("lock order at %s takes %s by %s, but the one at %s takes them by %s", first.site, class, first.field, key.site, key.field)
					}
					if !ok {
						order.by[class] = key
					}
				}
			}
		}
	}
	// Close the order over chains, so A < B and B < C also give A < C.
	classes := make([]lockClass, 0, 2*len(order.before))
	for pair := range order.before {
		classes = append(classes, pair[0], pair[1])
	}
	slices.SortFunc(classes, func(a, b lockClass) int {
		return cmp.Or(strings.Compare(a.typ, b.typ), strings.Compare(a.field, b.field))
	})
	classes = slices.Compact(classes)
	for _, k := range classes {
		for _, i := range classes {
			ik, ok := order.before[[2]lockClass{i, k}]
			if !ok {
				continue
			}
			for _, j := range classes {
				if _, ok := order.before[[2]lockClass{k, j}]; !ok {
					continue
				}
				if _, ok := order.before[[2]lockClass{i, j}]; !ok {
					order.before[[2]lockClass{i, j}] = ik
				}
			}
		}
	}
	for _, c := range classes {
		if site, ok := order.before[[2]lockClass{c, c}]; ok {
			return order, fmt.Errorf("lock order at %s puts %s before itself", site, c)
		}
	}
	return order, nil
}

// lockClassOf finds the class of the mutex at addr, the address of the
// value whose field holds it, and that value's struct type. A mutex that
// is not a field of a named struct type declared at package level has no
// class.
func (s *image) lockClassOf(addr int64) (lockClass, int64, *types.Struct) {
	i := s.objectAt(addr)
	if i < 0 || s.objects[i].elem == nil {
		return lockClass{}, 0, nil
	}
	obj := s.objects[i]
	t := obj.elem
	size := width(t)
	base := obj.base + (addr-obj.base)/size*size
	for {
		switch u := t.Underlying().(type) {
		case *types.Struct:
			found := false
			at := base
			for j := range u.NumFields() {
				f := u.Field(j)
				end := at + width(f.Type())
				if addr >= end {
					at = end
					continue
				}
				if at == addr && (isSpecial(f.Type(), "sync", "Mutex") || isSpecial(f.Type(), "sync", "RWMutex")) {
					var name string
					if named, ok := types.Unalias(t).(*types.Named); ok {
						name = s.typeName(named)
					}
					if name == "" {
						return lockClass{}, 0, nil
					}
					return lockClass{name, f.Name()}, base, u
				}
				t, base, found = f.Type(), at, true
				break
			}
			if !found {
				return lockClass{}, 0, nil
			}
		case *types.Array:
			size := width(u.Elem())
			base += (addr - base) / size * size
			t = u.Elem()
		default:
			return lockClass{}, 0, nil
		}
	}
}

// checkLockOrder fails the actor when the lock it just took breaks the
// declared order against a lock it already holds.
func (v *Executor) checkLockOrder(entry int64) {
	order := v.lockOrder
	if len(order.before)+len(order.by) == 0 || v.mode != inActor && v.mode != inSetup {
		return
	}
	held := v.ownLocks()
	if len(held) < 2 {
		return
	}
	addr := max(entry, -entry)
	class, base, st := v.lockClassOf(addr)
	if class == (lockClass{}) {
		return
	}
	for _, h := range held[:len(held)-1] {
		hclass, hbase, hst := v.lockClassOf(max(h, -h))
		if site, ok := order.before[[2]lockClass{class, hclass}]; ok {
			panic(contractViolation(fmt.Sprintf("lock order failed at %s: took %s while holding %s, but the lock order at %s takes %s first", v.lockSite(), class, hclass, site, class)))
		}
		key, ok := order.by[class]
		if !ok || hclass != class {
			continue
		}
		for j := range st.NumFields() {
			if st.Field(j).Name() != key.field {
				continue
			}
			// Instances of a generic type can place the key apart.
			k, hk := v.Load(base+offset(st, j)), v.Load(hbase+offset(hst, j))
			if typ := st.Field(j).Type(); !v.less(typ, hk, k) {
				key1, _ := v.formatWord(k, typ)
				key2, _ := v.formatWord(hk, typ)
				panic(contractViolation(fmt.Sprintf("lock order failed at %s: took %s with %s %s while holding one with %s %s, but the lock order at %s takes them by increasing %s", v.lockSite(), class, key.field, key1, key.field, key2, key.site, key.field)))
			}
		}
	}
}

// lockSite locates the current instruction for a lock order failure.
func (v *Executor) lockSite() string {
	pos := v.t.top().position()
	return fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
}

// typeName caches contract.ClassName, which every lock operation looks up.
func (p *program) typeName(t *types.Named) string {
	if name, ok := p.typeNames[t]; ok {
		return name
	}
	if p.typeNames == nil {
		p.typeNames = make(map[*types.Named]string)
	}
	name := contract.ClassName(t)
	p.typeNames[t] = name
	return name
}
