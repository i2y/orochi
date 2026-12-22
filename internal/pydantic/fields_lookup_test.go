package pydantic

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/pydantic/jiter"
)

// TestLookupTree compares the two ways to find the inputs of the fields in a
// JSON object, which the crate says give the same: the walk with the lookup
// tree, and the lookup of each path.
func TestLookupTree(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	str := func() pathItem { return pathItem{kind: pathStr, text: string(rune('a' + r.IntN(4)))} }
	path := func(maxRest int) lookupPath {
		p := lookupPath{first: str()}
		for range r.IntN(maxRest + 1) {
			switch r.IntN(4) {
			case 0:
				p.rest = append(p.rest, pathItem{kind: pathPos, n: uint64(r.IntN(3))})
			case 1:
				p.rest = append(p.rest, pathItem{kind: pathNeg, n: uint64(1 + r.IntN(3))})
			default:
				p.rest = append(p.rest, str())
			}
		}
		return p
	}
	var writeJSON func(b *strings.Builder, depth int)
	writeObject := func(b *strings.Builder, depth int) {
		b.WriteByte('{')
		for i := range r.IntN(6) {
			if i != 0 {
				b.WriteByte(',')
			}
			b.WriteString(`"` + str().text + `":`)
			writeJSON(b, depth-1)
		}
		b.WriteByte('}')
	}
	writeJSON = func(b *strings.Builder, depth int) {
		switch kind := r.IntN(4); {
		case kind < 2 && depth > 0:
			writeObject(b, depth)
		case kind == 2 && depth > 0:
			b.WriteByte('[')
			for i := range r.IntN(4) {
				if i != 0 {
					b.WriteByte(',')
				}
				writeJSON(b, depth-1)
			}
			b.WriteByte(']')
		default:
			b.WriteByte(byte('0' + r.IntN(10)))
		}
	}

	forms := map[string]int{}
	found := 0
	for round := range 30000 {
		maxRest, maxAliases := round%3, round%4
		var collections []*lookupPathCollection
		for i := range 1 + r.IntN(4) {
			c := &lookupPathCollection{}
			for range r.IntN(maxAliases + 1) {
				c.paths = append(c.paths, path(maxRest))
			}
			// The names of the fields differ, as the keys of a dict do.
			c.paths = append(c.paths, lookupPath{first: pathItem{text: string(rune('a' + i))}})
			collections = append(collections, c)
		}
		var b strings.Builder
		writeObject(&b, 3)
		object, err := jiter.Parse([]byte(b.String()), jiter.Config{})
		if err != nil {
			t.Fatal(err)
		}
		tree := newLookupTree(collections)
		for _, lt := range []lookupType{lookupName, lookupAlias, lookupBoth} {
			inputs := make([]lookupFieldInput, len(collections))
			switch {
			case tree.noAliases != nil:
				forms["no aliases"]++
				for i := range object.Object() {
					m := &object.Object()[i]
					if index, ok := tree.noAliases[m.Key]; ok {
						inputs[index] = lookupFieldInput{lookupFieldByName(index), &m.Value}
					}
				}
			case tree.flat != nil:
				forms["flat"]++
				for i := range object.Object() {
					m := &object.Object()[i]
					for _, info := range tree.flat[m.Key] {
						offerFieldInput(inputs, info, &m.Value, lt)
					}
				}
			default:
				forms["nested"]++
				tree.nested.collectJSON(object.Object(), lt, inputs, nil)
			}
			for i, c := range collections {
				var want *jiter.Value
				var wantPath *lookupPath
				for j := range c.lookupPaths(lt) {
					p := &c.lookupPaths(lt)[j]
					if want = p.jsonGet(object.Object()); want != nil {
						wantPath = p
						break
					}
				}
				if want != nil {
					found++
				}
				if inputs[i].value != want || want != nil && inputs[i].info.pathIn(c) != wantPath {
					t.Fatalf("%s, field %d, lookup %d: the walk found %v, the path %v finds %v",
						b.String(), i, lt, inputs[i], wantPath, want)
				}
			}
		}
	}
	if len(forms) != 3 || found < 1000 {
		t.Errorf("the test does not reach everything: %v, %d found", forms, found)
	}
}

// TestLookupTreeRepr compares with the part "lookup" of the original's repr of
// model-fields, whose keys are put in order.
func TestLookupTreeRepr(t *testing.T) {
	name := func(s string) lookupPath { return lookupPath{first: pathItem{kind: pathStr, text: s}} }
	nested := func(index uint64, kind pathItemKind) lookupPath {
		p := name("b")
		p.rest = []pathItem{{kind: pathStr, text: "c"}, {kind: kind, n: index}}
		return p
	}
	for _, c := range []struct {
		paths []lookupPath
		want  string
	}{
		{[]lookupPath{name("a")}, `NoAliases({PathItemString("a"): 0})`},
		{[]lookupPath{name("b"), name("a")}, `Flat(FlatLookup { inner: {` +
			`PathItemString("a"): [LookupFieldInfo { field_index: 0, lookup_priority: LookupFieldPriority { lookup_type: Name, alias_index: 0 } }], ` +
			`PathItemString("b"): [LookupFieldInfo { field_index: 0, lookup_priority: LookupFieldPriority { lookup_type: Alias, alias_index: 0 } }]} })`},
		{[]lookupPath{nested(0, pathPos), name("a")}, `Nested(NestedLookup { inner: {` +
			`PathItemString("a"): NestedLookupNode { fields: 0..1, subtree_end: 1, branches: 0..0, map: {}, list: {} }, ` +
			`PathItemString("b"): NestedLookupNode { fields: 1..1, subtree_end: 2, branches: 0..2, map: {` +
			`PathItemString("c"): NestedLookupNode { fields: 1..1, subtree_end: 2, branches: 1..2, map: {}, list: {` +
			`0: NestedLookupNode { fields: 1..2, subtree_end: 2, branches: 2..2, map: {}, list: {} }} }}, list: {} }}, paths: [` +
			`LookupFieldInfo { field_index: 0, lookup_priority: LookupFieldPriority { lookup_type: Name, alias_index: 0 } }, ` +
			`LookupFieldInfo { field_index: 0, lookup_priority: LookupFieldPriority { lookup_type: Alias, alias_index: 0 } }], branch_count: 2 })`},
	} {
		if got := debugText(newLookupTree([]*lookupPathCollection{{paths: c.paths}}), false); got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
}
