package typed

import (
	"cmp"
	"go/types"
	"maps"
	"runtime"
	"slices"
)

type fields map[string]types.Type

// Go cannot hash implicit padding. Group fields by alignment, then
// name any trailing bytes so a copied snapshot can use one memory
// hash. Padding is never written. Each part ends at a word boundary.
func (c *compiler) fields(fields fields) {
	sizes := types.SizesFor("gc", runtime.GOARCH)
	names := slices.SortedFunc(maps.Keys(fields), func(a, b string) int {
		return cmp.Or(cmp.Compare(sizes.Alignof(fields[b]), sizes.Alignof(fields[a])), cmp.Compare(a, b))
	})
	var n int64
	for _, name := range names {
		t := fields[name]
		c.line("%s %s", name, t)
		n += sizes.Sizeof(t)
	}
	word := sizes.Alignof(types.Typ[types.Int])
	if pad := -n & (word - 1); pad > 0 {
		c.line("pad [%d]byte", pad)
	}
}

func (c *compiler) actorFields(fields fields) {
	pc := word(len(c.pc) + 2 + len(c.faults))
	c.line("type %sPC = %s", c.name, pc)
	fields["pc"] = pc
	if len(c.dynamic) > 0 {
		fields["choices"] = types.Typ[types.Int]
	}
	for _, v := range c.locals {
		fields[v.field] = v.typ.Underlying()
	}
	if c.textPayload {
		fields["text"] = types.Typ[types.String]
	}
	if c.payload {
		fields["payload"] = types.Typ[types.Uint64]
	}
	if c.levels == nil {
		fields["depth"] = word(c.depth)
		fields["callers"] = types.NewArray(word(len(c.pc)), int64(c.depth))
	}
	c.pending(fields, pc)
	if c.lanes != nil {
		c.lanes.fields = fields
	}
	c.line("type %s struct{", c.name)
	c.fields(fields)
	c.line("}")
}
