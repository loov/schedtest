package schedtest

import (
	"bytes"
	"context"
	"fmt"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// GenerateBlocks emits test-only code for straight-line blocks and regions
// with branches and loops in reachable scenarios. Calls and suspension
// points stay in the shared interpreter.
func GenerateBlocks(dir string, paths []string) (code []byte, count int, err error) {
	return GenerateBlocksContext(context.Background(), dir, paths)
}

// GenerateBlocksContext is GenerateBlocks for the files that the go command
// selects with the given build flags, such as -tags=integration. It stops
// between scenarios when ctx ends.
func GenerateBlocksContext(ctx context.Context, dir string, paths []string, buildFlags ...string) (code []byte, count int, err error) {
	defer func() {
		if e := recover(); e != nil {
			err = fmt.Errorf("compiling blocks: %v", e)
		}
	}()
	meta, err := gosource.Build{Context: ctx, Flags: buildFlags}.List(dir)
	if err != nil {
		return nil, 0, err
	}
	pkg, err := loadPackage(meta, paths)
	if err != nil {
		return nil, 0, err
	}
	programScopes.Store(pkg.Prog, newScopes(pkg.Prog))
	defer programScopes.Delete(pkg.Prog)
	blocks := map[string][]instruction{}
	regions := map[string]*function{}
	// interpret keeps blocks registered in this binary out of the output.
	p := &program{funcs: map[*ssa.Function]*function{}, strings: map[string]int64{}}
	p.interpret = true
	visitScenarios(pkg, func(fn *ssa.Function) {
		if ctx.Err() != nil {
			return
		}
		// The selected test reports preflight errors and unsupported
		// code, so one such scenario must not drop the others' blocks.
		// Any other panic is a bug and fails the generation.
		defer func() {
			if e := recover(); e != nil {
				if _, ok := e.(limitation); !ok {
					panic(e)
				}
			}
		}()
		a, err := analyze(fn, ModelConfig{})
		if err != nil {
			return
		}
		for _, target := range a.functions {
			f := p.function(target)
			if key, ok := f.regionKey(); ok {
				regions[key] = f
				continue
			}
			f.blocks(func(_ int, key string, ops []instruction) { blocks[key] = ops })
		}
	})
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if len(blocks)+len(regions) == 0 {
		return nil, 0, nil
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "package %s\n", pkg.Pkg.Name())
	prefix := ""
	if pkg.Pkg.Path() != "github.com/loov/schedtest" {
		b.WriteString("import \"github.com/loov/schedtest\"\n")
		prefix = "schedtest."
	}
	b.WriteString("\n// init registers compiled instruction blocks for the scenarios in this package.\nfunc init(){\n")
	for _, key := range slices.Sorted(maps.Keys(blocks)) {
		fmt.Fprintf(&b, "%sRegisterBlock(%q,func(e *%sExecutor,pc *int,r,k []int64){\n", prefix, key, prefix)
		b.WriteString("defer e.CountOnPanic(pc,*pc)\n")
		for _, op := range blocks[key] {
			writeOp(&b, op)
		}
		b.WriteString("})\n")
	}
	for _, key := range slices.Sorted(maps.Keys(regions)) {
		fmt.Fprintf(&b, "%sRegisterRegion(%q,", prefix, key)
		writeRegion(&b, prefix, regions[key])
		b.WriteString(")\n")
	}
	b.WriteString("}\n")
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, "", b.Bytes(), parser.ParseComments)
	if err != nil {
		return nil, 0, err
	}
	if err := gosource.CheckPredeclared(pkg.Prog.Fset, pkg.Pkg, file); err != nil {
		return nil, 0, err
	}
	b.Reset()
	if err := format.Node(&b, fs, file); err != nil {
		return nil, 0, err
	}
	return b.Bytes(), len(blocks) + len(regions), nil
}

// operand spells a register or literal reference in generated Go code.
func operand(i int32) string {
	if i < 0 {
		return "k[" + strconv.Itoa(int(^i)) + "]"
	}
	return "r[" + strconv.Itoa(int(i)) + "]"
}

// localRegisters rewrites r[i] in region code to the local ri.
var localRegisters = regexp.MustCompile(`\br\[(\d+)\]`)

// writeOp emits the Go statements for one instruction in a compiled block.
func writeOp(b *bytes.Buffer, op instruction) {
	writeStatement(b, op)
	b.WriteString("(*pc)++\n")
}

// writeRegion emits a function that runs the register code of f. Every
// covered pc gets a label, since the interpreter can enter at any of
// them, and jumps become gotos. Control leaves through a return that
// stores the next pc. Back edges check the budget, so a loop without a
// scheduling point still reaches the instruction limit.
func writeRegion(b *bytes.Buffer, prefix string, f *function) {
	fmt.Fprintf(b, "func(e *%sExecutor,pc *int,r,k []int64,budget int)(n int){\n", prefix)
	// n counts the current instruction on entry to each label.
	b.WriteString("defer e.CountOnPanic(&n,1)\n")
	// Registers live in Go locals inside the region. Every exit stores
	// the ones the region writes. A runtime panic skips the store. The
	// frame can still run its deferred calls and return through its Recover
	// block, but those read only the addresses of named results, which come
	// from Allocs outside any region.
	used, written := map[int32]bool{}, map[int32]bool{}
	maxK := int32(-1)
	note := func(i int32, write bool) {
		if i < 0 {
			maxK = max(maxK, ^i)
			return
		}
		used[i] = true
		written[i] = written[i] || write
	}
	for _, op := range f.fast {
		if !inRegion(op) {
			continue
		}
		switch op.kind {
		case jump:
		case branchOp:
			note(op.x, false)
		case storeWord:
			note(op.x, false)
			note(op.y, false)
		case address, fieldLoad, loadWord, sliceLength, negate:
			note(op.dst, true)
			note(op.x, false)
		default:
			note(op.dst, true)
			note(op.x, false)
			note(op.y, false)
		}
		for _, t := range [...]int32{op.dst, op.y} {
			if (op.kind == jump || op.kind == branchOp) && t < 0 {
				for _, m := range f.edges[^t].moves {
					note(m.dst, true)
					note(m.src, false)
				}
			}
		}
	}
	regs := slices.Sorted(maps.Keys(used))
	if len(regs) > 0 {
		fmt.Fprintf(b, "_ = r[%d]\n", regs[len(regs)-1])
	}
	if maxK >= 0 {
		fmt.Fprintf(b, "_ = k[%d]\n", maxK)
	}
	for _, i := range regs {
		fmt.Fprintf(b, "r%d := r[%d]\n", i, i)
	}
	var flush strings.Builder
	for _, i := range regs {
		if written[i] {
			// R marks the slice so the local rewrite below skips it.
			fmt.Fprintf(&flush, "R[%d]=r%d\n", i, i)
		}
	}
	// pg caches the heap page of the last Load, see Executor.ReadPage.
	b.WriteString("var t [8]int64\n_ = t\nvar pg *[16]int64\npi := ^uint64(0)\n_, _ = pg, pi\nswitch *pc{\n")
	for pc, op := range f.fast {
		if inRegion(op) {
			fmt.Fprintf(b, "case %d: goto L%d\n", pc, pc)
		}
	}
	b.WriteString("}\npanic(\"region entered outside its code\")\n")
	// next continues at pc, inside the region or by returning to the
	// interpreter. A backward jump checks the budget first.
	next := func(from, pc int) {
		if pc >= len(f.fast) || !inRegion(f.fast[pc]) {
			fmt.Fprintf(b, "%s*pc=%d\nreturn\n", flush.String(), pc)
			return
		}
		if pc <= from {
			fmt.Fprintf(b, "if n>=budget{\n%s*pc=%d\nreturn}\n", flush.String(), pc)
		}
		fmt.Fprintf(b, "goto L%d\n", pc)
	}
	target := func(from int, t int32) {
		if t >= 0 {
			next(from, int(t))
			return
		}
		edge := f.edges[^t]
		for j, m := range edge.moves {
			fmt.Fprintf(b, "t[%d]=%s\n", j, operand(m.src))
		}
		for j, m := range edge.moves {
			fmt.Fprintf(b, "r[%d]=t[%d]\n", m.dst, j)
		}
		next(from, edge.pc)
	}
	body := b
	b = &bytes.Buffer{}
	defer func() {
		code := localRegisters.ReplaceAllString(b.String(), "r$1")
		body.WriteString(strings.ReplaceAll(code, "R[", "r["))
	}()
	for pc, op := range f.fast {
		if !inRegion(op) {
			continue
		}
		fmt.Fprintf(b, "L%d:\nn++\n", pc)
		switch op.kind {
		case jump:
			target(pc, op.dst)
			continue
		case branchOp:
			fmt.Fprintf(b, "if %s!=0{\n", operand(op.x))
			target(pc, op.dst)
			b.WriteString("}\n")
			target(pc, op.y)
			continue
		case address, fieldLoad:
			// The interpreter reports a runtime panic at the current pc.
			x := operand(op.x)
			fmt.Fprintf(b, "if %s==0{*pc=%d\ne.NilDereference()}\n%s=%s+%d\n", x, pc, operand(op.dst), x, op.y)
		case integerOp:
			switch token.Token(op.aux) {
			case token.QUO, token.REM, token.SHL, token.SHR:
				fmt.Fprintf(b, "*pc=%d\n", pc)
			}
		case loadWord:
			x, dst := operand(op.x), operand(op.dst)
			fmt.Fprintf(b, "if uint64(%s)>>4==pi{%s=pg[%s&15]}else{*pc=%d\n%s=e.Load(%s)\npg,pi=e.ReadPage(%s)}\n", x, dst, x, pc, dst, x, x)
		case storeWord:
			// The store can copy the cached page, so drop it.
			fmt.Fprintf(b, "*pc=%d\ne.Store(%s,%s)\npi=^uint64(0)\n", pc, operand(op.x), operand(op.y))
		case arrayAddress:
			shape := f.arrays[op.aux]
			fmt.Fprintf(b, "*pc=%d\n%s=e.ArrayIndex(%s,%s,%d,%d)\n", pc, operand(op.dst), operand(op.x), operand(op.y), shape.n, shape.size)
		case sliceAddress:
			id, j, dst := operand(op.x), operand(op.y), operand(op.dst)
			fmt.Fprintf(b, "{sb,sn:=e.Slice(%s)\nif uint64(%s)>=uint64(sn){*pc=%d\ne.Index(%s,%s,%d)}\n%s=sb+%s*%d}\n", id, j, pc, id, j, op.aux, dst, j, op.aux)
		}
		switch op.kind {
		case address, fieldLoad, loadWord, storeWord, sliceAddress, arrayAddress:
		default:
			writeStatement(b, op)
		}
		if pc+1 >= len(f.fast) || !inRegion(f.fast[pc+1]) {
			next(pc, pc+1)
		}
	}
	b.WriteString("}")
}

// writeStatement emits the Go statements for one register instruction.
func writeStatement(b *bytes.Buffer, op instruction) {
	dst, x, y := operand(op.dst), operand(op.x), operand(op.y)
	switch op.kind {
	case address, fieldLoad:
		fmt.Fprintf(b, "if %s==0{e.NilDereference()}\n%s=%s+%d\n", x, dst, x, op.y)
	case loadWord:
		fmt.Fprintf(b, "%s=e.Load(%s)\n", dst, x)
	case storeWord:
		fmt.Fprintf(b, "e.Store(%s,%s)\n", x, y)
	case equal, unequal:
		sign := "=="
		if op.kind == unequal {
			sign = "!="
		}
		fmt.Fprintf(b, "if %s%s%s{%s=1}else{%s=0}\n", x, sign, y, dst, dst)
	case narrowInteger:
		// Convert after each operation, including temporaries which feed a
		// branch or another arithmetic operation before leaving the region.
		fmt.Fprintf(b, "%s=int64(%s(%s%s%s))\n", dst, types.Typ[op.aux>>8].Name(), x, token.Token(op.aux&0xff), y)
	case integerOp:
		op := token.Token(op.aux)
		switch op {
		case token.QUO, token.REM, token.SHL, token.SHR:
			fmt.Fprintf(b, "%s=e.Integer(%d,%s,%s)\n", dst, op, x, y)
		case token.LSS, token.GTR, token.LEQ, token.GEQ:
			fmt.Fprintf(b, "if %s%s%s{%s=1}else{%s=0}\n", x, op, y, dst, dst)
		default:
			fmt.Fprintf(b, "%s=%s%s%s\n", dst, x, op, y)
		}
	case sliceAddress:
		fmt.Fprintf(b, "%s=e.Index(%s,%s,%d)\n", dst, x, y, op.aux)
	case sliceLength:
		fmt.Fprintf(b, "%s=e.Len(%s)\n", dst, x)
	case negate:
		fmt.Fprintf(b, "if %s==0{%s=1}else{%s=0}\n", x, dst, dst)
	default:
		panic("unexpected register opcode")
	}
}
