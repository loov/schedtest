package schedtest

import (
	"bytes"
	"fmt"
	"go/format"
	"go/token"
	"slices"
	"strconv"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// GenerateBlocks emits test-only straight-line code for reachable scenarios.
// Calls, branches and suspension points stay in the shared interpreter.
func GenerateBlocks(dir string, paths []string) (code []byte, count int, err error) {
	defer func() {
		if e := recover(); e != nil {
			err = fmt.Errorf("compiling blocks: %v", e)
		}
	}()
	meta, err := gosource.List(dir)
	if err != nil {
		return nil, 0, err
	}
	pkg, err := loadPackage(meta, paths)
	if err != nil {
		return nil, 0, err
	}
	blocks := map[string][]instruction{}
	p := &program{funcs: map[*ssa.Function]*function{}, strings: map[string]int64{}}
	var inspect func(*ssa.Function)
	inspect = func(fn *ssa.Function) {
		for _, child := range fn.AnonFuncs {
			inspect(child)
		}
		if len(fn.Params) == 0 || fn.Params[0].Type().String() != "*github.com/loov/schedtest.Scenario" {
			return
		}
		a, err := analyze(fn, ModelConfig{})
		if err != nil {
			return
		} // The selected test reports preflight errors.
		for _, target := range a.functions {
			p.function(target).blocks(func(_ int, key string, ops []instruction) { blocks[key] = ops })
		}
	}
	for _, member := range pkg.Members {
		if fn, ok := member.(*ssa.Function); ok {
			inspect(fn)
		}
	}
	if len(blocks) == 0 {
		return nil, 0, nil
	}
	var keys []string
	for key := range blocks {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	var b bytes.Buffer
	fmt.Fprintf(&b, "package %s\n", pkg.Pkg.Name())
	prefix := ""
	if pkg.Pkg.Path() != "github.com/loov/schedtest" {
		b.WriteString("import \"github.com/loov/schedtest\"\n")
		prefix = "schedtest."
	}
	b.WriteString("func init(){\n")
	for _, key := range keys {
		fmt.Fprintf(&b, "%sRegisterBlock(%q,func(e *%sExecutor,pc *int,r,k []int64){\n", prefix, key, prefix)
		for _, op := range blocks[key] {
			writeOp(&b, op)
		}
		b.WriteString("})\n")
	}
	b.WriteString("}\n")
	code, err = format.Source(b.Bytes())
	return code, len(keys), err
}

func operand(i int32) string {
	if i < 0 {
		return "k[" + strconv.Itoa(int(^i)) + "]"
	}
	return "r[" + strconv.Itoa(int(i)) + "]"
}

func writeOp(b *bytes.Buffer, op instruction) {
	dst, x, y := operand(op.dst), operand(op.x), operand(op.y)
	switch op.kind {
	case address, fieldLoad:
		fmt.Fprintf(b, "if %s==0{panic(\"nil field address\")}\n%s=%s+%d\n", x, dst, x, op.y)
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
	case integerOp:
		op := token.Token(op.aux)
		if op == token.LSS || op == token.GTR || op == token.LEQ || op == token.GEQ {
			fmt.Fprintf(b, "if %s%s%s{%s=1}else{%s=0}\n", x, op, y, dst, dst)
		} else {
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
	b.WriteString("(*pc)++\n")
}
