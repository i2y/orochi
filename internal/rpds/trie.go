package rpds

import (
	"github.com/i2y/orochi/internal/pyo3"
	"github.com/i2y/orochi/internal/vm"
)

// trie is a HashTrieMap, a HashTrieSet or a view of a map. The values of h are
// the entries: for a map and its views the tuple of the key and the value, and
// for a set the item. So the key that a program gets is the one that it gave
// last, where h keeps the first of those that are equal.
type trie struct {
	vm.Object
	h *vm.PyHamtObject
}

func newTrie(ts *TS, k kind, h *vm.PyHamtObject) Value {
	if h == nil {
		return vm.NULL
	}
	return vm.ValueOf(&trie{Object: vm.Object{ObType: stateSlot.Get(ts).types[k]}, h: h})
}

func trieOf(v Value) *vm.PyHamtObject { return vm.ObjectOf[trie](v).h }

/* ----- entries: what an iterator gives for one */

func itself(entry Value) Value     { return entry }
func entryKey(entry Value) Value   { return vm.ObjectOf[vm.TupleObject](entry).ObItem[0] }
func entryValue(entry Value) Value { return vm.ObjectOf[vm.TupleObject](entry).ObItem[1] }

// entries returns a function that returns the next entry of h as pick gives
// it, and NULL at the end.
func entries(h *vm.PyHamtObject, pick func(entry Value) Value) func() Value {
	var it vm.PyHamtIter
	it.Init(h)
	return func() Value {
		v := it.Next()
		if v.IsNULL() {
			return vm.NULL
		}
		return pick(v)
	}
}

// itemsOf returns the entries of h in a slice.
func itemsOf(h *vm.PyHamtObject) []Value {
	items := make([]Value, 0, vm.PyHamt_Len(h))
	next := entries(h, itself)
	for v := next(); !v.IsNULL(); v = next() {
		items = append(items, v)
	}
	return items
}

func setPair(ts *TS, h *vm.PyHamtObject, key, value Value) *vm.PyHamtObject {
	return vm.PyHamt_Assoc(ts, h, key, vm.PyTuple_Pack(key, value))
}

/* ----- the iterators */

type trieIter struct {
	vm.Object
	it vm.PyHamtIter
}

func trieIterSlots(pick func(entry Value) Value) func(t *vm.TypeObject) {
	return func(t *vm.TypeObject) {
		t.TpIter = vm.PyObject_SelfIter
		t.TpIternext = func(_ *TS, self Value) Value {
			v := vm.ObjectOf[trieIter](self).it.Next()
			if v.IsNULL() {
				return vm.NULL
			}
			return pick(v)
		}
	}
}

// iterates sets TpIter to make an iterator of the class k, and len().
func iterates(t *vm.TypeObject, k kind) {
	t.TpIter = func(ts *TS, self Value) Value {
		it := &trieIter{Object: vm.Object{ObType: stateSlot.Get(ts).types[k]}}
		it.it.Init(trieOf(self))
		return vm.ValueOf(it)
	}
	t.OwnSlots().MpLength = func(_ *TS, self Value) int { return vm.PyHamt_Len(trieOf(self)) }
}

/* ----- HashTrieMap */

// merge returns h with the entries of src, a mapping or an iterable of pairs, or
// nil with an exception set.
func merge(ts *TS, h *vm.PyHamtObject, src Value) *vm.PyHamtObject {
	set := func(key, value Value) bool {
		h = setPair(ts, h, key, value)
		return h != nil
	}
	if is(ts, src, hashTrieMap) {
		if vm.PyHamt_Len(h) == 0 || h == trieOf(src) {
			return trieOf(src)
		}
		next := entries(trieOf(src), itself)
		for v := next(); !v.IsNULL(); v = next() {
			if vm.X_Py_CheckVisit(ts) {
				return nil
			}
			if h = vm.PyHamt_Assoc(ts, h, entryKey(v), v); h == nil {
				return nil
			}
		}
		return h
	}
	if vm.PyDict_CheckExact(src) {
		for _, item := range vm.PyDict_AppendItems(src, nil) {
			if vm.X_Py_CheckVisit(ts) || !set(item.Key, item.Value) {
				return nil
			}
		}
		return h
	}
	mapping := vm.PyObject_IsInstance(ts, src, stateSlot.Get(ts).mapping)
	if mapping < 0 {
		return nil
	}
	ok := each(ts, src, func(item Value) bool {
		if mapping > 0 {
			value := vm.PyObject_GetItem(ts, src, item)
			return !value.IsNULL() && set(item, value)
		}
		if !vm.PyTuple_Check(item) {
			notInstance(ts, item, "tuple")
			return false
		}
		pair := vm.ObjectOf[vm.TupleObject](item).ObItem
		if len(pair) != 2 {
			setError(ts, vm.PyExc_ValueError, "expected tuple of length 2, but got tuple of length %d", len(pair))
			return false
		}
		return set(pair[0], pair[1])
	})
	if !ok {
		return nil
	}
	return h
}

func mapNew(ts *TS, _ *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
	if n := len(args.ObItem); n > 1 {
		return setError(ts, vm.PyExc_TypeError, "HashTrieMap.__new__() takes from 0 to 1 positional arguments but %d were given", n)
	}
	value := vm.Py_None
	if len(args.ObItem) == 1 {
		value = args.ObItem[0]
	}
	var more []vm.DictItem
	if kwds != nil {
		for _, item := range vm.PyDict_AppendItems(vm.ValueOf(kwds), nil) {
			if name, _ := vm.PyUnicode_AsGoString(item.Key); name != "value" {
				more = append(more, item)
			} else if len(args.ObItem) == 1 {
				return setError(ts, vm.PyExc_TypeError, "HashTrieMap.__new__() got multiple values for argument 'value'")
			} else {
				value = item.Value
			}
		}
	}
	h := vm.PyHamt_New(ts)
	if !vm.Is(value, vm.Py_None) {
		h = merge(ts, h, value)
	}
	for _, item := range more {
		if h != nil {
			h = setPair(ts, h, item.Key, item.Value)
		}
	}
	return newTrie(ts, hashTrieMap, h)
}

func mapUpdate(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
	h := trieOf(self)
	var names []Value
	if kwnames != nil {
		names = kwnames.ObItem
	}
	n := len(args) - len(names)
	for _, src := range args[:n] {
		if h = merge(ts, h, src); h == nil {
			return vm.NULL
		}
	}
	for i, name := range names {
		if h = setPair(ts, h, name, args[n+i]); h == nil {
			return vm.NULL
		}
	}
	return newTrie(ts, hashTrieMap, h)
}

// without returns the collection without key. With must it raises KeyError when
// key is not there.
func without(k kind, must bool) func(ts *TS, self, key Value) Value {
	return func(ts *TS, self, key Value) Value {
		old := trieOf(self)
		if vm.PyObject_Hash(ts, key) == -1 {
			return vm.NULL
		}
		h := vm.PyHamt_Without(ts, old, key)
		if h != nil && must && vm.PyHamt_Len(h) == vm.PyHamt_Len(old) {
			return keyError(ts, key)
		}
		return newTrie(ts, k, h)
	}
}

func mapGet(ts *TS, self Value, args []Value) Value {
	entry, ok := vm.PyHamt_Find(ts, trieOf(self), args[0])
	switch {
	case !ok:
		return vm.NULL
	case !entry.IsNULL():
		return entryValue(entry)
	case args[1].IsNULL():
		return vm.Py_None
	}
	return args[1]
}

func mapHash(ts *TS, self Value) vm.Py_hash_t {
	if vm.Py_EnterRecursiveCall(ts, " while hashing an object") < 0 {
		return -1
	}
	defer vm.Py_LeaveRecursiveCall(ts)
	// The entries have no order, so the hashes are added.
	sum := uint64(vm.PyHamt_Len(trieOf(self)))
	next := entries(trieOf(self), itself)
	for v := next(); !v.IsNULL(); v = next() {
		if vm.X_Py_CheckVisit(ts) {
			return -1
		}
		key := vm.PyObject_Hash(ts, entryKey(v))
		if key == -1 {
			return -1
		}
		value := vm.PyObject_Hash(ts, entryValue(v))
		if value == -1 {
			text := vm.PyObject_Repr(ts, entryKey(v))
			if text.IsNULL() {
				return -1
			}
			name, _ := vm.PyUnicode_AsGoString(text)
			notHashable(ts, "Unhashable type in HashTrieMap of key "+name+": ", entryValue(v))
			return -1
		}
		sum += mix(mix(uint64(key)) + uint64(value))
	}
	return hashValue(mix(sum))
}

func mapCompare(ts *TS, a, b Value, op int) Value {
	if op != vm.Py_EQ && op != vm.Py_NE || !is(ts, b, hashTrieMap) {
		return vm.Py_NotImplemented
	}
	if trieOf(a) == trieOf(b) { // a copy: no key is hashed or compared
		return vm.PyBool_FromLong(op == vm.Py_EQ)
	}
	equal := vm.PyHamt_Len(trieOf(a)) == vm.PyHamt_Len(trieOf(b))
	next := entries(trieOf(a), itself)
	for v := next(); equal && !v.IsNULL(); v = next() {
		if vm.X_Py_CheckVisit(ts) {
			return vm.NULL
		}
		other, ok := vm.PyHamt_Find(ts, trieOf(b), entryKey(v))
		if !ok {
			return vm.NULL
		}
		if equal = !other.IsNULL(); equal {
			c := vm.PyObject_RichCompareBool(ts, entryValue(v), entryValue(other), vm.Py_EQ)
			if c < 0 {
				return vm.NULL
			}
			equal = c > 0
		}
	}
	return vm.PyBool_FromLong(equal == (op == vm.Py_EQ))
}

// keyIn is the SqContains of what holds keys.
func keyIn(ts *TS, self, key Value) int {
	entry, ok := vm.PyHamt_Find(ts, trieOf(self), key)
	if !ok {
		return -1
	}
	if entry.IsNULL() {
		return 0
	}
	return 1
}

func reprPair(ts *TS, entry Value) Value {
	key := vm.PyObject_Repr(ts, entryKey(entry))
	if key.IsNULL() {
		return vm.NULL
	}
	value := vm.PyObject_Repr(ts, entryValue(entry))
	if value.IsNULL() {
		return vm.NULL
	}
	if key = vm.PyUnicode_Concat(ts, key, vm.PyUnicode_FromString(": ")); key.IsNULL() {
		return vm.NULL
	}
	return vm.PyUnicode_Concat(ts, key, value)
}

// trieRepr returns the TpRepr of a class: the text before, the entries as pick
// gives them, and after.
func trieRepr(before, after string, pick func(entry Value) Value, repr func(ts *TS, v Value) Value) vm.ReprFunc {
	return func(ts *TS, self Value) Value { return reprOf(ts, before, after, entries(trieOf(self), pick), repr) }
}

func trieReduce(_ *TS, self Value) Value { return reduced(self, itemsOf(trieOf(self))) }

func mapSlots(t *vm.TypeObject) {
	iterates(t, keysIterator)
	t.TpNew = mapNew
	t.TpHash = mapHash
	t.TpRichcompare = mapCompare
	t.TpRepr = trieRepr("HashTrieMap({", "})", itself, reprPair)
	t.OwnSlots().SqContains = keyIn
	t.OwnSlots().MpSubscript = func(ts *TS, self, key Value) Value {
		entry, ok := vm.PyHamt_Find(ts, trieOf(self), key)
		if !ok {
			return vm.NULL
		}
		if entry.IsNULL() {
			return keyError(ts, key)
		}
		return entryValue(entry)
	}
	view := func(name string, k kind) vm.PyMethodDef {
		return pyo3.NoArgs(name, func(ts *TS, self Value) Value { return newTrie(ts, k, trieOf(self)) })
	}
	convert := pyo3.Method(pyo3.Sig("HashTrieMap.convert", "($cls, value)", 0, "value"), func(ts *TS, _ Value, args []Value) Value {
		if is(ts, args[0], hashTrieMap) {
			return args[0]
		}
		return newTrie(ts, hashTrieMap, merge(ts, vm.PyHamt_New(ts), args[0]))
	})
	convert.MlFlags |= vm.METH_CLASS
	fromkeys := pyo3.Method(pyo3.Sig("HashTrieMap.fromkeys", "($cls, keys, val=None)", 1, "keys", "val"), func(ts *TS, _ Value, args []Value) Value {
		value := args[1]
		if value.IsNULL() {
			value = vm.Py_None
		}
		h := vm.PyHamt_New(ts)
		if !each(ts, args[0], func(key Value) bool { h = setPair(ts, h, key, value); return h != nil }) {
			return vm.NULL
		}
		return newTrie(ts, hashTrieMap, h)
	})
	fromkeys.MlFlags |= vm.METH_CLASS
	t.TpMethods = []vm.PyMethodDef{
		pyo3.NoArgs("__reduce__", trieReduce),
		*convert,
		*fromkeys,
		*pyo3.Method(pyo3.Sig("HashTrieMap.get", "($self, key, default=None)", 1, "key", "default"), mapGet),
		view("keys", keysView),
		view("values", valuesView),
		view("items", itemsView),
		oneArg(hashTrieMap, "discard", "key", without(hashTrieMap, false)),
		oneArg(hashTrieMap, "remove", "key", without(hashTrieMap, true)),
		*pyo3.Method(pyo3.Sig("HashTrieMap.insert", "($self, key, value)", 0, "key", "value"), func(ts *TS, self Value, args []Value) Value {
			return newTrie(ts, hashTrieMap, setPair(ts, trieOf(self), args[0], args[1]))
		}),
		{MlName: "update", MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS, MlMeth: vm.MethFastcallKw(mapUpdate), MlDoc: "update($self, *maps, **kwds)\n--\n\n"},
	}
}

/* ----- HashTrieSet and the views */

// addAll returns the set h with the items of src, or nil with an exception set.
func addAll(ts *TS, h *vm.PyHamtObject, src Value) *vm.PyHamtObject {
	if is(ts, src, hashTrieSet) && (vm.PyHamt_Len(h) == 0 || h == trieOf(src)) {
		return trieOf(src)
	}
	if !each(ts, src, func(item Value) bool { h = vm.PyHamt_Assoc(ts, h, item, item); return h != nil }) {
		return nil
	}
	return h
}

// filtered returns the set of the items of the set a that b has, or with want 0
// of those that it does not have.
func filtered(ts *TS, h, a, b *vm.PyHamtObject, want int) *vm.PyHamtObject {
	next := entries(a, itself)
	for v := next(); !v.IsNULL(); v = next() {
		if vm.X_Py_CheckVisit(ts) {
			return nil
		}
		found, ok := vm.PyHamt_Find(ts, b, v)
		if !ok {
			return nil
		}
		if found.IsNULL() == (want == 0) {
			if h = vm.PyHamt_Assoc(ts, h, v, v); h == nil {
				return nil
			}
		}
	}
	return h
}

// The operations of two sets.

func union(ts *TS, a, b *vm.PyHamtObject) *vm.PyHamtObject {
	if a == b {
		return a
	}
	if vm.PyHamt_Len(a) > vm.PyHamt_Len(b) {
		a, b = b, a
	}
	next := entries(a, itself)
	for v := next(); !v.IsNULL(); v = next() {
		if vm.X_Py_CheckVisit(ts) {
			return nil
		}
		if b = vm.PyHamt_Assoc(ts, b, v, v); b == nil {
			return nil
		}
	}
	return b
}

func intersection(ts *TS, a, b *vm.PyHamtObject) *vm.PyHamtObject {
	if a == b {
		return a
	}
	if vm.PyHamt_Len(b) < vm.PyHamt_Len(a) {
		a, b = b, a
	}
	return filtered(ts, vm.PyHamt_New(ts), a, b, 1)
}

func difference(ts *TS, a, b *vm.PyHamtObject) *vm.PyHamtObject {
	return filtered(ts, vm.PyHamt_New(ts), a, b, 0)
}

func symmetricDifference(ts *TS, a, b *vm.PyHamtObject) *vm.PyHamtObject {
	h := difference(ts, a, b)
	if h == nil {
		return nil
	}
	return filtered(ts, h, b, a, 0)
}

// pairInView is the SqContains of an ItemsView.
func pairInView(ts *TS, self, v Value) int {
	if !vm.PyTuple_Check(v) || len(vm.ObjectOf[vm.TupleObject](v).ObItem) != 2 {
		return 0
	}
	entry, ok := vm.PyHamt_Find(ts, trieOf(self), entryKey(v))
	if !ok {
		return -1
	}
	if entry.IsNULL() {
		return 0
	}
	return vm.PyObject_RichCompareBool(ts, entryValue(entry), entryValue(v), vm.Py_EQ)
}

// compareAsSet returns the TpRichcompare of a class that compares as a set with
// all that is a collections.abc.Set. pick gives the item of an entry, and has is
// the SqContains of the class.
func compareAsSet(pick func(entry Value) Value, has func(ts *TS, self, v Value) int) vm.RichCmpFunc {
	return func(ts *TS, a, b Value, op int) Value {
		switch vm.PyObject_IsInstance(ts, b, stateSlot.Get(ts).set) {
		case -1:
			return vm.NULL
		case 0:
			return vm.Py_NotImplemented
		}
		n, m := vm.PyHamt_Len(trieOf(a)), vm.PyObject_Size(ts, b)
		if m < 0 {
			return vm.NULL
		}
		result, failed := false, false
		note := func(in int) bool {
			failed = in < 0
			result = in > 0
			return result
		}
		same := vm.Py_TYPE(a) == vm.Py_TYPE(b) && trieOf(a) == trieOf(b)
		within := func() bool { // a in b
			result = true
			if same {
				return true
			}
			next := entries(trieOf(a), pick)
			for v := next(); !v.IsNULL(); v = next() {
				if vm.X_Py_CheckVisit(ts) {
					failed = true
					return false
				}
				if !note(vm.PySequence_Contains(ts, b, v)) {
					return false
				}
			}
			return true
		}
		contains := func() bool { // b in a
			result = true
			if same {
				return true
			}
			if !each(ts, b, func(v Value) bool { return note(has(ts, a, v)) }) && result {
				failed = true
			}
			return result
		}
		switch op {
		case vm.Py_EQ:
			result = n == m && within()
		case vm.Py_NE:
			result = !(n == m && within())
		case vm.Py_LT:
			result = n < m && within()
		case vm.Py_LE:
			result = n <= m && within()
		case vm.Py_GT:
			result = n > m && contains()
		case vm.Py_GE:
			result = n >= m && contains()
		}
		if failed {
			return vm.NULL
		}
		return vm.PyBool_FromLong(result)
	}
}

func setHash(ts *TS, self Value) vm.Py_hash_t {
	if vm.Py_EnterRecursiveCall(ts, " while hashing an object") < 0 {
		return -1
	}
	defer vm.Py_LeaveRecursiveCall(ts)
	sum := uint64(vm.PyHamt_Len(trieOf(self)))
	next := entries(trieOf(self), itself)
	for v := next(); !v.IsNULL(); v = next() {
		if vm.X_Py_CheckVisit(ts) {
			return -1
		}
		h := vm.PyObject_Hash(ts, v)
		if h == -1 {
			return -1
		}
		sum += mix(uint64(h))
	}
	return hashValue(mix(sum))
}

func setSlots(t *vm.TypeObject) {
	iterates(t, setIterator)
	t.TpNew = pyo3.NewFunc(pyo3.Sig("HashTrieSet.__new__", "", 1, "value"), func(ts *TS, args []Value) Value {
		h := vm.PyHamt_New(ts)
		if !args[0].IsNULL() && !vm.Is(args[0], vm.Py_None) {
			h = addAll(ts, h, args[0])
		}
		return newTrie(ts, hashTrieSet, h)
	})
	t.TpHash = setHash
	t.TpRepr = trieRepr("HashTrieSet({", "})", itself, vm.PyObject_Repr)
	t.TpRichcompare = compareAsSet(itself, keyIn)
	t.OwnSlots().SqContains = keyIn
	operator := func(f func(ts *TS, a, b *vm.PyHamtObject) *vm.PyHamtObject) func(ts *TS, a, b Value) Value {
		return func(ts *TS, a, b Value) Value {
			if !is(ts, a, hashTrieSet) || !is(ts, b, hashTrieSet) {
				return vm.Py_NotImplemented
			}
			return newTrie(ts, hashTrieSet, f(ts, trieOf(a), trieOf(b)))
		}
	}
	t.OwnSlots().NbOr = operator(union)
	t.OwnSlots().NbAnd = operator(intersection)
	t.OwnSlots().NbSubtract = operator(difference)
	t.OwnSlots().NbXor = operator(symmetricDifference)
	named := func(name string, f func(ts *TS, a, b *vm.PyHamtObject) *vm.PyHamtObject) vm.PyMethodDef {
		return oneArg(hashTrieSet, name, "other", func(ts *TS, self, other Value) Value {
			if !is(ts, other, hashTrieSet) {
				return notInstance(ts, other, "HashTrieSet")
			}
			return newTrie(ts, hashTrieSet, f(ts, trieOf(self), trieOf(other)))
		})
	}
	t.TpMethods = []vm.PyMethodDef{
		pyo3.NoArgs("__reduce__", trieReduce),
		oneArg(hashTrieSet, "insert", "value", func(ts *TS, self, v Value) Value {
			return newTrie(ts, hashTrieSet, vm.PyHamt_Assoc(ts, trieOf(self), v, v))
		}),
		oneArg(hashTrieSet, "discard", "value", without(hashTrieSet, false)),
		oneArg(hashTrieSet, "remove", "value", without(hashTrieSet, true)),
		named("union", union),
		named("intersection", intersection),
		named("difference", difference),
		named("symmetric_difference", symmetricDifference),
		{MlName: "update", MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS, MlDoc: "update($self, *iterables)\n--\n\n",
			MlMeth: vm.MethFastcallKw(func(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
				if kwnames != nil && len(kwnames.ObItem) != 0 {
					name, _ := vm.PyUnicode_AsGoString(kwnames.ObItem[0])
					return setError(ts, vm.PyExc_TypeError, "HashTrieSet.update() got an unexpected keyword argument '%s'", name)
				}
				h := trieOf(self)
				for _, src := range args {
					if h = addAll(ts, h, src); h == nil {
						return vm.NULL
					}
				}
				return newTrie(ts, hashTrieSet, h)
			})},
	}
}

// viewSlots sets what KeysView and ItemsView share. join is the union of the
// view with an iterable.
func viewSlots(t *vm.TypeObject, k kind, pick func(entry Value) Value, has func(ts *TS, self, v Value) int, join func(ts *TS, self, other Value) Value) {
	t.TpHash = vm.PyObject_HashNotImplemented
	t.TpRichcompare = compareAsSet(pick, has)
	meet := func(ts *TS, self, other Value) Value {
		h := vm.PyHamt_New(ts)
		if !each(ts, other, func(v Value) bool {
			in := has(ts, self, v)
			if in > 0 {
				h = vm.PyHamt_Assoc(ts, h, v, v)
			}
			return in >= 0 && h != nil
		}) {
			return vm.NULL
		}
		return newTrie(ts, hashTrieSet, h)
	}
	operator := func(f func(ts *TS, self, other Value) Value) func(ts *TS, a, b Value) Value {
		return func(ts *TS, a, b Value) Value {
			if !is(ts, a, k) {
				return vm.Py_NotImplemented
			}
			return f(ts, a, b)
		}
	}
	t.OwnSlots().SqContains = has
	t.OwnSlots().NbAnd = operator(meet)
	t.OwnSlots().NbOr = operator(join)
	t.TpMethods = []vm.PyMethodDef{oneArg(k, "intersection", "other", meet), oneArg(k, "union", "other", join)}
}

func keysSlots(t *vm.TypeObject) {
	iterates(t, keysIterator)
	t.TpRepr = trieRepr("keys_view({", "})", entryKey, vm.PyObject_Repr)
	viewSlots(t, keysView, entryKey, keyIn, func(ts *TS, self, other Value) Value {
		h := trieOf(self)
		if !each(ts, other, func(v Value) bool { h = setPair(ts, h, v, vm.Py_None); return h != nil }) {
			return vm.NULL
		}
		return newTrie(ts, keysView, h)
	})
}

func valuesSlots(t *vm.TypeObject) {
	iterates(t, valuesIterator)
	t.TpRepr = trieRepr("values_view([", "])", entryValue, vm.PyObject_Repr)
}

func itemsSlots(t *vm.TypeObject) {
	iterates(t, itemsIterator)
	t.TpRepr = trieRepr("items_view([", "])", itself, vm.PyObject_Repr)
	viewSlots(t, itemsView, itself, pairInView, func(ts *TS, self, other Value) Value {
		h := addAll(ts, vm.PyHamt_New(ts), self)
		if h != nil {
			h = addAll(ts, h, other)
		}
		return newTrie(ts, hashTrieSet, h)
	})
}
