// Translates src/validators/shared/lookup_tree.rs: which fields want which
// keys of a JSON object, so that one walk over the members of the object finds
// the input of every field.

package pydantic

import (
	"cmp"
	"maps"
	"slices"
	"strconv"

	"github.com/i2y/orochi/internal/pydantic/jiter"
)

// lookupTree is LookupTree, with the simplest of three forms that the fields
// allow. Exactly one of its fields is set.
type lookupTree struct {
	// noAliases is NoAliases: no field has an alias. It gives the index of the
	// field with that name.
	noAliases map[string]int
	// flat is Flat: some fields have aliases, but no alias is a path. The best
	// match for a field can be chosen as the keys are seen.
	flat map[string][]lookupFieldInfo
	// nested is Nested: some aliases are paths. All matches are kept until the
	// end, because a later member with the same key can replace the parent of
	// the preferred match.
	nested *nestedLookup
}

// lookupFieldInfo is LookupFieldInfo with its LookupFieldPriority: one path of
// a field.
type lookupFieldInfo struct {
	fieldIndex int
	// lookupType is the kind of lookup that the path is for: lookupBoth is the
	// name of a field without an alias.
	lookupType lookupType
	// alias is the index of the path in the aliases of the field, 0 for a
	// name. A lower one has the higher priority.
	alias int
}

// lookupFieldByName is LookupFieldInfo::by_name.
func lookupFieldByName(fieldIndex int) lookupFieldInfo {
	return lookupFieldInfo{fieldIndex: fieldIndex, lookupType: lookupBoth}
}

// matchesLookup is matches_lookup.
func (i lookupFieldInfo) matchesLookup(t lookupType) bool { return i.lookupType.matches(t) }

// aliasIndex is alias_index: false for the name of the field.
func (i lookupFieldInfo) aliasIndex() (int, bool) { return i.alias, i.lookupType == lookupAlias }

// pathIn returns the path of c, the paths of the field, that i is.
func (i lookupFieldInfo) pathIn(c *lookupPathCollection) *lookupPath {
	if i.lookupType == lookupAlias {
		return &c.paths[i.alias]
	}
	return c.byName()
}

// isHigherPriorityThan is is_higher_priority_than.
func (i lookupFieldInfo) isHigherPriorityThan(other lookupFieldInfo) bool {
	switch {
	case i.lookupType == lookupName:
		return false
	case other.lookupType == lookupName:
		return true
	}
	return i.alias < other.alias
}

// isMaximumPriorityFor is is_maximum_priority_for_lookup_type.
func (i lookupFieldInfo) isMaximumPriorityFor(t lookupType) bool {
	switch i.lookupType {
	case lookupBoth:
		return true
	case lookupName:
		return t == lookupName
	}
	return t != lookupName && i.alias == 0
}

// lookupFieldInput is Option<(LookupFieldInfo, &JsonValue)>: the input of a
// field so far; a nil value is None.
type lookupFieldInput struct {
	info  lookupFieldInfo
	value *jiter.Value
}

// offerFieldInput is offer_field_input: it makes value the input of the field
// of info, unless info is not for the lookup t or the field has an input of a
// higher priority. It reports whether it did.
func offerFieldInput(inputs []lookupFieldInput, info lookupFieldInfo, value *jiter.Value, t lookupType) bool {
	if !info.matchesLookup(t) {
		return false
	}
	in := &inputs[info.fieldIndex]
	if in.value != nil && in.info.isHigherPriorityThan(info) {
		return false
	}
	*in = lookupFieldInput{info, value}
	return true
}

// newLookupTree is LookupTree::from_fields: collections are the paths of the
// fields, in their order.
func newLookupTree(collections []*lookupPathCollection) *lookupTree {
	aliases, paths := false, false
	for _, c := range collections {
		for i := range c.byAlias() {
			aliases = true
			paths = paths || len(c.paths[i].rest) != 0
		}
	}
	switch {
	case !aliases:
		t := &lookupTree{noAliases: make(map[string]int, len(collections))}
		for i, c := range collections {
			t.noAliases[c.byName().firstKey()] = i
		}
		return t
	case !paths:
		t := &lookupTree{flat: make(map[string][]lookupFieldInfo, len(collections))}
		forEachPath(collections, func(p *lookupPath, info lookupFieldInfo) {
			t.flat[p.firstKey()] = append(t.flat[p.firstKey()], info)
		})
		return t
	}
	root := &nestedLookupNode{}
	forEachPath(collections, func(p *lookupPath, info lookupFieldInfo) {
		node := root.child(&p.first)
		for i := range p.rest {
			node = node.child(&p.rest[i])
		}
		node.infos = append(node.infos, info)
	})
	n := &nestedLookup{members: root.members}
	for _, node := range root.order {
		node.build(n)
	}
	return &lookupTree{nested: n}
}

// forEachPath is for_each_path.
func forEachPath(collections []*lookupPathCollection, f func(p *lookupPath, info lookupFieldInfo)) {
	for index, c := range collections {
		info := lookupFieldInfo{fieldIndex: index, lookupType: lookupName}
		if len(c.byAlias()) == 0 {
			info.lookupType = lookupBoth
		}
		f(c.byName(), info)
		for alias := range c.byAlias() {
			f(&c.paths[alias], lookupFieldInfo{fieldIndex: index, lookupType: lookupAlias, alias: alias})
		}
	}
}

// nestedLookup is NestedLookup.
type nestedLookup struct {
	members map[string]*nestedLookupNode
	// paths are the paths of all nodes, in the order of the nodes: depth
	// first, so that those of a node and of what is below it lie together.
	paths []lookupFieldInfo
	// branches is the number of nodes that have nodes below them.
	branches int
}

// nestedLookupNode is NestedLookupNode, and LookupNodeBuilder while the tree
// grows.
type nestedLookupNode struct {
	infos   []lookupFieldInfo           // of LookupNodeBuilder
	order   []*nestedLookupNode         // of LookupNodeBuilder
	byIndex map[int64]*nestedLookupNode // of LookupNodeBuilder

	// The paths that end here are paths[fields:fieldsEnd] of the nestedLookup,
	// those that end below paths[fieldsEnd:subtreeEnd].
	fields, fieldsEnd, subtreeEnd int
	// branch and branchEnd are the numbers of this node, if it has nodes below
	// it, and of those of them that have some; equal for a leaf.
	branch, branchEnd int

	members map[string]*nestedLookupNode
	items   []nestedLookupItem
}

type nestedLookupItem struct {
	index int64 // below zero from the end
	node  *nestedLookupNode
}

// child returns the node below n for item, which it makes at the first use.
func (n *nestedLookupNode) child(item *pathItem) *nestedLookupNode {
	if item.kind == pathStr {
		if node := n.members[item.text]; node != nil {
			return node
		}
		node := &nestedLookupNode{}
		if n.members == nil {
			n.members = map[string]*nestedLookupNode{}
		}
		n.members[item.text] = node
		n.order = append(n.order, node)
		return node
	}
	// As in the crate, an index of 2**63 or more wraps to one from the end.
	index := int64(item.n)
	if item.kind == pathNeg {
		index = -index
	}
	if node := n.byIndex[index]; node != nil {
		return node
	}
	node := &nestedLookupNode{}
	if n.byIndex == nil {
		n.byIndex = map[int64]*nestedLookupNode{}
	}
	n.byIndex[index] = node
	n.items = append(n.items, nestedLookupItem{index, node})
	n.order = append(n.order, node)
	return node
}

// build is LookupNodeBuilder::build: it numbers the paths and the nodes.
func (n *nestedLookupNode) build(l *nestedLookup) {
	n.branch = l.branches
	if len(n.order) != 0 {
		l.branches++
	}
	n.fields = len(l.paths)
	l.paths = append(l.paths, n.infos...)
	n.fieldsEnd = len(l.paths)
	for _, node := range n.order {
		node.build(l)
	}
	n.subtreeEnd = len(l.paths)
	n.branchEnd = l.branches
	n.infos, n.order, n.byIndex = nil, nil, nil
}

// nestedFrame is NestedFrame: a node with the value found at its place, and
// how far the walk over the parts of the value is.
type nestedFrame struct {
	node    *nestedLookupNode
	members []jiter.Member // the members that are left
	items   []jiter.Value  // the whole array
	next    int            // the next one of node.items
}

// collectJSON is collect_json: it finds the inputs of the fields in the
// members of an object. It calls recordExtra, if that is not nil, for every
// member.
func (l *nestedLookup) collectJSON(members []jiter.Member, t lookupType, inputs []lookupFieldInput,
	recordExtra func(key string, value *jiter.Value)) {
	candidates := make([]*jiter.Value, len(l.paths))
	visited := make([]uint64, (l.branches+63)/64)
	var stackBuf [4]nestedFrame
	stack := stackBuf[:0]
	for i := range members {
		m := &members[i]
		if recordExtra != nil {
			recordExtra(m.Key, &m.Value)
		}
		node := l.members[m.Key]
		if node == nil {
			continue
		}
		stack = append(stack, node.enter(&m.Value, candidates, visited))
		for len(stack) != 0 {
			node, value := stack[len(stack)-1].step()
			if node != nil {
				stack = append(stack, node.enter(value, candidates, visited))
			} else {
				stack = stack[:len(stack)-1]
			}
		}
	}
	for i, value := range candidates {
		if value != nil {
			offerFieldInput(inputs, l.paths[i], value, t)
		}
	}
}

// step returns the next part of the value of f that a node waits for, or nil
// at the end.
func (f *nestedFrame) step() (*nestedLookupNode, *jiter.Value) {
	for len(f.members) != 0 {
		m := &f.members[0]
		f.members = f.members[1:]
		if node := f.node.members[m.Key]; node != nil {
			return node, &m.Value
		}
	}
	for len(f.items) != 0 && f.next < len(f.node.items) {
		item := &f.node.items[f.next]
		f.next++
		index := item.index
		if index < 0 {
			index += int64(len(f.items))
		}
		if index >= 0 && index < int64(len(f.items)) {
			return item.node, &f.items[index]
		}
	}
	return nil, nil
}

// enter is enter: value is what the object has at the place of n.
func (n *nestedLookupNode) enter(value *jiter.Value, candidates []*jiter.Value, visited []uint64) nestedFrame {
	if n.branch != n.branchEnd {
		if visited[n.branch/64]&(1<<(n.branch%64)) != 0 {
			// The value replaces an earlier one, and with it all that was
			// found in that, also when nothing is found in the new one.
			clear(candidates[n.fields:n.subtreeEnd])
			for i := n.branch; i < n.branchEnd; i++ {
				visited[i/64] &^= 1 << (i % 64)
			}
		}
		visited[n.branch/64] |= 1 << (n.branch % 64)
	}
	for i := n.fields; i < n.fieldsEnd; i++ {
		candidates[i] = value
	}
	f := nestedFrame{node: n}
	switch value.Kind() {
	case jiter.Object:
		if len(n.members) != 0 {
			f.members = value.Object()
		}
	case jiter.Array:
		if len(n.items) != 0 {
			f.items = value.Array()
		}
	}
	return f
}

/* ----- repr */

// debugNode shows the keys in their order; that of the crate's maps is a
// different one in every run.
func (t *lookupTree) debugNode() any {
	switch {
	case t.noAliases != nil:
		return debugTuple{"NoAliases", []any{debugPathKeys(t.noAliases)}}
	case t.flat != nil:
		inner := make(map[string]debugList, len(t.flat))
		for key, infos := range t.flat {
			inner[key] = debugFieldInfos(infos)
		}
		return debugTuple{"Flat", []any{debugStruct{"FlatLookup", []debugField{{"inner", debugPathKeys(inner)}}}}}
	}
	return debugTuple{"Nested", []any{debugStruct{"NestedLookup", []debugField{
		{"inner", debugPathKeys(t.nested.members)}, {"paths", debugFieldInfos(t.nested.paths)}, {"branch_count", t.nested.branches},
	}}}}
}

// debugPathKeys is a map with the keys PathItemString.
func debugPathKeys[T any](m map[string]T) debugEntries {
	entries := make(debugEntries, 0, len(m))
	for _, key := range slices.Sorted(maps.Keys(m)) {
		entries = append(entries, debugEntry{debugTuple{"PathItemString", []any{key}}, m[key]})
	}
	return entries
}

func debugFieldInfos(infos []lookupFieldInfo) debugList {
	list := make(debugList, 0, len(infos))
	for _, i := range infos {
		list = append(list, debugStruct{"LookupFieldInfo", []debugField{
			{"field_index", i.fieldIndex},
			{"lookup_priority", debugStruct{"LookupFieldPriority", []debugField{{"lookup_type", i.lookupType}, {"alias_index", i.alias}}}},
		}})
	}
	return list
}

func (t lookupType) debugNode() any {
	switch t {
	case lookupName:
		return debugRaw("Name")
	case lookupAlias:
		return debugRaw("Alias")
	}
	return debugRaw("Both")
}

func (n *nestedLookupNode) debugNode() any {
	items := slices.Clone(n.items)
	slices.SortFunc(items, func(a, b nestedLookupItem) int { return cmp.Compare(a.index, b.index) })
	list := make(debugEntries, 0, len(items))
	for _, item := range items {
		list = append(list, debugEntry{item.index, item.node})
	}
	return debugStruct{"NestedLookupNode", []debugField{
		{"fields", debugRange(n.fields, n.fieldsEnd)}, {"subtree_end", n.subtreeEnd}, {"branches", debugRange(n.branch, n.branchEnd)},
		{"map", debugPathKeys(n.members)}, {"list", list},
	}}
}

// debugRange is a Range.
func debugRange(from, to int) debugRaw {
	return debugRaw(strconv.Itoa(from) + ".." + strconv.Itoa(to))
}
