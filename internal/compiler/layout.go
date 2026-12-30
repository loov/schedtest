package compiler

import (
	"cmp"
	"go/types"
	"maps"
	"runtime"
	"slices"
)

type fields map[string]types.Type

var hostSizes = types.SizesFor("gc", runtime.GOARCH)
var wordAlign = hostSizes.Alignof(types.Typ[types.Int])

// Go cannot hash implicit padding. Group fields by alignment, then
// name any trailing bytes so a copied snapshot can use one memory
// hash. Pad the array of actors once instead of rounding every small
// actor up to a word.
func (c *compiler) fields(fields fields, align int64) int64 {
	sizes := hostSizes
	names := slices.SortedFunc(maps.Keys(fields), func(a, b string) int {
		return cmp.Or(cmp.Compare(sizes.Alignof(fields[b]), sizes.Alignof(fields[a])), cmp.Compare(a, b))
	})
	var n int64
	for _, name := range names {
		t := fields[name]
		c.line("%s %s", name, t)
		n += sizes.Sizeof(t)
		align = max(align, sizes.Alignof(t))
	}
	return c.pad(n, align)
}

func (c *compiler) pad(n, align int64) int64 {
	if pad := -n & (align - 1); pad > 0 {
		c.line("pad [%d]byte", pad)
		n += pad
	}
	return n
}

// On amd64 a 24-byte snapshot takes two overlapping 16-byte stores.
// A step immediately reads the copy, which can stall on that overlap.
// Avoid a partial last store for these small copies and for recursive
// stacks, where calls repeatedly read the just-copied stack.
func (c *compiler) copyAlign(size int64) int64 {
	if runtime.GOARCH == "amd64" && size > 16 && (size <= 24 || c.levels == nil) && len(c.channels)+len(c.ops) == 0 {
		return 16
	}
	return wordAlign
}

func (c *compiler) actorFields(fields fields) int64 {
	pc := word(c.lastPC + 2 + len(c.faults))
	c.line("type %sPC = %s", c.name, pc)
	fields["pc"] = pc
	if c.clock {
		fields["wake"] = types.Typ[types.Int64]
	}
	if c.maxNames > 0 {
		fields["names"] = types.NewArray(types.Typ[types.String], int64(c.maxNames))
	}
	if len(c.dynamic) > 0 {
		fields["choices"] = types.Typ[types.Int]
	}
	for _, v := range c.locals {
		if p := c.views.pool; p != nil && p.local == v {
			continue
		}
		fields[v.field] = c.storageType(v)
		if v.stacked {
			fields[v.field] = types.NewArray(fields[v.field], int64(c.depth+1))
		}
	}
	if c.textPayload {
		fields["text"] = types.Typ[types.String]
	}
	if c.payload {
		fields["payload"] = types.Typ[types.Uint64]
	}
	if c.levels == nil {
		fields["depth"] = word(c.depth)
		fields["callers"] = types.NewArray(word(c.lastPC), int64(c.depth))
	}
	c.pending(fields, pc)
	c.frame = fields
	c.line("type %s struct{", c.name)
	size := c.fields(fields, 1)
	c.line("}")
	return size
}
