package compiler

import "testing"

// TestNativeJSONReach compares the methods that the rewrite expects
// encoding/json to call with the ones that the installed version does call.
func TestNativeJSONReach(t *testing.T) {
	const (
		item  = "type Item struct{ N int }\nfunc (x *Item) MarshalJSON() ([]byte, error) " + lockedBody + "return []byte(`1`), nil }\nfunc (x *Item) UnmarshalJSON([]byte) error " + lockedBody + "return nil }\n"
		val   = "type Val struct{ N int }\nfunc (x Val) MarshalJSON() ([]byte, error) " + lockedBody + "return []byte(`1`), nil }\n"
		text  = "type Text struct{ N int }\nfunc (x *Text) MarshalText() ([]byte, error) " + lockedBody + "return []byte(`1`), nil }\nfunc (x *Text) UnmarshalText([]byte) error " + lockedBody + "return nil }\n"
		key   = "type Key struct{ N int }\nfunc (x Key) MarshalText() ([]byte, error) " + lockedBody + "return []byte(`1`), nil }\nfunc (x Key) MarshalJSON() ([]byte, error) { return []byte(`1`), nil }\n"
		name  = "type Name string\nfunc (x Name) MarshalText() ([]byte, error) " + lockedBody + "return []byte(`1`), nil }\nfunc (x *Name) UnmarshalText([]byte) error " + lockedBody + "return nil }\n"
		quiet = "type Quiet struct{ I *Item }\nfunc (x *Quiet) MarshalJSON() ([]byte, error) { return []byte(`1`), nil }\nfunc (x *Quiet) UnmarshalJSON([]byte) error { return nil }\n"
		zero  = "type Zero struct{ N int }\nfunc (x *Zero) IsZero() bool " + lockedBody + "return false }\n"
	)
	checkReach(t, `"encoding/json"`, []reachRow{
		{name: "pointer", decl: item, setup: "v := new(Item)", body: "json.Marshal(v)"},
		{name: "value", decl: item, setup: "var v Item", body: "json.Marshal(v)"},
		{name: "value receiver", decl: val, setup: "var v Val", body: "json.Marshal(v)"},
		{name: "pointer to a value receiver", decl: val, setup: "v := new(Val)", body: "json.Marshal(v)"},
		{name: "slice", decl: item, setup: "v := make([]Item, 1)", body: "json.Marshal(v)"},
		{name: "array", decl: item, setup: "var v [1]Item", body: "json.Marshal(v)"},
		{name: "pointer to array", decl: item, setup: "v := new([1]Item)", body: "json.Marshal(v)"},
		{name: "array in a slice", decl: item, setup: "v := make([][1]Item, 1)", body: "json.Marshal(v)"},
		{name: "map value", decl: item, setup: "v := map[string]Item{`a`: {}}", body: "json.Marshal(v)"},
		{name: "map value pointer", decl: item, setup: "v := map[string]*Item{`a`: {}}", body: "json.Marshal(v)"},
		{name: "map value receiver", decl: val, setup: "v := map[string]Val{`a`: {}}", body: "json.Marshal(v)"},
		{name: "map value slice", decl: item, setup: "v := map[string][]Item{`a`: {{}}}", body: "json.Marshal(v)"},
		{name: "field", decl: item + "type Outer struct{ Inner Item }\n", setup: "v := new(Outer)", body: "json.Marshal(v)"},
		{name: "field of a value", decl: item + "type Outer struct{ Inner Item }\n", setup: "var v Outer", body: "json.Marshal(v)"},
		{name: "pointer field of a value", decl: item + "type Outer struct{ Inner *Item }\n", setup: "v := Outer{new(Item)}", body: "json.Marshal(v)"},
		{name: "unexported field", decl: item + "type Outer struct{ inner *Item }\n", setup: "v := &Outer{new(Item)}", body: "json.Marshal(v)"},
		{name: "ignored field", decl: item + "type Outer struct{ Inner *Item `json:\"-\"` }\n", setup: "v := &Outer{new(Item)}", body: "json.Marshal(v)"},
		{name: "field named dash", decl: item + "type Outer struct{ Inner *Item `json:\"-,\"` }\n", setup: "v := &Outer{new(Item)}", body: "json.Marshal(v)"},
		{name: "deep pointers", decl: item + "type Outer struct{ Inner ***Item }\n", setup: "p := new(Item); q := &p; v := &Outer{&q}", body: "json.Marshal(&v)"},
		{name: "named pointer", decl: item + "type P *Item\n", setup: "v := P(new(Item))", body: "json.Marshal(v)"},
		{name: "alias", decl: item + "type A = []Item\n", setup: "v := make(A, 1)", body: "json.Marshal(v)"},
		{name: "unexported embedded", decl: item + "type inner struct{ I Item }\ntype Outer struct{ inner }\n", setup: "v := new(Outer)", body: "json.Marshal(v)"},
		{name: "unexported embedded of a value", decl: item + "type inner struct{ I Item }\ntype Outer struct{ inner }\n", setup: "var v Outer", body: "json.Marshal(v)"},
		{name: "unexported embedded pointer", decl: item + "type inner struct{ I Item }\ntype Outer struct{ *inner }\n", setup: "v := Outer{new(inner)}", body: "json.Marshal(v)"},
		{name: "unexported embedded slice", decl: item + "type inner []Item\ntype Outer struct{ inner }\n", setup: "v := &Outer{make(inner, 1)}", body: "json.Marshal(v)"},
		{name: "embedded in a type with a quiet method", decl: item + "type Outer struct{ Item }\nfunc (*Outer) MarshalJSON() ([]byte, error) { return []byte(`1`), nil }\n", setup: "v := new(Outer)", body: "json.Marshal(v)"},
		{name: "promoted", decl: item + "type Outer struct{ Item }\n", setup: "v := new(Outer)", body: "json.Marshal(v)"},
		{name: "embedded recursion", decl: item + "type Outer struct{ *Outer; I Item }\n", setup: "v := new(Outer)", body: "json.Marshal(v)"},
		{name: "recursive", decl: item + "type Node struct{ Next *Node; All []Node; I Item }\n", setup: "v := &Node{Next: new(Node)}", body: "json.Marshal(v)"},
		{name: "recursive without methods", decl: item + "type Node struct{ Next *Node; All []Node }\n", setup: "v := &Node{Next: new(Node)}", body: "json.Marshal(v)"},
		{name: "generic", decl: item + "type Cell[T any] struct{ V T; Next *Cell[T] }\n", setup: "v := new(Cell[Item])", body: "json.Marshal(v)"},
		{name: "generic function", decl: item + "func enc[T any](v T) { json.Marshal(v) }\n", setup: "v := make([]Item, 1)", body: "enc(v)"},
		{name: "interface", decl: item, setup: "v := any(new(Item))", body: "json.Marshal(v)"},
		{name: "interface element", decl: item, setup: "v := []any{new(Item)}", body: "json.Marshal(v)"},
		{name: "field behind a small interface", decl: item + "type shape interface{ Area() int }\ntype Sq struct{ I Item }\nfunc (*Sq) Area() int { return 1 }\n", setup: "var v shape = new(Sq)", body: "json.Marshal(v)"},
		{name: "small interface over other types", decl: item + "type shape interface{ Area() int }\ntype Sq struct{ N int }\nfunc (*Sq) Area() int { return 1 }\n", setup: "var v shape = new(Sq)", body: "json.Marshal(v)"},
		{name: "text", decl: text, setup: "v := make([]Text, 1)", body: "json.Marshal(v)"},
		{name: "text key", decl: key, setup: "v := map[Key]int{{}: 1}", body: "json.Marshal(v)"},
		{name: "key with a pointer receiver", decl: text, setup: "v := map[Text]int{{}: 1}", body: "json.Marshal(v)"},
		{name: "pointer key", decl: text, setup: "v := map[*Text]int{{}: 1}", body: "json.Marshal(v)"},
		{name: "text of a string key", decl: name, setup: "v := map[Name]int{`a`: 1}", body: "json.Marshal(v)"},
		{name: "text of a string", decl: name, setup: "v := Name(`a`)", body: "json.Marshal(v)"},
		{name: "json method of a key", decl: val, setup: "v := map[Val]int{{}: 1}", body: "json.Marshal(v)"},
		{name: "behind a quiet method", decl: item + quiet, setup: "v := &Quiet{new(Item)}", body: "json.Marshal(v)"},
		{name: "behind a quiet method out of reach", decl: item + quiet, setup: "v := Quiet{new(Item)}", body: "json.Marshal(v)"},
		{name: "json before text", decl: "type Both struct{}\nfunc (Both) MarshalJSON() ([]byte, error) { return []byte(`1`), nil }\nfunc (Both) MarshalText() ([]byte, error) " + lockedBody + "return nil, nil }\n", setup: "var v Both", body: "json.Marshal(v)"},
		{name: "embed option", decl: val + "type Outer struct{ V Val `json:\",embed\"` }\n", setup: "var v Outer", body: "json.Marshal(v)", may: true},
		{name: "unknown embed option", decl: val + "type Outer struct{ V Val `json:\",noembed\"` }\n", setup: "var v Outer", body: "json.Marshal(v)"},
		{name: "embed option through pointer", decl: item + "type Outer struct{ I *Item `json:\",noembed,other\"` }\n", setup: "v := &Outer{new(Item)}", body: "json.Marshal(v)"},
		{name: "decode with unknown embed option", decl: item + "type Outer struct{ I Item `json:\",noembed\"` }\n", setup: "v := new(Outer)", body: "json.Unmarshal([]byte(`{\"I\":{}}`), v)"},
		{name: "unknown omitzero option", decl: zero + "type Outer struct{ Z Zero `json:\",noomitzero\"` }\n", setup: "var v Outer", body: "json.Marshal(v)"},
		{name: "different result", decl: "type Z struct{}\nfunc (Z) IsZero() int " + lockedBody + "return 0 }\ntype Outer struct{ Z Z `json:\",omitzero\"` }\n", setup: "var v Outer", body: "json.Marshal(v)"},
		{name: "named result type", decl: "type Flag bool\ntype Z struct{}\nfunc (*Z) IsZero() Flag " + lockedBody + "return false }\ntype Outer struct{ Z Z `json:\",omitzero\"` }\n", setup: "var v Outer", body: "json.Marshal(v)"},
		{name: "alias result type", decl: "type Flag = bool\ntype Z struct{}\nfunc (Z) IsZero() Flag " + lockedBody + "return false }\ntype Outer struct{ Z Z `json:\",omitempty,omitzero\"` }\n", setup: "var v Outer", body: "json.Marshal(v)"},
		{name: "omitzero", decl: zero + "type Outer struct{ Z Zero `json:\"z,omitzero\"` }\n", setup: "v := new(Outer)", body: "json.Marshal(v)"},
		{name: "omitzero of a value", decl: zero + "type Outer struct{ Z Zero `json:\",omitzero\"` }\n", setup: "var v Outer", body: "json.Marshal(v)"},
		{name: "omitzero pointer", decl: zero + "type Outer struct{ Z *Zero `json:\",omitzero\"` }\n", setup: "v := Outer{new(Zero)}", body: "json.Marshal(v)"},
		{name: "omitzero interface", decl: zero + "type Outer struct{ Z interface{ IsZero() bool } `json:\",omitzero\"` }\n", setup: "v := Outer{new(Zero)}", body: "json.Marshal(v)"},
		{name: "IsZero without omitzero", decl: zero + "type Outer struct{ Z *Zero `json:\",omitempty\"` }\n", setup: "v := Outer{new(Zero)}", body: "json.Marshal(v)"},
		{name: "MarshalIndent", decl: item, setup: "v := make([]Item, 1)", body: "json.MarshalIndent(v, ``, ``)"},
		{name: "Encoder", decl: item, setup: "v := make([]Item, 1); e := json.NewEncoder(io.Discard)", body: "e.Encode(v)"},
		{name: "Encoder of a value", decl: item, setup: "var v Item; e := json.NewEncoder(io.Discard)", body: "e.Encode(v)"},
		{name: "saved Marshal", decl: item, setup: "v := make([]Item, 1); f := json.Marshal", body: "f(v)"},
		{name: "saved Encode", decl: item, setup: "v := make([]Item, 1); f := json.NewEncoder(io.Discard).Encode", body: "f(v)"},
		{name: "helper", decl: item + "func enc(v any) { json.Marshal(v) }\n", setup: "v := make([]Item, 1)", body: "enc(v)"},
		{name: "closure", decl: item, setup: "v := make([]Item, 1)", body: "func() { json.Marshal(v) }()"},
		{name: "loop", decl: item, setup: "v := make([]Item, 1)", body: "for range 2 { json.Marshal(v) }"},
		{name: "marshal does not unmarshal", decl: "type In struct{}\nfunc (*In) UnmarshalJSON([]byte) error " + lockedBody + "return nil }\n", setup: "v := new(In)", body: "json.Marshal(v)"},

		{name: "unmarshal", decl: item, setup: "v := new(Item)", body: "json.Unmarshal([]byte(`{}`), v)"},
		{name: "unmarshal address", decl: item, setup: "var v Item", body: "json.Unmarshal([]byte(`{}`), &v)"},
		{name: "unmarshal value", decl: item, setup: "var v Item", body: "json.Unmarshal([]byte(`{}`), v)"},
		{name: "unmarshal field", decl: item + "type Outer struct{ Inner Item }\n", setup: "v := new(Outer)", body: "json.Unmarshal([]byte(`{\"Inner\":{}}`), v)"},
		{name: "unmarshal nil pointers", decl: item + "type Outer struct{ Inner **Item }\n", setup: "v := new(*Outer)", body: "json.Unmarshal([]byte(`{\"Inner\":{}}`), v)"},
		{name: "unmarshal elements", decl: item, setup: "v := new([]Item)", body: "json.Unmarshal([]byte(`[{}]`), v)"},
		{name: "unmarshal map", decl: item, setup: "var v map[string]Item", body: "json.Unmarshal([]byte(`{\"a\":{}}`), &v)"},
		{name: "unmarshal map value", decl: item, setup: "v := map[string]*Item{}", body: "json.Unmarshal([]byte(`{\"a\":{}}`), v)"},
		{name: "unmarshal key", decl: text, setup: "var v map[Text]int", body: "json.Unmarshal([]byte(`{\"a\":1}`), &v)"},
		{name: "unmarshal string key", decl: name, setup: "var v map[Name]int", body: "json.Unmarshal([]byte(`{\"a\":1}`), &v)"},
		{name: "unmarshal json key", decl: "type K string\nfunc (*K) UnmarshalJSON([]byte) error " + lockedBody + "return nil }\n", setup: "var v map[K]int", body: "json.Unmarshal([]byte(`{\"a\":1}`), &v)"},
		{name: "unmarshal text", decl: text, setup: "v := new([]Text)", body: "json.Unmarshal([]byte(`[\"a\"]`), v)"},
		{name: "unmarshal embedded", decl: item + "type inner struct{ I Item }\ntype Outer struct{ inner }\n", setup: "v := new(Outer)", body: "json.Unmarshal([]byte(`{\"I\":{}}`), v)"},
		{name: "unmarshal through an interface", decl: item, setup: "var v any = new(Item)", body: "json.Unmarshal([]byte(`{}`), &v)"},
		{name: "unmarshal behind a quiet method", decl: item + quiet, setup: "v := new(Quiet)", body: "json.Unmarshal([]byte(`{\"I\":{}}`), v)"},
		{name: "Decoder", decl: item, setup: "v := new([]Item); d := json.NewDecoder(strings.NewReader(`[{}]`))", body: "d.Decode(v)"},
		{name: "saved Unmarshal", decl: item, setup: "v := new([]Item); f := json.Unmarshal", body: "f([]byte(`[{}]`), v)"},
		{name: "unmarshal does not marshal", decl: val, setup: "v := new(Val)", body: "json.Unmarshal([]byte(`{}`), v)"},
		{name: "unmarshal without an address", decl: item, setup: "var v []Item", body: "json.Unmarshal([]byte(`[{}]`), v)"},

		// Only the version behind encoding/json/v2 asks about the error.
		{name: "error of a method", decl: "type Fault struct{}\nfunc (Fault) Error() string { return `` }\nfunc (Fault) Is(error) bool " + lockedBody + "return false }\ntype Bad struct{}\nfunc (Bad) MarshalJSON() ([]byte, error) { return nil, Fault{} }\nfunc (*Bad) UnmarshalJSON([]byte) error { return Fault{} }\n", setup: "var v Bad", body: "json.Marshal(v)", may: true},
		{name: "unmarshal error of a method", decl: "type Fault struct{}\nfunc (Fault) Error() string { return `` }\nfunc (Fault) Unwrap() error " + lockedBody + "return nil }\ntype Bad struct{}\nfunc (*Bad) UnmarshalJSON([]byte) error { return Fault{} }\n", setup: "v := new(Bad)", body: "json.Unmarshal([]byte(`1`), v)", may: true},
		{name: "error of another method", decl: "type Fault struct{}\nfunc (Fault) Error() string { return `` }\nfunc (Fault) Is(error) bool " + lockedBody + "return false }\n", setup: "v := []int{1}", body: "json.Marshal(v)"},
		{name: "error instead of a call", decl: item, setup: "var v *Item", body: "json.Marshal(v)", may: true},
	})
}
