// Package rpds is the package rpds-py 2026.12.2 for the interpreters of
// internal/vm: persistent maps, sets, lists, queues and stacks. Its module
// rpds.rpds, which the original has in Rust, is written in Go here, and its
// Python file and its metadata are those of the wheel.
//
// The module is written from the package's type stubs and from what the original
// answers, not from its Rust sources. The program testdata/answers.py
// compares the two.
//
// How this differs from the original:
//   - The entries of a map and of a set are in another order. That of the
//     original is no promise either.
//   - An error in the __repr__ of an item is the error of repr(). The original
//     writes it to standard error and puts "<repr failed>" into the text.
//   - The hash of a key is taken again when collections are put together. The
//     original keeps it.
//   - Objects that hold each other through a collection are freed.
package rpds

import (
	"embed"
	"io/fs"

	"github.com/i2y/orochi/internal/vm"
)

// pythonFiles are the Python file of the wheel of rpds-py 2026.12.2 and its
// metadata, verbatim. INSTALLER is orochi's, and RECORD, WHEEL and the sboms of
// the Rust crates, of which nothing is here, are left out: no installer put
// these files where they are, and pip must not try to remove them.
//
//go:embed all:python
var pythonFiles embed.FS

func init() {
	vm.AppendEmbeddedExtension("rpds.rpds", func(ts *TS) Value { return vm.PyModule_FromDef(ts, &moduleDef) })
	files, err := fs.Sub(pythonFiles, "python")
	if err != nil {
		panic("rpds: " + err.Error())
	}
	vm.AppendEmbeddedPackages("orochi-rpds", files, "rpds")
}

// Value is a reference to a Python object, and TS the thread state that every
// function that can run Python code takes first.
type (
	Value = vm.Value
	TS    = vm.ThreadState
)

var moduleDef = vm.PyModuleDef{
	MName: "rpds.rpds",
	MSlots: []vm.PyModuleDef_Slot{
		{Slot: vm.Py_mod_multiple_interpreters, Value: vm.Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
		{Slot: vm.Py_mod_gil, Value: vm.Py_MOD_GIL_NOT_USED},
	},
	MExec: moduleExec,
}

// A kind is a class of the module.
type kind int

const (
	hashTrieMap kind = iota
	hashTrieSet
	list
	stack
	queue
	keysView
	valuesView
	itemsView
	keysIterator
	valuesIterator
	itemsIterator
	setIterator
	listIterator
	stackIterator
	queueIterator
	kinds
)

// public is the number of the classes that are attributes of the module.
const public = keysView

type classSpec struct {
	name string
	// signature is __text_signature__ of a class that a program can call.
	signature string
	layout    *vm.Layout
	basicsize int
	slots     func(t *vm.TypeObject)
	// abc is the class of collections.abc that the class is registered with.
	abc string
}

// classes is set by an init function: the slots refer to it.
var classes [kinds]classSpec

func init() {
	entries, nodes := vm.LayoutOf[trie](0), vm.LayoutOf[sequence](0)
	entryIter, nodeIter := vm.LayoutOf[trieIter](0), vm.LayoutOf[sequenceIter](0)
	classes = [kinds]classSpec{
		hashTrieMap:    {name: "HashTrieMap", signature: "(value=None, **kwds)", layout: entries, basicsize: 56, slots: mapSlots, abc: "Mapping"},
		hashTrieSet:    {name: "HashTrieSet", signature: "(value=None)", layout: entries, basicsize: 56, slots: setSlots, abc: "Set"},
		list:           {name: "List", signature: "(*elements)", layout: nodes, basicsize: 56, slots: listSlots},
		stack:          {name: "Stack", signature: "(*args)", layout: nodes, basicsize: 56, slots: stackSlots},
		queue:          {name: "Queue", signature: "(*elements)", layout: nodes, basicsize: 96, slots: queueSlots},
		keysView:       {name: "KeysView", layout: entries, basicsize: 56, slots: keysSlots, abc: "KeysView"},
		valuesView:     {name: "ValuesView", layout: entries, basicsize: 56, slots: valuesSlots, abc: "ValuesView"},
		itemsView:      {name: "ItemsView", layout: entries, basicsize: 56, slots: itemsSlots, abc: "ItemsView"},
		keysIterator:   {name: "KeysIterator", layout: entryIter, basicsize: 64, slots: trieIterSlots(entryKey)},
		valuesIterator: {name: "ValuesIterator", layout: entryIter, basicsize: 64, slots: trieIterSlots(entryValue)},
		itemsIterator:  {name: "ItemsIterator", layout: entryIter, basicsize: 64, slots: trieIterSlots(itself)},
		setIterator:    {name: "SetIterator", layout: entryIter, basicsize: 64, slots: trieIterSlots(itself)},
		listIterator:   {name: "ListIterator", layout: nodeIter, basicsize: 64, slots: sequenceIterSlots},
		stackIterator:  {name: "StackIterator", layout: nodeIter, basicsize: 64, slots: sequenceIterSlots},
		queueIterator:  {name: "QueueIterator", layout: nodeIter, basicsize: 104, slots: sequenceIterSlots},
	}
}

// moduleState is the state of the module in one interpreter.
type moduleState struct {
	types        [kinds]*vm.TypeObject
	mapping, set Value // collections.abc.Mapping and Set
}

var stateSlot = vm.NewInterpSlot[moduleState]()

func moduleExec(ts *TS, m Value) int {
	st := &moduleState{}
	abc := func(name string) Value { return vm.PyImport_ImportModuleAttrString(ts, "collections.abc", name) }
	if st.mapping = abc("Mapping"); st.mapping.IsNULL() {
		return -1
	}
	if st.set = abc("Set"); st.set.IsNULL() {
		return -1
	}
	var names []Value
	for k := range classes {
		spec := &classes[k]
		t := makeClass(ts, spec)
		if t == nil {
			return -1
		}
		st.types[k] = t
		if spec.abc != "" {
			class := abc(spec.abc)
			if class.IsNULL() || vm.PyObject_CallMethodObjArgs(ts, class, vm.PyUnicode_FromString("register"), vm.TypeValue(t)).IsNULL() {
				return -1
			}
		}
		if kind(k) < public {
			names = append(names, vm.PyUnicode_FromString(spec.name))
			if vm.PyModule_AddObjectRef(ts, m, spec.name, vm.TypeValue(t)) < 0 {
				return -1
			}
		}
	}
	stateSlot.Set(ts, st)
	if vm.PyModule_AddObjectRef(ts, m, "__doc__", vm.PyUnicode_FromString("")) < 0 {
		return -1
	}
	return vm.PyModule_AddObjectRef(ts, m, "__all__", vm.PyList_FromSlice(names))
}

// makeClass makes the class of spec for the interpreter of ts, or returns nil
// with an exception set.
func makeClass(ts *TS, spec *classSpec) *vm.TypeObject {
	flags, doc := uint64(vm.Py_TPFLAGS_DEFAULT|vm.Py_TPFLAGS_HAVE_GC), vm.PyUnicode_FromString("")
	if spec.signature == "" {
		flags, doc = flags|vm.Py_TPFLAGS_DISALLOW_INSTANTIATION, vm.Py_None
	}
	t := vm.PyType_FromTypeSpec(ts, vm.NULL, &vm.TypeSpec{
		Name:      "rpds." + spec.name,
		Basicsize: spec.basicsize,
		Flags:     flags,
		Layout:    spec.layout,
		Slots: func(t *vm.TypeObject) {
			spec.slots(t)
			if spec.signature != "" {
				t.TpDoc = spec.name + spec.signature + "\n--\n\n"
			}
		},
	}, nil)
	if t == nil || vm.PyObject_SetAttrString(ts, vm.TypeValue(t), "__doc__", doc) < 0 {
		return nil
	}
	return t
}

// is reports whether v is an instance of the class k, which has no subclasses.
func is(ts *TS, v Value, k kind) bool { return vm.Py_TYPE(v) == stateSlot.Get(ts).types[k] }
