package vm

import (
	"maps"
	"slices"
	"unsafe"
	"weak"
)

// The names of a code object: co_names and co_localsplusnames, which CPython
// keeps as two tuples, are one array of strs here, 8 bytes for each and nothing
// for the arrays themselves. A program that has imported large packages has the
// names of tens of thousands of code objects and looks at the tuples of almost
// none.

// allNames returns the names of co: those of co_names, and then those of the
// coNlocalsplus variables. Nothing writes to it: the code objects that
// interpreters have of one template share it (code_shared.go), and so do a code
// object and its replace(). All are interned strs of the type str.
func (co *PyCodeObject) allNames() []*StrObject {
	return unsafe.Slice(co.coNamesAt, int(co.coNnames)+co.coNlocalsplus)
}

// names returns co_names.
func (co *PyCodeObject) names() []*StrObject { return co.allNames()[:co.coNnames] }

// localsplusnames returns co_localsplusnames, the names of the variables.
func (co *PyCodeObject) localsplusnames() []*StrObject { return co.allNames()[co.coNnames:] }

// nameAt returns the name i of co_names. It is as small as what Go inlines into
// evalFast.
func (co *PyCodeObject) nameAt(i int) Value {
	if uint(i) >= uint(co.coNnames) {
		panic("co_names")
	}
	return Value{O: *(**Object)(unsafe.Add(unsafe.Pointer(co.coNamesAt), i*8))}
}

// varNameAt returns the name of the variable i.
func (co *PyCodeObject) varNameAt(i int) Value { return co.localsplusnames()[i].value() }

// namesTuple returns the tuple co_names, which is made when a program first asks
// for it. The caller holds the GIL of co's interpreter.
func (co *PyCodeObject) namesTuple(ts *ThreadState) *TupleObject {
	if co.coNamesTuple == nil {
		if co.coNnames == 0 {
			return emptyTuple
		}
		co.rare().coNamesTuple = ts.interp.namesTuples.get(co.names())
	}
	return co.coNamesTuple
}

// namesTuples finds the tuples that an interpreter has made for co_names, by
// their hash. The functions of a compilation whose names are equal have one
// tuple, as CPython's compiler merges them. It keeps none of them alive. Only the
// thread that holds the GIL of the interpreter uses it, so it needs no lock.
type namesTuples struct {
	tuples map[Py_hash_t]weak.Pointer[TupleObject]
	at     int // the number of entries at which to drop the dead ones
}

// get returns a tuple of names, those of a code object: an earlier one, if a
// program can still have it, or a new one. The names of a code object are
// interned, so equal ones are the same objects. A tuple that a program gave to
// replace() does not come here.
func (n *namesTuples) get(names []*StrObject) *TupleObject {
	hash := tuple_hash_strs(names)
	if t := n.tuples[hash].Value(); t != nil && slices.EqualFunc(names, t.ObItem, (*StrObject).is) {
		return t
	}
	if n.tuples == nil {
		n.tuples, n.at = make(map[Py_hash_t]weak.Pointer[TupleObject]), 256
	}
	if len(n.tuples) >= n.at {
		maps.DeleteFunc(n.tuples, func(_ Py_hash_t, p weak.Pointer[TupleObject]) bool { return p.Value() == nil })
		n.at = max(256, 2*len(n.tuples))
	}
	t := tupleOfStrs(names)
	n.tuples[hash] = weak.Make(t)
	return t
}

// is reports whether v is s.
func (s *StrObject) is(v Value) bool { return unsafe.Pointer(s) == unsafe.Pointer(v.O) }

// tupleOfStrs returns a new tuple of strs, or the empty one.
func tupleOfStrs(strs []*StrObject) *TupleObject {
	if len(strs) == 0 {
		return emptyTuple
	}
	t := newTupleObject(len(strs))
	for i, s := range strs {
		t.ObItem[i] = s.value()
	}
	return t
}

// exactStr returns v as a str, or nil when it is not an object of the type str.
func exactStr(v Value) *StrObject {
	if v.O == nil || !PyUnicode_CheckExact(v) {
		return nil
	}
	return asStr(v)
}

// codeNames are the names of a code object that is to be made.
type codeNames struct {
	// strs are the names of co_names, n of them, and then those of the
	// variables, as allNames returns them, but not interned yet, and nil for
	// an item that is not a str. The code object takes the array.
	strs []*StrObject
	n    int
	// tuple is the tuple that is to be co_names, or nil when no program has it
	// and it can be made later.
	tuple *TupleObject
	// noTuple says that co_names or co_localsplusnames is not a tuple.
	noTuple bool
}

// codeNamesOf returns the names of the tuples names and localsplusnames.
func codeNamesOf(names, localsplusnames *TupleObject) codeNames {
	strs := make([]*StrObject, 0, len(names.ObItem)+len(localsplusnames.ObItem))
	for _, t := range [...]*TupleObject{names, localsplusnames} {
		for _, v := range t.ObItem {
			strs = append(strs, exactStr(v))
		}
	}
	return codeNames{strs: strs, n: len(names.ObItem)}
}

// nlocalsplus returns the number of the variables.
func (c *codeNames) nlocalsplus() int { return len(c.strs) - c.n }

// allStrs reports whether all names are strs, and raises SystemError otherwise,
// as intern_strings does.
func (c *codeNames) allStrs(ts *ThreadState) bool {
	for _, s := range c.strs {
		if s == nil {
			PyErr_SetString(ts, PyExc_SystemError, "non-string found in code slot")
			return false
		}
	}
	return true
}

// intern interns the names. It returns 0, or -1 with an exception set.
func (c *codeNames) intern(ts *ThreadState) int {
	if !c.allStrs(ts) || c.tuple != nil && intern_strings(ts, c.tuple) < 0 {
		return -1
	}
	for i, s := range c.strs {
		// Nothing may write to the names of another code object, which are
		// interned.
		if s.interned == SSTATE_NOT_INTERNED {
			c.strs[i] = PyUnicode_InternMortal(ts, s)
		}
	}
	return 0
}

// setNames gives co, which has coNlocalsplus set, the names c.
func (co *PyCodeObject) setNames(c *codeNames) {
	co.coNnames = int32(c.n)
	if len(c.strs) != 0 {
		co.coNamesAt = unsafe.SliceData(c.strs)
	}
	if c.tuple != nil && c.tuple != emptyTuple {
		co.rare().coNamesTuple = c.tuple
	}
}
