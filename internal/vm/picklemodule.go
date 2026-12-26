// Translates Modules/_pickle.c of CPython 3.15.3 with Modules/clinic/_pickle.c.h:
// the built-in module _pickle, the C accelerator of the pickle module: the
// Pickler and Unpickler types, the memo proxies, dump, dumps, load, loads,
// and the PickleError, PicklingError and UnpicklingError exceptions.
// picklebufobject.go has the PickleBuffer type that the module exports.
//
// orochi: how this differs from CPython:
//   - The types of the module are static types, shared by all interpreters
//     (registerStaticType), with CPython's names, slots, flags, sizes and
//     docstrings. CPython makes them heap types per module object with
//     PyType_FromMetaclass. They stand for those heap types (see specSlots of
//     TypeObject): Python code sees the __flags__ and the __module__ of heap
//     types, but every _pickle module object of every interpreter has the
//     same types. The Go names of the types are those that CPython gave its
//     static types before they became heap types, where it had them. Pdata is
//     not a type at all: it is never exposed to Python code, so it is a Go
//     struct.
//   - The module state (PickleState) is one per interpreter, made when it is
//     first needed (_pickle_get_state, by _pickle_exec, which makes the
//     exceptions in C, or by a method of a type, whose static type cannot
//     lead to the module that C's PyType_GetModuleByDef and PyType_GetModule
//     find). So a second _pickle module object of an interpreter (after
//     del sys.modules['_pickle']) has the same exceptions, where CPython
//     makes new ones.
//   - The memo table of a Pickler and the memo array of an Unpickler are Go
//     memory (slices); their entries hold Values, which the collector scans,
//     as C's strong references do. Pdata's data is a Go slice of Values in
//     place of C's PyMem_Malloc'ed array; len is C's Py_SIZE.
//   - The output buffer of a Pickler is a []byte in place of C's resizable
//     bytes object, and the input buffer of an Unpickler a []byte in place
//     of C's char pointers: the bytes are the same. _PyBytes_Resize's exact
//     allocation sizes (max_output_len) are kept so that __sizeof__ and the
//     buffer growth are C's.
//   - char *line arguments are Go strings or byte slices that carry their
//     length; _Unpickler_CopyLine disappears, as the input memory a slice
//     refers to stays valid while the slice does.
//   - Reference counting, GC traversal and clearing, the deallocators and
//     the module's clear/free functions disappear. PyErr_NoMemory and the
//     nil checks of allocations are gone: a Go allocation does not fail.
//   - The critical sections around dict and set iteration are gone: orochi
//     has a global interpreter lock.
package vm

import (
	"encoding/binary"
	"math"
	"math/bits"
	"strconv"
	"strings"
	"sync"
	"unsafe"
)

/* pickle accelerator C extensor: _pickle module. */

// pickle_module_doc is C's pickle_module_doc.
const pickle_module_doc = "Optimized C implementation for the Python pickle module."

/*
Bump HIGHEST_PROTOCOL when new opcodes are added to the pickle protocol.

	Bump DEFAULT_PROTOCOL only when the oldest still supported version of Python
	already includes it.
*/
const (
	HIGHEST_PROTOCOL = 5
	DEFAULT_PROTOCOL = 5
)

/*
Pickle opcodes. These must be kept updated with pickle.py.

	Extensive docs are in pickletools.py.
*/
const (
	opMARK            = '('
	opSTOP            = '.'
	opPOP             = '0'
	opPOP_MARK        = '1'
	opDUP             = '2'
	opFLOAT           = 'F'
	opINT             = 'I'
	opBININT          = 'J'
	opBININT1         = 'K'
	opLONG            = 'L'
	opBININT2         = 'M'
	opNONE            = 'N'
	opPERSID          = 'P'
	opBINPERSID       = 'Q'
	opREDUCE          = 'R'
	opSTRING          = 'S'
	opBINSTRING       = 'T'
	opSHORT_BINSTRING = 'U'
	opUNICODE         = 'V'
	opBINUNICODE      = 'X'
	opAPPEND          = 'a'
	opBUILD           = 'b'
	opGLOBAL          = 'c'
	opDICT            = 'd'
	opEMPTY_DICT      = '}'
	opAPPENDS         = 'e'
	opGET             = 'g'
	opBINGET          = 'h'
	opINST            = 'i'
	opLONG_BINGET     = 'j'
	opLIST            = 'l'
	opEMPTY_LIST      = ']'
	opOBJ             = 'o'
	opPUT             = 'p'
	opBINPUT          = 'q'
	opLONG_BINPUT     = 'r'
	opSETITEM         = 's'
	opTUPLE           = 't'
	opEMPTY_TUPLE     = ')'
	opSETITEMS        = 'u'
	opBINFLOAT        = 'G'

	/* Protocol 2. */
	opPROTO    = '\x80'
	opNEWOBJ   = '\x81'
	opEXT1     = '\x82'
	opEXT2     = '\x83'
	opEXT4     = '\x84'
	opTUPLE1   = '\x85'
	opTUPLE2   = '\x86'
	opTUPLE3   = '\x87'
	opNEWTRUE  = '\x88'
	opNEWFALSE = '\x89'
	opLONG1    = '\x8a'
	opLONG4    = '\x8b'

	/* Protocol 3 (Python 3.x) */
	opBINBYTES       = 'B'
	opSHORT_BINBYTES = 'C'

	/* Protocol 4 */
	opSHORT_BINUNICODE = '\x8c'
	opBINUNICODE8      = '\x8d'
	opBINBYTES8        = '\x8e'
	opEMPTY_SET        = '\x8f'
	opADDITEMS         = '\x90'
	opFROZENSET        = '\x91'
	opNEWOBJ_EX        = '\x92'
	opSTACK_GLOBAL     = '\x93'
	opMEMOIZE          = '\x94'
	opFRAME            = '\x95'

	/* Protocol 5 */
	opBYTEARRAY8      = '\x96'
	opNEXT_BUFFER     = '\x97'
	opREADONLY_BUFFER = '\x98'
)

const (
	/* Keep in synch with pickle.Pickler._BATCHSIZE.  This is how many elements
	   batch_list/dict() pumps out before doing APPENDS/SETITEMS.  Nothing will
	   break if this gets out of synch with pickle.py, but it's unclear that would
	   help anything either. */
	BATCHSIZE = 1000

	/* Nesting limit until Pickler, when running in "fast mode", starts
	   checking for self-referential data-structures. */
	FAST_NESTING_LIMIT = 50

	/* Initial size of the write buffer of Pickler. */
	WRITE_BUF_SIZE = 4096

	/* Prefetch size when unpickling (disabled on unpeekable streams) */
	PREFETCH = 8192 * 16

	/* Size of the first chunk of a large file read; chunks double
	   geometrically (gh-102153). */
	MIN_READ_BUF_SIZE = 1 << 20

	FRAME_SIZE_MIN    = 4
	FRAME_SIZE_TARGET = 64 * 1024
	FRAME_HEADER_SIZE = 9
)

/*************************************************************************/

// PickleState is the state of the pickle module, per PEP 3121 (orochi:
// one per interpreter, see the header).
type PickleState struct {
	/* Exception classes for pickle. */
	PickleError     *TypeObject
	PicklingError   *TypeObject
	UnpicklingError *TypeObject

	/* copyreg.dispatch_table, {type_object: pickling_function} */
	dispatch_table Value

	/* For the extension opcodes EXT1, EXT2 and EXT4. */

	/* copyreg._extension_registry, {(module_name, function_name): code} */
	extension_registry Value
	/* copyreg._extension_cache, {code: object} */
	extension_cache Value
	/* copyreg._inverted_registry, {code: (module_name, function_name)} */
	inverted_registry Value

	/* Import mappings for compatibility with Python 2.x */

	/* _compat_pickle.NAME_MAPPING,
	   {(oldmodule, oldname): (newmodule, newname)} */
	name_mapping_2to3 Value
	/* _compat_pickle.IMPORT_MAPPING, {oldmodule: newmodule} */
	import_mapping_2to3 Value
	/* Same, but with REVERSE_NAME_MAPPING / REVERSE_IMPORT_MAPPING */
	name_mapping_3to2   Value
	import_mapping_3to2 Value

	/* codecs.encode, used for saving bytes in older protocols */
	codecs_encode Value
	/* builtins.getattr, used for saving nested names with protocol < 4 */
	getattr Value
	/* functools.partial, used for implementing __newobj_ex__ with protocols
	   2 and 3 */
	partial Value

	/* Types */
	Pickler_Type           Value
	Unpickler_Type         Value
	PicklerMemoProxyType   Value
	UnpicklerMemoProxyType Value
}

// _pickle_initState is _Pickle_InitState: it fills the tables of the
// state from copyreg, _compat_pickle, codecs and functools. It returns
// false with an exception set on failure.
func _pickle_initState(ts *ThreadState, st *PickleState) bool {
	st.getattr = _PyEval_GetBuiltin(ts, _Py_ID.getattr)
	if st.getattr.IsNULL() {
		return false
	}

	copyreg := PyImport_ImportModule(ts, "copyreg")
	if copyreg.IsNULL() {
		return false
	}
	st.dispatch_table = PyObject_GetAttrString(ts, copyreg, "dispatch_table")
	if st.dispatch_table.IsNULL() {
		return false
	}
	if !PyDict_CheckExact(st.dispatch_table) {
		PyErr_Format(ts, PyExc_RuntimeError,
			"copyreg.dispatch_table should be a dict, not %.200s",
			Py_TYPE(st.dispatch_table).TpName)
		return false
	}
	st.extension_registry = PyObject_GetAttrString(ts, copyreg, "_extension_registry")
	if st.extension_registry.IsNULL() {
		return false
	}
	if !PyDict_CheckExact(st.extension_registry) {
		PyErr_Format(ts, PyExc_RuntimeError,
			"copyreg._extension_registry should be a dict, "+
				"not %.200s", Py_TYPE(st.extension_registry).TpName)
		return false
	}
	st.inverted_registry = PyObject_GetAttrString(ts, copyreg, "_inverted_registry")
	if st.inverted_registry.IsNULL() {
		return false
	}
	if !PyDict_CheckExact(st.inverted_registry) {
		PyErr_Format(ts, PyExc_RuntimeError,
			"copyreg._inverted_registry should be a dict, "+
				"not %.200s", Py_TYPE(st.inverted_registry).TpName)
		return false
	}
	st.extension_cache = PyObject_GetAttrString(ts, copyreg, "_extension_cache")
	if st.extension_cache.IsNULL() {
		return false
	}
	if !PyDict_CheckExact(st.extension_cache) {
		PyErr_Format(ts, PyExc_RuntimeError,
			"copyreg._extension_cache should be a dict, "+
				"not %.200s", Py_TYPE(st.extension_cache).TpName)
		return false
	}

	/* Load the 2.x -> 3.x stdlib module mapping tables */
	compat_pickle := PyImport_ImportModule(ts, "_compat_pickle")
	if compat_pickle.IsNULL() {
		return false
	}
	st.name_mapping_2to3 = PyObject_GetAttrString(ts, compat_pickle, "NAME_MAPPING")
	if st.name_mapping_2to3.IsNULL() {
		return false
	}
	if !PyDict_CheckExact(st.name_mapping_2to3) {
		PyErr_Format(ts, PyExc_RuntimeError,
			"_compat_pickle.NAME_MAPPING should be a dict, not %.200s",
			Py_TYPE(st.name_mapping_2to3).TpName)
		return false
	}
	st.import_mapping_2to3 = PyObject_GetAttrString(ts, compat_pickle, "IMPORT_MAPPING")
	if st.import_mapping_2to3.IsNULL() {
		return false
	}
	if !PyDict_CheckExact(st.import_mapping_2to3) {
		PyErr_Format(ts, PyExc_RuntimeError,
			"_compat_pickle.IMPORT_MAPPING should be a dict, "+
				"not %.200s", Py_TYPE(st.import_mapping_2to3).TpName)
		return false
	}
	/* ... and the 3.x -> 2.x mapping tables */
	st.name_mapping_3to2 = PyObject_GetAttrString(ts, compat_pickle, "REVERSE_NAME_MAPPING")
	if st.name_mapping_3to2.IsNULL() {
		return false
	}
	if !PyDict_CheckExact(st.name_mapping_3to2) {
		PyErr_Format(ts, PyExc_RuntimeError,
			"_compat_pickle.REVERSE_NAME_MAPPING should be a dict, not %.200s",
			Py_TYPE(st.name_mapping_3to2).TpName)
		return false
	}
	st.import_mapping_3to2 = PyObject_GetAttrString(ts, compat_pickle, "REVERSE_IMPORT_MAPPING")
	if st.import_mapping_3to2.IsNULL() {
		return false
	}
	if !PyDict_CheckExact(st.import_mapping_3to2) {
		PyErr_Format(ts, PyExc_RuntimeError,
			"_compat_pickle.REVERSE_IMPORT_MAPPING should be a dict, "+
				"not %.200s", Py_TYPE(st.import_mapping_3to2).TpName)
		return false
	}

	st.codecs_encode = PyImport_ImportModuleAttrString(ts, "codecs", "encode")
	if st.codecs_encode.IsNULL() {
		return false
	}
	if !PyCallable_Check(st.codecs_encode) {
		PyErr_Format(ts, PyExc_RuntimeError,
			"codecs.encode should be a callable, not %.200s",
			Py_TYPE(st.codecs_encode).TpName)
		return false
	}

	st.partial = PyImport_ImportModuleAttrString(ts, "functools", "partial")
	if st.partial.IsNULL() {
		return false
	}

	return true
}

// _pickle_get_state returns the state of the _pickle module of the
// interpreter of ts, making it the first time with the exceptions and the
// tables, which _pickle_exec makes in C. orochi: see the header.
func _pickle_get_state(ts *ThreadState) *PickleState {
	interp := ts.interp
	if state := interp.pickleState; state != nil {
		return state
	}
	state := &PickleState{
		Pickler_Type:           typeValue(&PyPickler_Type),
		Unpickler_Type:         typeValue(&PyUnpickler_Type),
		PicklerMemoProxyType:   typeValue(&PyPicklerMemoProxy_Type),
		UnpicklerMemoProxyType: typeValue(&PyUnpicklerMemoProxy_Type),
	}

	/* Initialize the exceptions. */
	state.PickleError = asType(PyErr_NewException(ts, "_pickle.PickleError", NULL, nil))
	if state.PickleError == nil {
		// orochi: C makes the state when the module is imported; here a method
		// of a static type can be the first to need it. The caller fails with
		// the exception that making the class raised, and the next one tries
		// again.
		return nil
	}
	state.PicklingError = asType(PyErr_NewException(ts, "_pickle.PicklingError", typeValue(state.PickleError), nil))
	if state.PicklingError == nil {
		return nil
	}
	state.UnpicklingError = asType(PyErr_NewException(ts, "_pickle.UnpicklingError", typeValue(state.PickleError), nil))
	if state.UnpicklingError == nil {
		return nil
	}
	if !_pickle_initState(ts, state) {
		return nil
	}

	if prev := interp.pickleState; prev != nil {
		// Another thread made the state first.
		return prev
	}
	interp.pickleState = state
	return state
}

/* Helper for calling a function with a single argument quickly.

   This function steals the reference of the given argument. */

// _Pickle_FastCall calls func with the single argument obj (orochi:
// reference counting is gone).
func _Pickle_FastCall(ts *ThreadState, fun, obj Value) Value {
	return PyObject_CallOneArg(ts, fun, obj)
}

/*************************************************************************/

/* Internal data type used as the unpickling stack. */

// Pdata is the unpickling stack (orochi: a Go struct, see the header;
// len(data) is C's Py_SIZE).
type Pdata struct {
	data      []Value
	markSet   bool /* is MARK set? */
	fence     int  /* position of top MARK or 0 */
	allocated int  /* number of slots in data allocated */
}

// Pdata_New returns a new Pdata.
func Pdata_New() *Pdata {
	return &Pdata{
		data:      make([]Value, 0, 8),
		markSet:   false,
		fence:     0,
		allocated: 8,
	}
}

/* Retain only the initial clearto items.  If clearto >= the current
 * number of items, this is a (non-erroneous) NOP.
 */

// Pdata_clear retains only the initial clearto items of self.
func Pdata_clear(self *Pdata, clearto int) {
	// assert(clearto >= self.fence)
	if clearto >= len(self.data) {
		return
	}
	clearValues(self.data[clearto:])
	self.data = self.data[:clearto]
}

// clearValues drops the references of items (orochi: so that the memory
// the slice no longer holds does not keep them alive).
func clearValues(items []Value) { clear(items) }

// Pdata_grow grows the allocated memory of self.
func Pdata_grow(self *Pdata) {
	allocated := self.allocated
	newAllocated := (allocated >> 3) + 6 + allocated
	if newAllocated <= cap(self.data) {
		// orochi: the memory of a recycled stack (unpicklerSpare) has room,
		// as when realloc grows a block in place.
		self.allocated = newAllocated
		return
	}
	data := make([]Value, len(self.data), newAllocated)
	copy(data, self.data)
	self.data = data
	self.allocated = newAllocated
}

// unpicklerLookEach is the most bytes of opcodes between two looks at the bounds.
const unpicklerLookEach = 1024

// unpickler_look lets load read the next unpicklerLookEach bytes of the input,
// each of which is one opcode at most. It checks the bounds of ts for those read
// before, and makes room in the stack for the next ones, each of which pushes one
// object at most: a large stack asks for its memory here and not in Pdata_push. It
// returns -1 with an exception set.
func unpickler_look(ts *ThreadState, self *UnpicklerObject) int {
	if self.looked >= unpicklerLookEach {
		self.looked = 0
		if _PyIter_CheckBounds(ts, unpicklerLookEach) != 0 {
			return -1
		}
	}
	self.lookEnd = min(self.inputLen, self.nextReadIdx+unpicklerLookEach)
	self.looked += self.lookEnd - self.nextReadIdx
	stack := self.stack
	need := len(stack.data) + unpicklerLookEach
	if need <= stack.allocated || need*sizeofValue < memLargeAlloc {
		return 0
	}
	size := max(need, stack.allocated+stack.allocated/2)
	if size > cap(stack.data) {
		if largeRefused(ts, size*sizeofValue) {
			return -1
		}
		data := make([]Value, len(stack.data), size)
		copy(data, stack.data)
		stack.data = data
	}
	stack.allocated = size
	return 0
}

// Pdata_stack_underflow raises the UnpicklingError of a stack underflow.
func Pdata_stack_underflow(ts *ThreadState, st *PickleState, self *Pdata) int {
	if self.markSet {
		PyErr_SetString(ts, st.UnpicklingError, "unexpected MARK found")
	} else {
		PyErr_SetString(ts, st.UnpicklingError, "unpickling stack underflow")
	}
	return -1
}

// Pdata_pop pops the topmost element of self. On stack underflow,
// UnpicklingError is raised and the result is NULL.
func Pdata_pop(ts *ThreadState, st *PickleState, self *Pdata) Value {
	if len(self.data) <= self.fence {
		Pdata_stack_underflow(ts, st, self)
		return NULL
	}
	top := self.data[len(self.data)-1]
	self.data[len(self.data)-1] = NULL
	self.data = self.data[:len(self.data)-1]
	return top
}

// Pdata_push pushes obj on self, growing it if needed.
func Pdata_push(self *Pdata, obj Value) {
	n := len(self.data)
	if n >= self.allocated {
		Pdata_grow(self)
	}
	self.data = self.data[:n+1] // there is room for allocated items
	self.data[n] = obj
}

// Pdata_poptuple_error raises the error of Pdata_poptuple, unless it is the
// MemoryError that is set.
func Pdata_poptuple_error(ts *ThreadState, st *PickleState, self *Pdata, start int) {
	if start < self.fence {
		Pdata_stack_underflow(ts, st, self)
	}
}

// Pdata_poptuple returns a tuple of the items of self from start on,
// which it pops. On stack underflow, UnpicklingError is raised and the
// result is nil.
func Pdata_poptuple(ts *ThreadState, st *PickleState, self *Pdata, start int) *TupleObject {
	if start < self.fence || largeRefused(ts, (len(self.data)-start)*sizeofValue) {
		Pdata_poptuple_error(ts, st, self, start)
		return nil
	}
	n := len(self.data) - start
	tuple := PyTuple_New(n)
	if tuple == nil {
		return nil
	}
	copy(tuple.ObItem, self.data[start:])
	clearValues(self.data[start:])
	self.data = self.data[:start]
	return tuple
}

// Pdata_poplist returns a list of the items of self from start on, which
// it pops.
func Pdata_poplist(self *Pdata, start int) *ListObject {
	n := len(self.data) - start
	list := PyList_New(n)
	if list == nil {
		return nil
	}
	copy(list.ObItem, self.data[start:])
	clearValues(self.data[start:])
	self.data = self.data[:start]
	return list
}

// PyMemoEntry is an entry of a PyMemoTable.
type PyMemoEntry struct {
	meKey   Value
	meValue int
}

// PyMemoTable is a custom hashtable mapping object identities to ints,
// used by the pickler for memoization.
type PyMemoTable struct {
	mtMask      int
	mtUsed      int
	mtAllocated int
	mtTable     []PyMemoEntry

	// orochi: the empty entry mtTable[missIndex] where the last search for an
	// object, that at the address missKey, ended, or 0. The pickler looks for
	// each object before it adds it; no entry has been added since, so the
	// object goes in there without a second search. An address and not a
	// pointer: it keeps nothing alive, and a later object at the same address
	// would be searched in the same way.
	missKey   uintptr
	missIndex int
}

// MT_MINSIZE is the initial size of a memo table. PERTURB_SHIFT is
// dictobject.go's, whose value is the 5 of _pickle.c's.
const MT_MINSIZE = 8

/*************************************************************************
A custom hashtable mapping void* to Python ints. This is used by the pickler
for memoization. Using a custom hashtable rather than PyDict allows us to skip
a bunch of unnecessary object creation. This makes a huge performance
difference. */

// PyMemoTable_New returns a new memo table.
func PyMemoTable_New() *PyMemoTable {
	memo := &PyMemoTable{
		mtUsed:      0,
		mtAllocated: MT_MINSIZE,
		mtMask:      MT_MINSIZE - 1,
		mtTable:     pickleNewMemoEntries(MT_MINSIZE),
	}
	return memo
}

// pickleMemoEntries recycles the entries of memo tables, by the log2 of
// their size: C frees the entries of a table when a resize replaces them
// and when the pickler goes, and its allocator gives the memory, still in
// the cache, to the next table, which C's code zeroes. orochi: the
// entries are zeroed when they come back, so that they keep no object.
var pickleMemoEntries [17]sync.Pool

// pickleNewMemoEntries returns the zeroed entries of a table of size
// entries, a power of two.
func pickleNewMemoEntries(size int) []PyMemoEntry {
	if k := bits.TrailingZeros(uint(size)); k < len(pickleMemoEntries) {
		if p, _ := pickleMemoEntries[k].Get().(*PyMemoEntry); p != nil {
			return unsafe.Slice(p, size)
		}
	}
	return make([]PyMemoEntry, size)
}

// pickleFreeMemoEntries recycles the entries of a table that no memo
// table holds any more.
func pickleFreeMemoEntries(table []PyMemoEntry) {
	if k := bits.TrailingZeros(uint(len(table))); len(table) > 0 && k < len(pickleMemoEntries) {
		clear(table)
		pickleMemoEntries[k].Put(&table[0])
	}
}

// PyMemoTable_Copy returns a copy of the memo table self. orochi: that of a
// Pickler whose __init__ never ran is NULL, which C dereferences; here its
// copy is empty.
func PyMemoTable_Copy(ts *ThreadState, self *PyMemoTable) *PyMemoTable {
	if self == nil {
		return PyMemoTable_New()
	}
	if largeRefused(ts, self.mtAllocated*int(unsafe.Sizeof(PyMemoEntry{}))) {
		return nil
	}
	new_ := &PyMemoTable{
		mtUsed:      self.mtUsed,
		mtAllocated: self.mtAllocated,
		mtMask:      self.mtMask,
		mtTable:     make([]PyMemoEntry, self.mtAllocated),
	}
	copy(new_.mtTable, self.mtTable)
	return new_
}

// PyMemoTable_Size returns the number of entries of the memo table.
func PyMemoTable_Size(self *PyMemoTable) int {
	return self.mtUsed
}

// PyMemoTable_Clear drops every entry of the memo table.
func PyMemoTable_Clear(self *PyMemoTable) {
	clear(self.mtTable)
	self.mtUsed = 0
	self.missKey = 0
}

/* Since entries cannot be deleted from this hashtable, _PyMemoTable_Lookup()
   can be considerably simpler than dictobject.c's lookdict(). */

// memoKeyPtr is the object pointer of a memo key (C's PyObject *key).
func memoKeyPtr(key Value) uintptr {
	return uintptr(unsafe.Pointer(key.O))
}

// memoKeyHash is the hash of a memo key. orochi: C takes (size_t)key >> 3,
// for objects that are 16 bytes apart. Go's allocator puts objects of one size
// side by side, a str every 64 bytes, so that the low bits of such a hash
// would be the same for all of them; the product spreads every bit of the
// address, and its high half comes down to where the mask takes the index
// from. An int or a float that a value holds in N has the same O as every
// other, and its identity is its N (Is), which the hash then also depends on.
func memoKeyHash(key Value) uintptr {
	h := (uint64(memoKeyPtr(key)) ^ key.N) * 0x9E3779B97F4A7C15
	return uintptr(h ^ h>>32)
}

// _PyMemoTable_Lookup returns the index of the entry of key in the memo
// table: of the one it has, or of the empty one it would go in.
func _PyMemoTable_Lookup(self *PyMemoTable, key Value) int {
	table := self.mtTable
	mask := uintptr(len(table) - 1) // self.mtMask
	hash := memoKeyHash(key)

	i := hash & mask
	if i >= uintptr(len(table)) {
		return 0 // never: a table is not empty
	}
	if entry := &table[i]; entry.meKey.IsNULL() || Is(entry.meKey, key) {
		return int(i)
	}

	for perturb := hash; ; perturb >>= PERTURB_SHIFT {
		i = (i << 2) + i + perturb + 1
		if entry := &table[i&mask]; entry.meKey.IsNULL() || Is(entry.meKey, key) {
			return int(i & mask)
		}
	}
}

/* Returns -1 on failure, 0 on success. */

// _PyMemoTable_ResizeTable resizes the memo table to at least min_size.
func _PyMemoTable_ResizeTable(ts *ThreadState, self *PyMemoTable, minSize int) int {
	newSize := MT_MINSIZE

	/* Find the smallest valid table size >= min_size. */
	for newSize < minSize {
		newSize <<= 1
	}

	/* Allocate new table. */
	if largeRefused(ts, newSize*int(unsafe.Sizeof(PyMemoEntry{}))) {
		return -1
	}
	oldtable := self.mtTable
	self.mtTable = pickleNewMemoEntries(newSize)
	self.mtAllocated = newSize
	self.mtMask = newSize - 1
	self.missKey = 0

	/* Copy entries from the old table. */
	toProcess := self.mtUsed
	for i := 0; toProcess > 0; i++ {
		oldentry := &oldtable[i]
		if !oldentry.meKey.IsNULL() {
			toProcess--
			newentry := &self.mtTable[_PyMemoTable_Lookup(self, oldentry.meKey)]
			newentry.meKey = oldentry.meKey
			newentry.meValue = oldentry.meValue
		}
	}

	/* Deallocate the old table. */
	pickleFreeMemoEntries(oldtable)
	return 0
}

/* Returns NULL on failure, a pointer to the value otherwise. */

// PyMemoTable_Get returns the value of key in the memo table, or -1 if it
// has none.
func PyMemoTable_Get(self *PyMemoTable, key Value) (int, bool) {
	i := _PyMemoTable_Lookup(self, key)
	entry := &self.mtTable[i]
	if entry.meKey.IsNULL() {
		if key.N == 0 {
			self.missKey, self.missIndex = memoKeyPtr(key), i
		}
		return 0, false
	}
	return entry.meValue, true
}

/* Returns -1 on failure, 0 on success. */

// PyMemoTable_Set sets the value of key in the memo table.
func PyMemoTable_Set(ts *ThreadState, self *PyMemoTable, key Value, value int) int {
	var entry *PyMemoEntry
	if self.missKey == memoKeyPtr(key) && key.N == 0 {
		entry = &self.mtTable[self.missIndex]
	} else {
		entry = &self.mtTable[_PyMemoTable_Lookup(self, key)]
		if !entry.meKey.IsNULL() {
			entry.meValue = value
			return 0
		}
	}
	self.missKey = 0
	entry.meKey = key
	entry.meValue = value
	self.mtUsed++

	/* If we added a key, we can safely resize. Otherwise just return!
	 * If used >= 2/3 size, adjust size. Normally, this quaduples the size.
	 *
	 * Quadrupling the size improves average table sparseness
	 * (reducing collisions) at the cost of some memory. It also halves
	 * the number of expensive resize operations in a growing memo table.
	 *
	 * Very large memo tables (over 50K items) use doubling instead.
	 * This may help applications with severe memory constraints.
	 */
	if self.mtUsed*3 < self.mtAllocated*2 {
		return 0
	}
	desiredSize := 4 * self.mtUsed
	if self.mtUsed > 50000 {
		desiredSize = 2 * self.mtUsed
	}
	if _PyMemoTable_ResizeTable(ts, self, desiredSize) < 0 {
		// orochi: the key goes out again, as a table without an empty entry
		// would have no end for a search.
		*entry = PyMemoEntry{}
		self.mtUsed--
		return -1
	}
	return 0
}

// PicklerObject is a _pickle.Pickler.
type PicklerObject struct {
	Object
	memo *PyMemoTable /* Memo table, keep track of the seen
	   objects to support self-referential objects
	   pickling. */
	persistentID     Value /* persistent_id() method, can be NULL */
	persistentIDAttr Value /* instance attribute, can be NULL */
	dispatchTable    Value /* private dispatch_table, can be NULL */
	reducerOverride  Value /* hook for invoking user-defined callbacks
	   instead of save_global when pickling
	   functions and classes*/
	write        Value  /* write() method of the output stream. */
	outputBuffer []byte /* Write into a local byte buffer before
	   flushing to the stream. orochi: a []byte in
	   place of C's bytes object. */
	outputLen    int /* Length of output_buffer. */
	maxOutputLen int /* Allocation size of output_buffer. orochi: outputBuffer
	   can be shorter (_Pickler_ClearBuffer). */
	proto      int  /* Pickle protocol number, >= 0 */
	bin        int  /* Boolean, true if proto > 0 */
	framing    bool /* True when framing is enabled, proto >= 4 */
	frameStart int  /* Position in output_buffer where the
	   current frame begins. -1 if there
	   is no frame currently open. */
	bufSize int /* Size of the current buffered pickle data */
	fast    int /* Enable fast mode if set to a true value.
	   The fast mode disable the usage of memo,
	   therefore speeding the pickling process by
	   not generating superfluous PUT opcodes. It
	   should not be used if with self-referential
	   objects. */
	fastNesting int
	fixImports  bool /* Indicate whether Pickler should fix
	   the name of globals for Python 2.x. */
	running        bool /* True when a method of Pickler is executing. */
	fastMemo       Value
	bufferCallback Value /* Callback for out-of-band buffers, or NULL */
}

// PicklerObject_CAST returns the Pickler op refers to.
func PicklerObject_CAST(op Value) *PicklerObject { return cast[PicklerObject](op.O) }

// UnpicklerObject is a _pickle.Unpickler.
type UnpicklerObject struct {
	Object
	// orochi: leaked is set when a readinto() of the file has kept something
	// that can write to the memory it was given (_Unpickler_ReadIntoFromFile).
	leaked bool

	stack *Pdata /* Pickle data stack, store unpickled objects. */

	/* The unpickler memo is just an array of Values. Using a dict
	   is unnecessary, since the keys usually are contiguous ints. */
	memo     []Value
	memoSize int   /* Capacity of the memo array */
	memoLen  int   /* Number of objects in the memo */
	memoDict Value /* The backup memo dict for non-continuous keys. */

	persistentLoad     Value /* persistent_load() method, can be NULL. */
	persistentLoadAttr Value /* instance attribute, can be NULL. */

	buffer      Py_buffer
	inputBuffer []byte
	inputLen    int
	// orochi: load reads its opcodes from the input before lookEnd, at most
	// inputLen, and then calls unpickler_look; looked counts the bytes before
	// lookEnd since the last check of the bounds.
	lookEnd       int
	looked        int
	nextReadIdx   int
	prefetchedIdx int /* index of first prefetched byte */

	/* PEP 3154 frame enforcement: while a frame is being read, frameEnd
	   is its end offset in the input and inputLen is capped at it;
	   savedInputLen holds the real inputLen, which EndFrame restores.
	   frameEnd is -1 outside a frame. */
	frameEnd      int
	savedInputLen int

	read     Value /* read() method of the input stream. */
	readinto Value /* readinto() method of the input stream. */
	readline Value /* readline() method of the input stream. */
	peek     Value /* peek() method of the input stream, or NULL */
	buffers  Value /* iterable of out-of-band buffers, or NULL */

	encoding string /* Name of the encoding to be used for
	   decoding strings pickled using Python
	   2.x. The default value is "ASCII" */
	errors string /* Name of errors handling scheme to used when
	   decoding strings. The default value is
	   "strict". */
	marks []int /* Mark stack, used for unpickling container
	   objects. */
	// spare is the unpicklerSpare whose memory the unpickler of load or
	// loads took.
	spare     *unpicklerSpare
	numMarks  int /* Number of marks in the mark stack. */
	marksSize int /* Current allocated size of the mark stack. */
	// inputLineSize is the size of the copy of the last line that C keeps in
	// input_line, for __sizeof__, or 0. orochi: C takes its strlen, which is
	// less when the line has a null character.
	inputLineSize int
	proto         int  /* Protocol of the pickle loaded. */
	fixImports    bool /* Indicate whether Unpickler should fix
	   the name of globals pickled by Python 2.x. */
	running bool /* True when a method of Unpickler is executing. */
}

// UnpicklerObject_CAST returns the Unpickler op refers to.
func UnpicklerObject_CAST(op Value) *UnpicklerObject { return cast[UnpicklerObject](op.O) }

// PicklerMemoProxyObject is a _pickle.PicklerMemoProxy.
type PicklerMemoProxyObject struct {
	Object
	pickler Value /* Pickler whose memo table we're proxying. */
}

// PicklerMemoProxyObject_CAST returns the PicklerMemoProxy op refers to.
func PicklerMemoProxyObject_CAST(op Value) *PicklerMemoProxyObject {
	return cast[PicklerMemoProxyObject](op.O)
}

// UnpicklerMemoProxyObject is a _pickle.UnpicklerMemoProxy.
type UnpicklerMemoProxyObject struct {
	Object
	unpickler Value
}

// UnpicklerMemoProxyObject_CAST returns the UnpicklerMemoProxy op refers
// to.
func UnpicklerMemoProxyObject_CAST(op Value) *UnpicklerMemoProxyObject {
	return cast[UnpicklerMemoProxyObject](op.O)
}

/* Forward declarations of the types. */

// PyPickler_Type is _pickle.Pickler.
var PyPickler_Type TypeObject

// PyUnpickler_Type is _pickle.Unpickler.
var PyUnpickler_Type TypeObject

// PyPicklerMemoProxy_Type is _pickle.PicklerMemoProxy.
var PyPicklerMemoProxy_Type TypeObject

// PyUnpicklerMemoProxy_Type is _pickle.UnpicklerMemoProxy.
var PyUnpicklerMemoProxy_Type TypeObject

/*************************************************************************/

// _Pickler_ClearBuffer resets the output buffer of self.
func _Pickler_ClearBuffer(self *PicklerObject) {
	// orochi: C allocates maxOutputLen bytes, as much as the largest pickle of
	// self has needed. The buffer of the pool can be smaller; it grows then
	// (_Pickler_Write). It is never larger. A Pickler whose __init__ failed
	// has no maxOutputLen yet.
	self.maxOutputLen = max(self.maxOutputLen, WRITE_BUF_SIZE)
	buf := pickleGetOutputBuf()
	self.outputBuffer = buf[:min(len(buf), self.maxOutputLen)]
	self.outputLen = 0
	self.frameStart = -1
}

// _write_size64 writes the 8 little-endian bytes of value at out.
func _write_size64(out []byte, value uint64) {
	var i uint
	for i = 0; i < 8; i++ {
		out[i] = byte((value >> (8 * i)) & 0xff)
	}
}

// _Pickler_CommitFrame commits the current frame of self, writing its
// header or removing it when the frame is too small.
func _Pickler_CommitFrame(self *PicklerObject) {
	if !self.framing || self.frameStart == -1 {
		return
	}
	frameLen := self.outputLen - self.frameStart - FRAME_HEADER_SIZE
	qdata := self.outputBuffer[self.frameStart:]
	if frameLen >= FRAME_SIZE_MIN {
		qdata[0] = opFRAME
		_write_size64(qdata[1:], uint64(frameLen))
	} else {
		copy(qdata, qdata[FRAME_HEADER_SIZE:FRAME_HEADER_SIZE+frameLen])
		self.outputLen -= FRAME_HEADER_SIZE
	}
	self.frameStart = -1
}

// _Pickler_GetString returns the output of self as a bytes object and
// drops the buffer.
func _Pickler_GetString(ts *ThreadState, self *PicklerObject) Value {
	_Pickler_CommitFrame(self)

	output := self.outputBuffer[:self.outputLen]
	buffer := self.outputBuffer
	self.outputBuffer = nil
	/* Resize down to exact size (orochi: the bytes object is made of the
	   exact size) */
	if largeRefused(ts, len(output)) {
		return NULL
	}
	result := bytesCopy(output)
	picklePutOutputBuf(buffer)
	return result
}

// _Pickler_FlushToFile writes the output buffer of self to its file.
func _Pickler_FlushToFile(ts *ThreadState, self *PicklerObject) int {
	var result Value

	// assert(self.write != NULL)

	/* This will commit the frame first */
	output := _Pickler_GetString(ts, self)
	if output.IsNULL() {
		return -1
	}

	result = _Pickle_FastCall(ts, self.write, output)
	if result.IsNULL() {
		return -1
	}
	return 0
}

// _Pickler_OpcodeBoundary commits and flushes a frame that has reached
// the target size.
func _Pickler_OpcodeBoundary(ts *ThreadState, self *PicklerObject) int {
	if !self.framing || self.frameStart == -1 {
		return 0
	}
	frameLen := self.outputLen - self.frameStart - FRAME_HEADER_SIZE
	if frameLen >= FRAME_SIZE_TARGET {
		_Pickler_CommitFrame(self)
		/* Flush the content of the committed frame to the underlying
		 * file and reuse the pickler buffer for the next frame so as
		 * to limit memory usage when dumping large complex objects to
		 * a file.
		 *
		 * self->write is NULL when called via dumps.
		 */
		if !self.write.IsNULL() {
			if _Pickler_FlushToFile(ts, self) < 0 {
				return -1
			}
			_Pickler_ClearBuffer(self)
		}
	}
	return 0
}

// pickleOutputBufPool recycles the WRITE_BUF_SIZE output buffers of
// picklers. The buffers hold no object references, and their contents are
// copied out before reuse, so sharing them is not observable.
var pickleOutputBufPool = sync.Pool{
	New: func() any {
		return make([]byte, WRITE_BUF_SIZE)
	},
}

// pickleGetOutputBuf returns an output buffer of at least WRITE_BUF_SIZE
// bytes.
func pickleGetOutputBuf() []byte {
	return pickleOutputBufPool.Get().([]byte)
}

// picklePutOutputBuf recycles the output buffer b.
func picklePutOutputBuf(b []byte) {
	if cap(b) >= WRITE_BUF_SIZE && cap(b) < 1<<20 {
		pickleOutputBufPool.Put(b[:cap(b)])
	}
}

// _Pickler_Write writes the data_len bytes of s to the output buffer of
// self. It returns the number of bytes written, or -1 with an exception
// set.
func _Pickler_Write(ts *ThreadState, self *PicklerObject, s []byte) int {
	dataLen := len(s)

	needNewFrame := self.framing && self.frameStart == -1

	n := dataLen
	if needNewFrame {
		n = dataLen + FRAME_HEADER_SIZE
	}

	required := self.outputLen + n
	if required > len(self.outputBuffer) {
		/* Make place in buffer for the pickle chunk */
		size := (self.outputLen + n) / 2 * 3
		if largeRefused(ts, size) {
			return -1
		}
		if required > self.maxOutputLen {
			self.maxOutputLen = size
		}
		newBuffer := make([]byte, min(size, self.maxOutputLen))
		copy(newBuffer, self.outputBuffer[:self.outputLen])
		self.outputBuffer = newBuffer
	}
	buffer := self.outputBuffer
	if needNewFrame {
		/* Setup new frame */
		frameStart := self.outputLen
		self.frameStart = frameStart
		for i := 0; i < FRAME_HEADER_SIZE; i++ {
			/* Write an invalid value, for debugging */
			buffer[frameStart+i] = 0xFE
		}
		self.outputLen += FRAME_HEADER_SIZE
	}
	if dataLen < 8 {
		/* This is faster than memcpy when the string is short. */
		out := buffer[self.outputLen : self.outputLen+dataLen]
		for i := range out {
			out[i] = s[i]
		}
	} else {
		copy(buffer[self.outputLen:], s)
	}
	self.outputLen += dataLen
	return dataLen
}

// The writes below are orochi's. C's compiler puts _Pickler_Write into its
// callers, where the size is a constant and the memcpy a store or two; Go
// calls it and copies in a loop. Most writes are an opcode of a byte or a few
// bytes into a frame that has begun and a buffer that has room: those are done
// in place, everything else by _Pickler_Write.

// pickleHasRoom reports whether the next n bytes can be written in place.
func pickleHasRoom(self *PicklerObject, n int) bool {
	return n <= len(self.outputBuffer)-self.outputLen && (self.frameStart != -1 || !self.framing)
}

// pickleWriteOp writes the opcode op. It returns -1 with an exception set.
func pickleWriteOp(ts *ThreadState, self *PicklerObject, op byte) int {
	if n := self.outputLen; pickleHasRoom(self, 1) {
		self.outputBuffer[n] = op
		self.outputLen = n + 1
		return 0
	}
	return pickleWriteOpSlow(ts, self, op)
}

// pickleWriteOpSlow is pickleWriteOp when a frame has to begin or the buffer
// to grow.
func pickleWriteOpSlow(ts *ThreadState, self *PicklerObject, op byte) int {
	return min(_Pickler_Write(ts, self, []byte{op}), 0)
}

// _Pickler_New returns a new Pickler.
func _Pickler_New(ts *ThreadState) *PicklerObject {
	memo := PyMemoTable_New()

	const maxOutputLen = WRITE_BUF_SIZE
	outputBuffer := pickleGetOutputBuf()

	selfv := PyType_GenericAlloc(ts, &PyPickler_Type, 0)
	if selfv.IsNULL() {
		return nil
	}
	self := PicklerObject_CAST(selfv)

	self.memo = memo
	self.outputBuffer = outputBuffer[:maxOutputLen]
	self.outputLen = 0
	self.maxOutputLen = maxOutputLen
	self.proto = 0
	self.bin = 0
	self.framing = false
	self.frameStart = -1
	self.bufSize = 0
	self.fast = 0
	self.fastNesting = 0
	self.fixImports = false
	self.running = false

	return self
}

// _Pickler_SetProtocol sets the protocol of self. It returns -1 (with an
// exception set) on failure, 0 on success.
func _Pickler_SetProtocol(ts *ThreadState, self *PicklerObject, protocol Value, fixImports bool) int {
	var proto int64

	if Is(protocol, Py_None) {
		proto = DEFAULT_PROTOCOL
	} else {
		proto = PyLong_AsLong(ts, protocol)
		if proto < 0 {
			if proto == -1 && PyErr_Occurred(ts) != nil {
				return -1
			}
			proto = HIGHEST_PROTOCOL
		} else if proto > HIGHEST_PROTOCOL {
			PyErr_Format(ts, PyExc_ValueError, "pickle protocol must be <= %d",
				HIGHEST_PROTOCOL)
			return -1
		}
	}
	self.proto = int(proto)
	self.bin = boolInt(proto > 0)
	self.fixImports = fixImports && proto < 3
	return 0
}

/* Returns -1 (with an exception set) on failure, 0 on success. This may
   be called once on a freshly created Pickler. */

// _Pickler_SetOutputStream sets the write method of self from file.
func _Pickler_SetOutputStream(ts *ThreadState, self *PicklerObject, file Value) int {
	// assert(file != NULL)
	var write Value
	if PyObject_GetOptionalAttr(ts, file, _Py_ID.write.value(), &write) < 0 {
		return -1
	}
	if write.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError,
			"file must have a 'write' attribute")
		return -1
	}
	self.write = write

	return 0
}

// _Pickler_SetBufferCallback sets the buffer_callback of self.
func _Pickler_SetBufferCallback(ts *ThreadState, self *PicklerObject, bufferCallback Value) int {
	if Is(bufferCallback, Py_None) {
		bufferCallback = NULL
	}
	if !bufferCallback.IsNULL() && self.proto < 5 {
		PyErr_SetString(ts, PyExc_ValueError,
			"buffer_callback needs protocol >= 5")
		return -1
	}

	self.bufferCallback = bufferCallback
	return 0
}

/* Returns the size of the input on success, -1 on failure. This takes its
   own reference to `input`. */

// _Unpickler_SetStringInput sets the input of self to the buffer of
// input.
func _Unpickler_SetStringInput(ts *ThreadState, self *UnpicklerObject, input Value) int {
	if !self.buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &self.buffer)
	}
	if PyObject_GetBuffer(ts, input, &self.buffer, PyBUF_CONTIG_RO) < 0 {
		// orochi: C keeps the pointer into the buffer released above, and
		// the next load() reads the memory of an mmap that is closed since.
		_Unpickler_DropInput(self)
		return -1
	}
	self.inputBuffer = self.buffer.Buf[:self.buffer.Len]
	self.inputLen = self.buffer.Len
	self.lookEnd = 0
	self.nextReadIdx = 0
	self.prefetchedIdx = self.inputLen
	self.frameEnd = -1
	return self.inputLen
}

// _Unpickler_ReleaseInput releases the buffer of an input that is read to
// its end. orochi: C keeps it until the Unpickler reads again or is freed,
// which is at once for pickle.Unpickler(file).load(). Nothing frees it here,
// so that a bytearray that file.read() returned could never change its size
// again.
func _Unpickler_ReleaseInput(ts *ThreadState, self *UnpicklerObject) {
	if self.buffer.Obj.IsNULL() || PyBytes_CheckExact(self.buffer.Obj) || self.nextReadIdx != self.inputLen ||
		self.frameEnd >= 0 && self.savedInputLen != self.inputLen {
		return
	}
	if self.prefetchedIdx < self.nextReadIdx {
		// The next read skips these bytes of peek() in the file first.
		return
	}
	_Unpickler_DropInput(self)
	PyBuffer_Release(ts, &self.buffer)
}

// _Unpickler_DropInput makes the input of self empty.
func _Unpickler_DropInput(self *UnpicklerObject) {
	self.inputBuffer = nil
	self.inputLen = 0
	self.lookEnd = 0
	self.nextReadIdx = 0
	self.prefetchedIdx = 0
	self.frameEnd = -1
	self.savedInputLen = 0
}

// bad_readline raises the UnpicklingError of a truncated input.
func bad_readline(ts *ThreadState, st *PickleState) int {
	PyErr_SetString(ts, st.UnpicklingError, "pickle data was truncated")
	return -1
}

// _Unpickler_EndFrame ends the current frame of self: inputLen is
// restored to what it was before the frame capped it.
func _Unpickler_EndFrame(self *UnpicklerObject) {
	// assert(self.frameEnd >= 0)
	// assert(self.nextReadIdx == self.frameEnd)
	self.inputLen = self.savedInputLen
	self.lookEnd = 0
	self.frameEnd = -1
}

/* Reached the end of the current frame.  If straddle, the read crosses the
   frame boundary (PEP 3154) and fails; otherwise end the frame. */

// _Unpickler_LeaveFrame ends the frame of self, or raises
// "pickle exhausted before end of frame" when straddle.
func _Unpickler_LeaveFrame(ts *ThreadState, st *PickleState, self *UnpicklerObject, straddle bool) int {
	if straddle {
		PyErr_SetString(ts, st.UnpicklingError,
			"pickle exhausted before end of frame")
		return -1
	}
	_Unpickler_EndFrame(self)
	return 0
}

/* Skip any consumed data that was only prefetched using peek() */

// _Unpickler_SkipConsumed skips the consumed prefetched data of self.
func _Unpickler_SkipConsumed(ts *ThreadState, self *UnpicklerObject) int {
	consumed := self.nextReadIdx - self.prefetchedIdx
	if consumed <= 0 {
		return 0
	}

	// assert(self.peek)
	/* This makes a useless copy... */
	r := PyObject_CallOneArg(ts, self.read, PyLong_FromSsize_t(consumed))
	if r.IsNULL() {
		return -1
	}

	self.prefetchedIdx = self.nextReadIdx
	return 0
}

const READ_WHOLE_LINE = -1

/* If reading from a file, we need to only pull the bytes we need, since there
   may be multiple pickle objects arranged contiguously in the same input
   buffer.

   If `n` is READ_WHOLE_LINE, read a whole line. Otherwise, read up to `n`
   bytes from the input stream/buffer.

   Update the unpickler's input buffer with the newly-read data. Returns -1 on
   failure; on success, returns the number of bytes read from the file.

   On success, self->input_len will be 0; this is intentional so that when
   unpickling from a file, the "we've run out of data" code paths will trigger,
   causing the Unpickler to go back to the file for more data. Use the returned
   size to tell you how much data you can process. */

// _Unpickler_ReadFromFile reads n bytes (or a whole line) from the file
// of self into its input buffer.
func _Unpickler_ReadFromFile(ts *ThreadState, st *PickleState, self *UnpicklerObject, n int) int {
	var data Value

	// assert(self.read != NULL)

	// orochi: a read that is a builtin function can go on without end, and the
	// loop over the opcodes has no other check.
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return -1
	}
	if _Unpickler_SkipConsumed(ts, self) < 0 {
		return -1
	}

	if n == READ_WHOLE_LINE {
		data = PyObject_CallNoArgs(ts, self.readline)
	} else {
		/* Prefetch some data without advancing the file pointer, if possible */
		if !self.peek.IsNULL() && n < PREFETCH {
			data = _Pickle_FastCall(ts, self.peek, PyLong_FromSsize_t(PREFETCH))
			if data.IsNULL() {
				if !PyErr_ExceptionMatches(ts, PyExc_NotImplementedError) {
					return -1
				}
				/* peek() is probably not supported by the given file object */
				PyErr_Clear(ts)
				self.peek = NULL
			} else {
				readSize := _Unpickler_SetStringInput(ts, self, data)
				if readSize < 0 {
					return -1
				}

				self.prefetchedIdx = 0
				if n <= readSize {
					return n
				}
			}
		}
		cursize := min(n, MIN_READ_BUF_SIZE)
		data = _Pickle_FastCall(ts, self.read, PyLong_FromSsize_t(cursize))
		if data.IsNULL() {
			return -1
		}
		// orochi: the bytes check of C's _PyBytes_Resize happens in
		// SetStringInput when there is no resize; a non-bytes here skips
		// to the same error there.
		for cursize < n && PyBytes_Check(data) {
			prevsize := cursize
			// geometrically double the chunk size to avoid CPU DoS
			cursize += min(cursize, n-cursize)
			if _PyBytes_Resize(ts, &data, cursize) < 0 {
				return -1
			}
			if _Unpickler_ReadIntoFromFile(ts, st, self,
				bytesData(data)[prevsize:cursize], cursize-prevsize) < 0 {
				return -1
			}
		}
	}
	if data.IsNULL() {
		return -1
	}

	readSize := _Unpickler_SetStringInput(ts, self, data)
	return readSize
}

/* Don't call it directly: use _Unpickler_Read() */

// _Unpickler_ReadImpl is the slow path of _Unpickler_Read: it reads n
// bytes from the file of self.
func _Unpickler_ReadImpl(ts *ThreadState, self *UnpicklerObject, st *PickleState, n int) ([]byte, int) {
	if self.nextReadIdx+n < 0 { // overflow check, as C's maxSsize comparison
		PyErr_SetString(ts, st.UnpicklingError,
			"read would overflow (invalid bytecode)")
		return nil, -1
	}

	if self.frameEnd >= 0 {
		if _Unpickler_LeaveFrame(ts, st, self,
			self.nextReadIdx < self.frameEnd) < 0 {
			return nil, -1
		}
		/* Frame ended; the read may now be satisfied from the buffer. */
		if n <= self.inputLen-self.nextReadIdx {
			s := self.inputBuffer[self.nextReadIdx:]
			self.nextReadIdx += n
			return s[:n], n
		}
	}

	/* This case is handled by the _Unpickler_Read() macro for efficiency */
	// assert(self.nextReadIdx + n > self.inputLen)

	if self.read.IsNULL() {
		return nil, bad_readline(ts, st)
	}

	/* Extend the buffer to satisfy desired size */
	numRead := _Unpickler_ReadFromFile(ts, st, self, n)
	if numRead < 0 {
		return nil, -1
	}
	if numRead < n {
		return nil, bad_readline(ts, st)
	}
	self.nextReadIdx = n
	return self.inputBuffer[:n], n
}

/* Read `n` bytes from the unpickler's data source, storing the result in `buf`.
 *
 * This should only be used for non-small data reads where potentially
 * avoiding a copy is beneficial.  This method does not try to prefetch
 * more data into the input buffer.
 *
 * _Unpickler_Read() is recommended in most cases.
 */

// _Unpickler_Read reads n bytes of the input of self. It returns the
// bytes, which share the memory of the input, and n, or nil and -1 with
// an exception set.
func _Unpickler_Read(ts *ThreadState, self *UnpicklerObject, st *PickleState, n int) ([]byte, int) {
	if i := self.nextReadIdx; n <= self.inputLen-i {
		self.nextReadIdx = i + n
		return self.inputBuffer[i : i+n], n
	}
	return _Unpickler_ReadImpl(ts, self, st, n)
}

// _Unpickler_ReadInto reads n bytes of the input of self into buf.
func _Unpickler_ReadInto(ts *ThreadState, st *PickleState, self *UnpicklerObject, buf []byte, n int) int {
	// assert(n != READ_WHOLE_LINE)

	/* Read from available buffer data, if any */
	inBuffer := self.inputLen - self.nextReadIdx
	if inBuffer > 0 {
		toRead := min(inBuffer, n)
		copy(buf, self.inputBuffer[self.nextReadIdx:self.nextReadIdx+toRead])
		self.nextReadIdx += toRead
		buf = buf[toRead:]
		n -= toRead
		if n == 0 {
			/* Entire read was satisfied from buffer */
			return n
		}
	}

	if self.frameEnd >= 0 {
		/* inBuffer > 0 is nextReadIdx < frameEnd on entry: frame data was
		   consumed above, so the read crosses the frame boundary. */
		if _Unpickler_LeaveFrame(ts, st, self, inBuffer > 0) < 0 {
			return -1
		}
		inBuffer = self.inputLen - self.nextReadIdx
		if inBuffer > 0 {
			toRead := min(inBuffer, n)
			copy(buf, self.inputBuffer[self.nextReadIdx:self.nextReadIdx+toRead])
			self.nextReadIdx += toRead
			buf = buf[toRead:]
			n -= toRead
			if n == 0 {
				return n
			}
		}
	}

	/* Read from file */
	if self.read.IsNULL() {
		/* We're unpickling memory, this means the input is truncated */
		return bad_readline(ts, st)
	}
	if _Unpickler_SkipConsumed(ts, self) < 0 {
		return -1
	}

	return _Unpickler_ReadIntoFromFile(ts, st, self, buf, n)
}

/* Don't call it directly: use _Unpickler_ReadInto() */

// _Unpickler_ReadIntoFromFile reads n bytes from the file of self into
// buf, through its read or readinto method.
func _Unpickler_ReadIntoFromFile(ts *ThreadState, st *PickleState, self *UnpicklerObject, buf []byte, n int) int {
	if self.readinto.IsNULL() {
		/* readinto() not supported on file-like object, fall back to read()
		 * and copy into destination buffer (bpo-39681) */
		data := _Pickle_FastCall(ts, self.read, PyLong_FromSsize_t(n))
		if data.IsNULL() {
			return -1
		}
		if !PyBytes_Check(data) {
			PyErr_Format(ts, PyExc_ValueError,
				"read() returned non-bytes object (%R)",
				typeValue(Py_TYPE(data)))
			return -1
		}
		readSize := PyBytes_GET_SIZE(data)
		if readSize < n {
			return bad_readline(ts, st)
		}
		copy(buf, PyBytes_AS_STRING(data)[:n])
		return n
	}

	/* Call readinto() into user buffer */
	bufObj := memoryview_lend(ts, nil, buf, 0)
	if bufObj.IsNULL() {
		return -1
	}
	readSizeObj := _Pickle_FastCall(ts, self.readinto, bufObj)
	if !memoryview_lend_end(ts, bufObj) {
		self.leaked = true
	}
	if readSizeObj.IsNULL() {
		return -1
	}
	readSize := PyLong_AsSsize_t(ts, readSizeObj)

	if readSize < 0 {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_ValueError,
				"readinto() returned negative size")
		}
		return -1
	}
	if readSize < n {
		return bad_readline(ts, st)
	}
	return n
}

/* Read a line from the input stream/buffer. If we run off the end of the input
   before hitting \n, raise an error.

   Returns the number of chars read, or -1 on failure. */

// _Unpickler_Readline reads a line of the input of self. It returns the
// line, with its newline, which shares the memory of the input (orochi:
// _Unpickler_CopyLine disappears, see the header), and its length, or nil
// and -1 with an exception set.
func _Unpickler_Readline(ts *ThreadState, st *PickleState, self *UnpicklerObject) ([]byte, int) {
rescan:
	for i := self.nextReadIdx; i < self.inputLen; i++ {
		if self.inputBuffer[i] == '\n' {
			lineStart := self.inputBuffer[self.nextReadIdx:]
			numRead := i - self.nextReadIdx + 1
			self.nextReadIdx = i + 1
			self.inputLineSize = numRead + 1
			return lineStart[:numRead], numRead
		}
	}
	if self.frameEnd >= 0 {
		if _Unpickler_LeaveFrame(ts, st, self,
			self.nextReadIdx < self.frameEnd) < 0 {
			return nil, -1
		}
		/* Frame ended; continue the line past its end. */
		goto rescan
	}
	if self.read.IsNULL() {
		return nil, bad_readline(ts, st)
	}

	numRead := _Unpickler_ReadFromFile(ts, st, self, READ_WHOLE_LINE)
	if numRead < 0 {
		return nil, -1
	}
	if numRead == 0 || self.inputBuffer[numRead-1] != '\n' {
		return nil, bad_readline(ts, st)
	}
	self.nextReadIdx = numRead
	self.inputLineSize = numRead + 1
	return self.inputBuffer[:numRead], numRead
}

/* Returns -1 (with an exception set) on failure, 0 on success. The memo array
   will be modified in place. */

// _Unpickler_ResizeMemoList grows the memo array of self to new_size.
func _Unpickler_ResizeMemoList(self *UnpicklerObject, newSize int) {
	// assert(newSize > self.memoSize)
	if newSize <= cap(self.memo) {
		// orochi: the memory of a recycled memo (unpicklerSpare) has room,
		// as when realloc grows a block in place; C clears the new part.
		self.memo = self.memo[:newSize]
		clearValues(self.memo[self.memoSize:])
		self.memoSize = newSize
		return
	}
	memoNew := make([]Value, newSize)
	copy(memoNew, self.memo)
	self.memo = memoNew
	self.memoSize = newSize
}

/* Returns NULL if idx is out of bounds. */

// _Unpickler_MemoGet returns the memo entry idx of self, with an
// "Memo value not found at index" UnpicklingError when there is none, or
// NULL with another exception. orochi: C's idx is a size_t, so a negative
// idx misses the array and the dict both, and its %zd error prints it
// signed; here idx stays signed, which is the same.
func _Unpickler_MemoGet(ts *ThreadState, st *PickleState, self *UnpicklerObject, idx int) Value {
	var value Value
	if idx >= 0 && idx < self.memoSize {
		value = self.memo[idx]
		if !value.IsNULL() {
			return value
		}
	}
	if !self.memoDict.IsNULL() {
		key := PyLong_FromSize_t(uint(idx))
		if key.IsNULL() {
			return NULL
		}
		if idx >= 0 && idx < self.memoSize {
			if PyDict_Pop(ts, self.memoDict, key, &value) < 0 {
				return NULL
			}
			// Migrate dict entry to array for faster future access
			self.memo[idx] = value
		} else {
			value = PyDict_GetItemWithError(ts, self.memoDict, key)
		}
		if !value.IsNULL() || PyErr_Occurred(ts) != nil {
			return value
		}
	}
	PyErr_Format(ts, st.UnpicklingError, "Memo value not found at index %zd", idx)
	return NULL
}

/* Returns -1 (with an exception set) on failure, 0 on success.
   This takes its own reference to `value`. */

// _Unpickler_MemoPut stores value at the memo index idx of self.
func _Unpickler_MemoPut(ts *ThreadState, self *UnpicklerObject, idx int, value Value) int {
	if idx >= self.memoSize {
		if idx > self.memoLen*2 {
			/* The memo keys are too sparse. Use a dict instead of
			 * a continuous array for the memo. */
			if self.memoDict.IsNULL() {
				self.memoDict = PyDict_New()
				if self.memoDict.IsNULL() {
					return -1
				}
			}
			key := PyLong_FromSize_t(uint(idx))
			if key.IsNULL() {
				return -1
			}
			if PyDict_SetItem(ts, self.memoDict, key, value) < 0 {
				return -1
			}
			return 0
		}
		// C: PyMem_RESIZE returns NULL (MemoryError) when idx*2 wraps or
		// idx*2*sizeof(PyObject *) overflows.
		const valueSize = int(unsafe.Sizeof(Value{}))
		if idx > maxSsize/(2*valueSize) || allocTooLarge(idx*2*valueSize) {
			PyErr_NoMemory(ts)
			return -1
		}
		_Unpickler_ResizeMemoList(self, idx*2)
		// assert(idx < self.memoSize), but for idx == 0 with the empty
		// memo of "u.memo = {}", where C writes past the array and the
		// value is never read back.
	}
	var oldItem Value
	if idx < self.memoSize {
		oldItem = self.memo[idx]
		self.memo[idx] = value
	}
	if oldItem.IsNULL() {
		self.memoLen++
	}
	return 0
}

// _Unpickler_NewMemo returns a new memo array of new_size entries.
func _Unpickler_NewMemo(newSize int) []Value {
	return make([]Value, newSize)
}

// _Unpickler_MemoCleanup replaces the memo of self with replacement,
// dropping the old entries (C decrefs them; orochi leaves them to the GC).
func _Unpickler_MemoCleanup(self *UnpicklerObject, replacement []Value) {
	self.memo = replacement
}

// unpicklerSpare holds the memory of the stack, the memo and the mark
// stack of an unpickler of load or loads, which no other code holds when
// they return: C frees them, and its allocator gives the memory, still in
// the cache, to the next unpickler, whose PyMem_RESIZE calls then grow them
// in place. orochi: the arrays are cleared when they come back, so that
// they keep no object, and those of more than unpicklerSpareMax entries
// are left to the GC.
type unpicklerSpare struct {
	stack, memo []Value
	marks       []int
}

const unpicklerSpareMax = 1 << 14

var unpicklerSpares sync.Pool

// _Unpickler_Recycle gives the memory of the unpickler of load or loads
// to the next one, as Py_DECREF(unpickler) frees it in C, and releases the
// buffer of the input.
func _Unpickler_Recycle(ts *ThreadState, self *UnpicklerObject) {
	sp := self.spare
	if sp == nil {
		sp = new(unpicklerSpare)
	}
	self.spare = nil
	*sp = unpicklerSpare{}
	// Only the first allocated items of the stack and the first memoSize
	// entries of the memo can hold objects: the rest came cleared.
	if data := self.stack.data; cap(data) <= unpicklerSpareMax {
		clearValues(data[:self.stack.allocated])
		sp.stack = data[:0]
	}
	if cap(self.memo) <= unpicklerSpareMax {
		clearValues(self.memo[:self.memoSize])
		sp.memo = self.memo[:0]
	}
	if cap(self.marks) <= unpicklerSpareMax {
		sp.marks = self.marks[:0]
	}
	self.stack.data = nil
	self.memo = nil
	self.marks = nil
	unpicklerSpares.Put(sp)
	if !self.buffer.Obj.IsNULL() {
		self.inputBuffer = nil
		self.inputLen = 0
		self.lookEnd = 0
		PyBuffer_Release(ts, &self.buffer)
	}
}

// _Unpickler_New returns a new Unpickler of load or loads, with the memory
// that an earlier one left (unpicklerSpare).
func _Unpickler_New(ts *ThreadState) *UnpicklerObject {
	const MEMO_SIZE = 32
	var memo []Value
	var stack *Pdata
	sp, _ := unpicklerSpares.Get().(*unpicklerSpare)
	if sp != nil && cap(sp.memo) >= MEMO_SIZE {
		memo = sp.memo[:MEMO_SIZE]
	} else {
		memo = _Unpickler_NewMemo(MEMO_SIZE)
	}
	if sp != nil && cap(sp.stack) >= 8 {
		stack = &Pdata{data: sp.stack[:0], allocated: 8}
	} else {
		stack = Pdata_New()
	}

	selfv := PyType_GenericAlloc(ts, &PyUnpickler_Type, 0)
	if selfv.IsNULL() {
		return nil
	}
	self := UnpicklerObject_CAST(selfv)

	self.stack = stack
	self.memo = memo
	self.memoSize = MEMO_SIZE
	self.memoLen = 0
	self.inputLen = 0
	self.lookEnd = 0
	self.nextReadIdx = 0
	self.prefetchedIdx = 0
	self.numMarks = 0
	self.marksSize = 0
	self.proto = 0
	self.fixImports = false
	self.running = false
	if sp != nil {
		self.marks = sp.marks
		self.spare = sp
	}

	return self
}

/* Returns -1 (with an exception set) on failure, 0 on success. This may
   be called once on a freshly created Unpickler. */

// _Unpickler_SetInputStream sets the read methods of self from file.
func _Unpickler_SetInputStream(ts *ThreadState, self *UnpicklerObject, file Value) int {
	/* Optional file methods */
	if PyObject_GetOptionalAttr(ts, file, _Py_ID.peek.value(), &self.peek) < 0 {
		goto error
	}
	if PyObject_GetOptionalAttr(ts, file, _Py_ID.readinto.value(), &self.readinto) < 0 {
		goto error
	}
	if PyObject_GetOptionalAttr(ts, file, _Py_ID.read.value(), &self.read) < 0 {
		goto error
	}
	if PyObject_GetOptionalAttr(ts, file, _Py_ID.readline.value(), &self.readline) < 0 {
		goto error
	}
	if self.readline.IsNULL() || self.read.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError,
			"file must have 'read' and 'readline' attributes")
		goto error
	}
	return 0

error:
	self.read = NULL
	self.readinto = NULL
	self.readline = NULL
	self.peek = NULL
	return -1
}

/* Returns -1 (with an exception set) on failure, 0 on success. This may
   be called once on a freshly created Unpickler. */

// _Unpickler_SetInputEncoding sets the encoding and errors of self.
func _Unpickler_SetInputEncoding(self *UnpicklerObject, encoding, errors cstring) int {
	enc := "ASCII"
	if !encoding.isNULL() {
		enc = encoding.s
	}
	err := "strict"
	if !errors.isNULL() {
		err = errors.s
	}

	self.encoding = enc
	self.errors = err
	return 0
}

/* Returns -1 (with an exception set) on failure, 0 on success. This may
   be called once on a freshly created Unpickler. */

// _Unpickler_SetBuffers sets the out-of-band buffers of self.
func _Unpickler_SetBuffers(ts *ThreadState, self *UnpicklerObject, buffers Value) int {
	if buffers.IsNULL() || Is(buffers, Py_None) {
		self.buffers = NULL
	} else {
		self.buffers = PyObject_GetIter(ts, buffers)
		if self.buffers.IsNULL() {
			return -1
		}
	}
	return 0
}

/* Generate a GET opcode for an object stored in the memo. */

// memo_get writes a GET opcode for the object key of the memo of self.
func memo_get(ts *ThreadState, st *PickleState, self *PicklerObject, key Value) int {
	value, found := PyMemoTable_Get(self.memo, key)
	if !found {
		PyErr_SetObject(ts, PyExc_KeyError, key)
		return -1
	}
	return pickleWriteGet(ts, st, self, value)
}

// pickleWriteGet writes the GET opcode of the memo entry value: memo_get for
// a caller that has found it.
func pickleWriteGet(ts *ThreadState, st *PickleState, self *PicklerObject, value int) int {
	if self.bin != 0 && uint(value) < 256 && pickleHasRoom(self, 2) {
		out := (*[2]byte)(self.outputBuffer[self.outputLen:])
		out[0], out[1] = opBINGET, byte(value)
		self.outputLen += 2
		return 0
	}

	var pdata [30]byte
	var length int

	if self.bin == 0 {
		pdata[0] = opGET
		length = 1 + copy(pdata[1:], strconv.Itoa(value)+"\n")
	} else {
		if value < 256 {
			pdata[0] = opBINGET
			pdata[1] = byte(value & 0xff)
			length = 2
		} else if uint64(value) <= 0xffffffff {
			pdata[0] = opLONG_BINGET
			pdata[1] = byte(value & 0xff)
			pdata[2] = byte((value >> 8) & 0xff)
			pdata[3] = byte((value >> 16) & 0xff)
			pdata[4] = byte((value >> 24) & 0xff)
			length = 5
		} else { /* unlikely */
			PyErr_SetString(ts, st.PicklingError,
				"memo id too large for LONG_BINGET")
			return -1
		}
	}

	if _Pickler_Write(ts, self, pdata[:length]) < 0 {
		return -1
	}

	return 0
}

/* Store an object in the memo, assign it a new unique ID based on the number
   of objects currently stored in the memo and generate a PUT opcode. */

// memo_put stores obj in the memo of self and writes its PUT opcode.
func memo_put(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {
	if self.fast != 0 {
		return 0
	}
	idx := PyMemoTable_Size(self.memo)
	if PyMemoTable_Set(ts, self.memo, obj, idx) < 0 {
		return -1
	}
	if self.proto >= 4 {
		return pickleWriteOp(ts, self, opMEMOIZE)
	} else if self.bin == 0 {
		var pdata [30]byte
		pdata[0] = opPUT
		length := 1 + copy(pdata[1:], strconv.Itoa(idx)+"\n")
		if _Pickler_Write(ts, self, pdata[:length]) < 0 {
			return -1
		}
		return 0
	} else {
		var pdata [5]byte
		var length int
		if idx < 256 {
			pdata[0] = opBINPUT
			pdata[1] = byte(idx)
			length = 2
		} else if idx <= 0xffffffff {
			pdata[0] = opLONG_BINPUT
			pdata[1] = byte(idx & 0xff)
			pdata[2] = byte((idx >> 8) & 0xff)
			pdata[3] = byte((idx >> 16) & 0xff)
			pdata[4] = byte((idx >> 24) & 0xff)
			length = 5
		} else { /* unlikely */
			PyErr_SetString(ts, st.PicklingError,
				"memo id too large for LONG_BINPUT")
			return -1
		}
		if _Pickler_Write(ts, self, pdata[:length]) < 0 {
			return -1
		}
	}

	return 0
}

// get_dotted_path splits name at its dots.
func get_dotted_path(ts *ThreadState, name Value) Value {
	return PyUnicode_Split(ts, name, latin1['.'].value(), -1)
}

// join_dotted_path joins the list of names with dots.
func join_dotted_path(ts *ThreadState, dottedPath Value) Value {
	return PyUnicode_Join(ts, latin1['.'].value(), dottedPath)
}

/* Returns -1 (with an exception set) on error, 0 if there were no changes,
 * 1 if some names were mangled. */

// mangle_dotted_path mangles each private name of the list with its
// parent, as the compiler would.
func mangle_dotted_path(ts *ThreadState, dottedPath Value) int {
	rc := 0
	n := PyList_GET_SIZE(asList(dottedPath))
	for i := n - 1; i > 0; i-- {
		subpath := PyList_GET_ITEM(asList(dottedPath), i)
		if _Py_IsPrivateName(subpath) {
			parent := PyList_GET_ITEM(asList(dottedPath), i-1)
			mangled := _Py_Mangle(ts, parent, subpath)
			if mangled.IsNULL() {
				return -1
			}
			if !Is(mangled, subpath) {
				rc = 1
			}
			PyList_SET_ITEM(asList(dottedPath), i, mangled)
		}
	}
	return rc
}

// check_dotted_path raises PicklingError for a local object.
func check_dotted_path(ts *ThreadState, st *PickleState, obj, dottedPath Value) int {
	n := PyList_GET_SIZE(asList(dottedPath))
	// assert(n >= 1)
	for i := 0; i < n; i++ {
		subpath := PyList_GET_ITEM(asList(dottedPath), i)
		if _PyUnicode_EqualToASCIIString(asStr(subpath), "<locals>") {
			PyErr_Format(ts, st.PicklingError,
				"Can't pickle local object %R", obj)
			return -1
		}
	}
	return 0
}

// getattribute returns obj.name1.name2... for the list of names, or NULL.
func getattribute(ts *ThreadState, obj, names Value, raises bool) Value {
	// assert(PyList_CheckExact(names))
	n := PyList_GET_SIZE(asList(names))
	for i := 0; i < n; i++ {
		name := PyList_GET_ITEM(asList(names), i)
		parent := obj
		if raises {
			obj = PyObject_GetAttr(ts, parent, name)
		} else {
			if PyObject_GetOptionalAttr(ts, parent, name, &obj) < 0 {
				return NULL
			}
		}
		if obj.IsNULL() {
			return NULL
		}
	}
	return obj
}

// _checkmodule reports whether global is the dotted_path of module (0),
// not (-1).
func _checkmodule(ts *ThreadState, moduleName, module, global, dottedPath Value) int {
	if Is(module, Py_None) {
		return -1
	}
	if PyUnicode_Check(moduleName) &&
		_PyUnicode_EqualToASCIIString(asStr(moduleName), "__main__") {
		return -1
	}
	if PyUnicode_Check(moduleName) &&
		_PyUnicode_EqualToASCIIString(asStr(moduleName), "__mp_main__") {
		return -1
	}

	candidate := getattribute(ts, module, dottedPath, false)
	if candidate.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return -2 // orochi: an error happened inside getattribute
		}
		return -1
	}
	if !Is(candidate, global) {
		return -1
	}
	return 0
}

// whichmodule returns the name of the module global is in, or NULL with
// an exception set.
func whichmodule(ts *ThreadState, st *PickleState, global, globalName, dottedPath Value) Value {
	var moduleName Value
	var module Value

	if check_dotted_path(ts, st, global, dottedPath) < 0 {
		return NULL
	}
	if PyObject_GetOptionalAttr(ts, global, _Py_ID.__module__.value(), &moduleName) < 0 {
		return NULL
	}
	if moduleName.IsNULL() || Is(moduleName, Py_None) {
		/* In some rare cases (e.g., bound methods of extension types),
		   __module__ can be None. If it is so, then search sys.modules for
		   the module of global. */
		moduleName = NULL
		modules := _PySys_GetRequiredAttr(ts, _Py_ID.modules.value())
		if modules.IsNULL() {
			return NULL
		}
		if PyDict_CheckExact(modules) {
			var foundName Value
			i := 0
			var key, mod Value
			for PyDict_Next(modules, &i, &key, &mod) {
				if r := _checkmodule(ts, key, mod, global, dottedPath); r == 0 {
					foundName = key
					break
				} else if r == -2 {
					return NULL
				}
				if PyErr_Occurred(ts) != nil {
					return NULL
				}
			}
			if !foundName.IsNULL() {
				return foundName
			}
		} else {
			iterator := PyObject_GetIter(ts, modules)
			if iterator.IsNULL() {
				return NULL
			}
			for {
				moduleName = PyIter_Next(ts, iterator)
				if moduleName.IsNULL() {
					break
				}
				module = PyObject_GetItem(ts, modules, moduleName)
				if module.IsNULL() {
					return NULL
				}
				if r := _checkmodule(ts, moduleName, module, global, dottedPath); r == 0 {
					return moduleName
				} else if r == -2 {
					return NULL
				}
				if PyErr_Occurred(ts) != nil {
					return NULL
				}
			}
		}
		if PyErr_Occurred(ts) != nil {
			return NULL
		}

		/* If no module is found, use __main__. */
		moduleName = _Py_ID.__main__.value()
	}

	/* XXX: Change to use the import C API directly with level=0 to disallow
	   relative imports. */
	module = PyImport_Import(ts, moduleName)
	if module.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_ImportError) ||
			PyErr_ExceptionMatches(ts, PyExc_ValueError) {
			exc := PyErr_GetRaisedException(ts)
			PyErr_Format(ts, st.PicklingError,
				"Can't pickle %R: %S", global, exc)
			_PyErr_ChainExceptions1(ts, exc)
		}
		return NULL
	}
	actual := getattribute(ts, module, dottedPath, true)
	if actual.IsNULL() {
		// assert(PyErr_Occurred())
		if PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
			exc := PyErr_GetRaisedException(ts)
			PyErr_Format(ts, st.PicklingError,
				"Can't pickle %R: it's not found as %S.%S",
				global, moduleName, globalName)
			_PyErr_ChainExceptions1(ts, exc)
		}
		return NULL
	}
	if !Is(actual, global) {
		PyErr_Format(ts, st.PicklingError,
			"Can't pickle %R: it's not the same object as %S.%S",
			global, moduleName, globalName)
		return NULL
	}
	return moduleName
}

/* fast_save_enter() and fast_save_leave() are guards against recursive
   objects when Pickler is used with the "fast mode" (i.e., with object
   memoization disabled). If the nesting of a list or dict object exceed
   FAST_NESTING_LIMIT, these guards will start keeping an internal
   reference to the seen list or dict objects and check whether these objects
   are recursive. These are not strictly necessary, since save() has a
   hard-coded recursion limit, but they give a nicer error message than the
   typical RuntimeError. */

// fast_save_enter enters the fast-mode recursion guard for obj.
func fast_save_enter(ts *ThreadState, self *PicklerObject, obj Value) bool {
	/* if fast_nesting < 0, we're doing an error exit. */
	self.fastNesting++
	if self.fastNesting >= FAST_NESTING_LIMIT {
		if self.fastMemo.IsNULL() {
			self.fastMemo = PyDict_New()
		}
		key := builtin_id_of(obj)
		r := PyDict_Contains(ts, self.fastMemo, key)
		if r > 0 {
			PyErr_Format(ts, PyExc_ValueError,
				"fast mode: can't pickle cyclic objects "+
					"including object type %.200s at %p",
				Py_TYPE(obj).TpName, obj)
		} else if r == 0 {
			r = PyDict_SetItem(ts, self.fastMemo, key, Py_None)
		}
		if r != 0 {
			self.fastNesting = -1
			return false
		}
	}
	return true
}

// fast_save_leave leaves the fast-mode recursion guard for obj.
func fast_save_leave(ts *ThreadState, self *PicklerObject, obj Value) bool {
	nesting := self.fastNesting
	self.fastNesting--
	if nesting >= FAST_NESTING_LIMIT {
		key := builtin_id_of(obj)
		if PyDict_DelItem(ts, self.fastMemo, key) < 0 {
			return false
		}
	}
	return true
}

// save_none writes the NONE opcode.
func save_none(ts *ThreadState, self *PicklerObject, obj Value) int {
	return pickleWriteOp(ts, self, opNONE)
}

// save_bool writes the bool obj.
func save_bool(ts *ThreadState, self *PicklerObject, obj Value) int {
	if self.proto >= 2 {
		var boolOp byte
		if Is(obj, Py_True) {
			boolOp = opNEWTRUE
		} else {
			boolOp = opNEWFALSE
		}
		return pickleWriteOp(ts, self, boolOp)
	} else {
		/* These aren't opcodes -- they're ways to pickle bools before protocol 2
		 * so that unpicklers written before bools were introduced unpickle them
		 * as ints, but unpicklers after can recognize that bools were intended.
		 * Note that protocol 2 added direct ways to pickle bools.
		 */
		var boolStr string
		if Is(obj, Py_True) {
			boolStr = "I01\n"
		} else {
			boolStr = "I00\n"
		}
		if _Pickler_Write(ts, self, []byte(boolStr)) < 0 {
			return -1
		}
	}
	return 0
}

// save_long writes the int obj.
func save_long(ts *ThreadState, self *PicklerObject, obj Value) int {
	if v := int64(obj.N); obj.O == smallIntObject && v == int64(int32(v)) && self.bin != 0 && pickleHasRoom(self, 5) {
		// orochi: the code below for the ints of up to four bytes, in place.
		out := (*[5]byte)(self.outputBuffer[self.outputLen:])
		out[1] = byte(v)
		if uint64(v) < 1<<8 {
			out[0] = opBININT1
			self.outputLen += 2
			return 0
		}
		out[2] = byte(v >> 8)
		if uint64(v) < 1<<16 {
			out[0] = opBININT2
			self.outputLen += 3
			return 0
		}
		out[0], out[3], out[4] = opBININT, byte(v>>16), byte(v>>24)
		self.outputLen += 5
		return 0
	}
	val, overflow := PyLong_AsLongAndOverflow(obj)
	if overflow == 0 && val <= 0x7fffffff && val >= -0x7fffffff-1 {
		/* result fits in a signed 4-byte integer. */
		var pdata [32]byte
		var length int

		if self.bin != 0 {
			pdata[1] = byte(val & 0xff)
			pdata[2] = byte((val >> 8) & 0xff)
			pdata[3] = byte((val >> 16) & 0xff)
			pdata[4] = byte((val >> 24) & 0xff)

			if (pdata[4] != 0) || (pdata[3] != 0) {
				pdata[0] = opBININT
				length = 5
			} else if pdata[2] != 0 {
				pdata[0] = opBININT2
				length = 3
			} else {
				pdata[0] = opBININT1
				length = 2
			}
		} else {
			length = copy(pdata[:], "I"+strconv.FormatInt(val, 10)+"\n") - 1 + 1
			copy(pdata[:], "I"+strconv.FormatInt(val, 10)+"\n")
			length = len("I" + strconv.FormatInt(val, 10) + "\n")
		}
		if _Pickler_Write(ts, self, pdata[:length]) < 0 {
			return -1
		}

		return 0
	}
	// assert(!PyErr_Occurred())

	if obj.O == smallIntObject && self.proto >= 2 && pickleHasRoom(self, 11) {
		// orochi: LONG1 for an int of 5 to 9 bytes, in place, as the code below
		// writes it: the fewest bytes that keep the sign.
		out := (*[11]byte)(self.outputBuffer[self.outputLen:])
		v := int64(obj.N)
		nbytes := bits.Len64(uint64(v^v>>63))>>3 + 1
		out[0], out[1] = opLONG1, byte(nbytes)
		binary.LittleEndian.PutUint64(out[2:], uint64(v))
		self.outputLen += 2 + nbytes
		return 0
	}

	if self.proto >= 2 {
		/* Linear-time pickling. */
		var sign int
		// assert(PyLong_Check(obj))
		if PyLong_GetSign(ts, obj, &sign) < 0 {
			return -1
		}
		if sign == 0 {
			header := []byte{opLONG1, 0} /* It's 0 -- an empty bytestring. */
			if _Pickler_Write(ts, self, header) < 0 {
				return -1
			}
			return 0
		}
		nbits := _PyLong_NumBits(obj)
		// assert(nbits >= 0)
		// assert(!PyErr_Occurred())
		/* How many bytes do we need?  There are nbits >> 3 full
		 * bytes of data, and nbits & 7 leftover bits.  If there
		 * are any leftover bits, then we clearly need another
		 * byte.  What's not so obvious is that we *probably*
		 * need another byte even if there aren't any leftovers:
		 * the most-significant bit of the most-significant byte
		 * acts like a sign bit, and it's usually got a sense
		 * opposite of the one we need.  The exception is ints
		 * of the form -(2**(8*j-1)) for j > 0.  Such an int is
		 * its own 256's-complement, so has the right sign bit
		 * even without the extra byte.  That's a pain to check
		 * for in advance, though, so we always grab an extra
		 * byte at the start, and cut it back later if possible.
		 */
		nbytes := int((nbits >> 3) + 1)
		if nbytes > 0x7fffffff {
			PyErr_SetString(ts, PyExc_OverflowError,
				"int too large to pickle")
			return -1
		}
		if largeRefused(ts, nbytes) {
			return -1
		}
		pdata := make([]byte, nbytes)
		if _PyLong_AsByteArray(ts, obj, pdata, true, true, true) < 0 {
			return -1
		}
		/* If the int is negative, this may be a byte more than
		 * needed.  This is so iff the MSB is all redundant sign
		 * bits.
		 */
		if sign < 0 &&
			nbytes > 1 &&
			pdata[nbytes-1] == 0xff &&
			(pdata[nbytes-2]&0x80) != 0 {
			nbytes--
		}

		var header [5]byte
		var size int
		if nbytes < 256 {
			header[0] = opLONG1
			header[1] = byte(nbytes)
			size = 2
		} else {
			header[0] = opLONG4
			sz := nbytes
			for i := 1; i < 5; i++ {
				header[i] = byte(sz & 0xff)
				sz >>= 8
			}
			size = 5
		}
		if _Pickler_Write(ts, self, header[:size]) < 0 ||
			_Pickler_Write(ts, self, pdata[:nbytes]) < 0 {
			return -1
		}
	} else {
		/* proto < 2: write the repr and newline.  This is quadratic-time (in
		   the number of digits), in both directions.  We add a trailing 'L'
		   to the repr, for compatibility with Python 2.x. */
		repr := PyObject_Repr(ts, obj)
		if repr.IsNULL() {
			return -1
		}

		str, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(repr))
		if !ok {
			return -1
		}

		if _Pickler_Write(ts, self, []byte{opLONG}) < 0 ||
			_Pickler_Write(ts, self, stringBytes(str)) < 0 ||
			_Pickler_Write(ts, self, []byte("L\n")) < 0 {
			return -1
		}
	}

	return 0
}

// save_float writes the float obj.
func save_float(ts *ThreadState, self *PicklerObject, obj Value) int {
	x := PyFloat_AS_DOUBLE(obj)

	if self.bin != 0 {
		var pdata [9]byte
		pdata[0] = opBINFLOAT
		if PyFloat_Pack8(ts, x, pdata[1:], 0) < 0 {
			return -1
		}
		if _Pickler_Write(ts, self, pdata[:]) < 0 {
			return -1
		}
	} else {
		op := []byte{opFLOAT}
		if _Pickler_Write(ts, self, op) < 0 {
			return -1
		}

		buf, ok := PyOS_double_to_string(ts, x, 'r', 0, Py_DTSF_ADD_DOT_0, nil)
		if !ok {
			return -1
		}

		if _Pickler_Write(ts, self, stringBytes(buf)) < 0 {
			return -1
		}

		if _Pickler_Write(ts, self, []byte("\n")) < 0 {
			return -1
		}
	}

	return 0
}

/* Perform direct write of the header and payload of the binary object.

   The large contiguous data is written directly into the underlying file
   object, bypassing the output_buffer of the Pickler.  We intentionally
   do not insert a protocol 4 frame opcode to make it possible to optimize
   file.read calls in the loader.
*/

// _Pickler_write_bytes writes the header and payload of a binary object.
func _Pickler_write_bytes(ts *ThreadState, self *PicklerObject,
	header []byte, data []byte, payload Value) int {
	bypassBuffer := len(data) >= FRAME_SIZE_TARGET
	framing := self.framing

	if bypassBuffer {
		// assert(self.output_buffer != NULL)
		/* Commit the previous frame. */
		_Pickler_CommitFrame(self)
		/* Disable framing temporarily */
		self.framing = false
	}

	if _Pickler_Write(ts, self, header) < 0 {
		return -1
	}

	if bypassBuffer && !self.write.IsNULL() {
		/* Bypass the in-memory buffer to directly stream large data
		   into the underlying file object. */
		/* Dump the output buffer to the file. */
		if _Pickler_FlushToFile(ts, self) < 0 {
			return -1
		}

		/* Stream write the payload into the file without going through the
		   output buffer. */
		if payload.IsNULL() {
			payload = bytesCopy(data)
		}
		result := PyObject_CallOneArg(ts, self.write, payload)
		if result.IsNULL() {
			return -1
		}

		/* Reinitialize the buffer for subsequent calls to _Pickler_Write. */
		_Pickler_ClearBuffer(self)
	} else {
		if _Pickler_Write(ts, self, data) < 0 {
			return -1
		}
	}

	/* Re-enable framing for subsequent calls to _Pickler_Write. */
	self.framing = framing

	return 0
}

// _save_bytes_data writes the bytes data of obj.
func _save_bytes_data(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value, data []byte) int {
	// assert(self.proto >= 3)

	var header [9]byte
	var length int

	size := len(data)
	if size <= 0xff {
		header[0] = opSHORT_BINBYTES
		header[1] = byte(size)
		length = 2
	} else if uint64(size) <= 0xffffffff {
		header[0] = opBINBYTES
		header[1] = byte(size & 0xff)
		header[2] = byte((size >> 8) & 0xff)
		header[3] = byte((size >> 16) & 0xff)
		header[4] = byte((size >> 24) & 0xff)
		length = 5
	} else if self.proto >= 4 {
		header[0] = opBINBYTES8
		_write_size64(header[1:], uint64(size))
		length = 9
	} else {
		PyErr_SetString(ts, PyExc_OverflowError,
			"serializing a bytes object larger than 4 GiB "+
				"requires pickle protocol 4 or higher")
		return -1
	}

	if _Pickler_write_bytes(ts, self, header[:length], data, obj) < 0 {
		return -1
	}

	if memo_put(ts, st, self, obj) < 0 {
		return -1
	}

	return 0
}

// save_bytes writes the bytes obj.
func save_bytes(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {
	if self.proto < 3 {
		/* Older pickle protocols do not have an opcode for pickling bytes
		   objects. Therefore, we need to fake the copy protocol (i.e.,
		   the __reduce__ method) to permit bytes object unpickling.

		   Here we use a hack to be compatible with Python 2. Since in Python
		   2 'bytes' is just an alias for 'str' (which has different
		   parameters than the actual bytes object), we use codecs.encode
		   to create the appropriate 'str' object when unpickled using
		   Python 2 *and* the appropriate 'bytes' object when unpickled
		   using Python 3. Again this is a hack and we don't need to do this
		   with newer protocols. */
		var reduceValue Value
		var status int

		if PyBytes_GET_SIZE(obj) == 0 {
			reduceValue = PyTuple_Pack(typeValue(&PyBytes_Type), emptyTuple.value())
		} else {
			unicodeStr := PyUnicode_DecodeLatin1(ts, PyBytes_AS_STRING(obj), cstr("strict"))

			if unicodeStr.IsNULL() {
				return -1
			}
			reduceValue = PyTuple_Pack(st.codecs_encode,
				PyTuple_Pack(unicodeStr, _Py_ID.latin1.value()))
		}

		if reduceValue.IsNULL() {
			return -1
		}

		/* save_reduce() will memoize the object automatically. */
		status = save_reduce(ts, st, self, reduceValue, obj)
		return status
	} else {
		return _save_bytes_data(ts, st, self, obj, stringBytes(PyBytes_AS_STRING(obj)))
	}
}

// _save_bytearray_data writes the bytearray data of obj.
func _save_bytearray_data(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value, data []byte) int {
	// assert(self.proto >= 5)

	var header [9]byte

	header[0] = opBYTEARRAY8
	_write_size64(header[1:], uint64(len(data)))
	length := 9

	if _Pickler_write_bytes(ts, self, header[:length], data, obj) < 0 {
		return -1
	}

	if memo_put(ts, st, self, obj) < 0 {
		return -1
	}

	return 0
}

// save_bytearray writes the bytearray obj.
func save_bytearray(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {
	if self.proto < 5 {
		/* Older pickle protocols do not have an opcode for pickling
		 * bytearrays. */
		var reduceValue Value

		if PyByteArray_GET_SIZE(obj) == 0 {
			reduceValue = PyTuple_Pack(typeValue(&PyByteArray_Type), emptyTuple.value())
		} else {
			bytesObj := PyBytes_FromObject(ts, obj)
			if !bytesObj.IsNULL() {
				reduceValue = PyTuple_Pack(typeValue(&PyByteArray_Type),
					PyTuple_Pack(bytesObj))
			}
		}
		if reduceValue.IsNULL() {
			return -1
		}

		/* save_reduce() will memoize the object automatically. */
		return save_reduce(ts, st, self, reduceValue, obj)
	} else {
		return _save_bytearray_data(ts, st, self, obj,
			bytesDataOfByteArray(obj))
	}
}

// bytesDataOfByteArray returns the bytes of the bytearray obj.
func bytesDataOfByteArray(obj Value) []byte {
	return PyByteArray_AS_STRING(obj)
}

// save_picklebuffer writes the PickleBuffer obj.
func save_picklebuffer(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {
	if self.proto < 5 {
		PyErr_SetString(ts, st.PicklingError,
			"PickleBuffer can only be pickled with protocol >= 5")
		return -1
	}
	var view Py_buffer
	if PyObject_GetBuffer(ts, obj, &view, PyBUF_FULL_RO) != 0 {
		return -1
	}
	rc := 0
	failed := false
	if view.Suboffsets != nil || !PyBuffer_IsContiguous(&view, 'A') {
		PyErr_SetString(ts, st.PicklingError,
			"PickleBuffer can not be pickled when "+
				"pointing to a non-contiguous buffer")
		failed = true
	}
	inBand := 1
	if !failed && !self.bufferCallback.IsNULL() {
		ret := PyObject_CallOneArg(ts, self.bufferCallback, obj)
		if ret.IsNULL() {
			failed = true
		} else {
			inBand = PyObject_IsTrue(ts, ret)
			if inBand == -1 {
				failed = true
			}
		}
	}
	if !failed {
		if inBand != 0 {
			/* Write data in-band */
			if view.Readonly != 0 {
				rc = _save_bytes_data(ts, st, self, obj, view.Buf[:view.Len])
			} else {
				rc = _save_bytearray_data(ts, st, self, obj, view.Buf[:view.Len])
			}
		} else {
			/* Write data out-of-band */
			if _Pickler_Write(ts, self, []byte{opNEXT_BUFFER}) < 0 {
				failed = true
			} else if view.Readonly != 0 {
				if _Pickler_Write(ts, self, []byte{opREADONLY_BUFFER}) < 0 {
					failed = true
				}
			}
			if failed {
				rc = -1
			}
		}
	}

	PyBuffer_Release(ts, &view)
	if failed {
		return -1
	}
	return rc
}

/* A copy of PyUnicode_AsRawUnicodeEscapeString() that also translates
   backslash and newline characters to \uXXXX escapes. */

// raw_unicode_escape returns the raw-unicode-escape bytes of obj, with
// the backslash and newline characters of pickle's UNICODE opcode
// escaped too.
func raw_unicode_escape(ts *ThreadState, obj Value) Value {
	size := PyUnicode_GET_LENGTH(asStr(obj))
	data := asStr(obj).data
	kind := PyUnicode_KIND(asStr(obj))

	const hexdigits = "0123456789abcdef"
	// orochi: C's _PyBytesWriter grows as append does here; the room for more
	// is asked for first.
	if largeRefused(ts, size) {
		return NULL
	}
	out := make([]byte, 0, size)

	for i := 0; i < size; i++ {
		if cap(out)-len(out) < 10 {
			more := 2*len(out) + 10
			if largeRefused(ts, more) {
				return NULL
			}
			out = append(make([]byte, 0, more), out...)
		}
		ch := PyUnicode_READ(kind, data, i)
		/* Map 32-bit characters to '\Uxxxxxxxx' */
		if ch >= 0x10000 {
			out = append(out,
				'\\', 'U',
				hexdigits[(ch>>28)&0xf],
				hexdigits[(ch>>24)&0xf],
				hexdigits[(ch>>20)&0xf],
				hexdigits[(ch>>16)&0xf],
				hexdigits[(ch>>12)&0xf],
				hexdigits[(ch>>8)&0xf],
				hexdigits[(ch>>4)&0xf],
				hexdigits[ch&15])
		} else if ch >= 256 ||
			ch == '\\' || ch == 0 || ch == '\n' || ch == '\r' ||
			ch == 0x1a {
			/* Map 16-bit characters, '\\' and '\n' to '\uxxxx' */
			out = append(out,
				'\\', 'u',
				hexdigits[(ch>>12)&0xf],
				hexdigits[(ch>>8)&0xf],
				hexdigits[(ch>>4)&0xf],
				hexdigits[ch&15])
		} else {
			/* Copy everything else as-is */
			out = append(out, byte(ch))
		}
	}

	return bytesFromSlice(out)
}

// write_unicode_binary writes the UTF-8 of the str obj with its
// BINUNICODE header.
func write_unicode_binary(ts *ThreadState, self *PicklerObject, obj Value) int {
	var header [9]byte
	var length int
	var encoded Value

	data, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(obj))
	if !ok {
		/* Issue #8383: for strings with lone surrogates, fallback on the
		   "surrogatepass" error handler. */
		PyErr_Clear(ts)
		encoded = PyUnicode_AsEncodedString(ts, obj, cstr("utf-8"), cstr("surrogatepass"))
		if encoded.IsNULL() {
			return -1
		}

		data = PyBytes_AS_STRING(encoded)
	}

	size := len(data)
	// assert(size >= 0)
	if size <= 0xff && self.proto >= 4 {
		header[0] = opSHORT_BINUNICODE
		header[1] = byte(size & 0xff)
		length = 2
	} else if uint64(size) <= 0xffffffff {
		header[0] = opBINUNICODE
		header[1] = byte(size & 0xff)
		header[2] = byte((size >> 8) & 0xff)
		header[3] = byte((size >> 16) & 0xff)
		header[4] = byte((size >> 24) & 0xff)
		length = 5
	} else if self.proto >= 4 {
		header[0] = opBINUNICODE8
		_write_size64(header[1:], uint64(size))
		length = 9
	} else {
		PyErr_SetString(ts, PyExc_OverflowError,
			"serializing a string larger than 4 GiB "+
				"requires pickle protocol 4 or higher")
		return -1
	}

	if _Pickler_write_bytes(ts, self, header[:length], stringBytes(data), encoded) < 0 {
		return -1
	}
	return 0
}

// save_unicode writes the str obj.
func save_unicode(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {
	if s := asStr(obj); s.ascii && len(s.data) <= 0xff && self.proto >= 4 && self.fast == 0 && pickleHasRoom(self, len(s.data)+3) {
		// orochi: a short ASCII str with its MEMOIZE opcode, in place: what
		// the calls below write.
		n := len(s.data)
		out := self.outputBuffer[self.outputLen : self.outputLen+n+3]
		out[0], out[1] = opSHORT_BINUNICODE, byte(n)
		copy(out[2:], s.data)
		out[n+2] = opMEMOIZE
		self.outputLen += n + 3
		return PyMemoTable_Set(ts, self.memo, obj, PyMemoTable_Size(self.memo))
	}
	if self.bin != 0 {
		if write_unicode_binary(ts, self, obj) < 0 {
			return -1
		}
	} else {
		unicodeOp := []byte{opUNICODE}

		encoded := raw_unicode_escape(ts, obj)
		if encoded.IsNULL() {
			return -1
		}

		if _Pickler_Write(ts, self, unicodeOp) < 0 {
			return -1
		}

		size := PyBytes_GET_SIZE(encoded)
		if _Pickler_Write(ts, self, stringBytes(PyBytes_AS_STRING(encoded)[:size])) < 0 {
			return -1
		}

		if _Pickler_Write(ts, self, []byte("\n")) < 0 {
			return -1
		}
	}
	if memo_put(ts, st, self, obj) < 0 {
		return -1
	}

	return 0
}

/* A helper for save_tuple.  Push the len elements in tuple t on the stack. */

// store_tuple_elements writes the elements of the tuple t.
func store_tuple_elements(ts *ThreadState, st *PickleState, self *PicklerObject, t Value, length int) int {
	// assert(PyTuple_Size(t) == len)

	for i := 0; i < length; i++ {
		element := PyTuple_GET_ITEM(asTuple(t), i)

		if element.IsNULL() {
			return -1
		}
		if save(ts, st, self, element, false) < 0 {
			_PyErr_FormatNote(ts, "when serializing %T item %zd", t, i)
			return -1
		}
	}

	return 0
}

/* Tuples are ubiquitous in the pickle protocols, so many techniques are
 * used across protocols to minimize the space needed to pickle them.
 * Tuples are also the only builtin immutable type that can be recursive
 * (a tuple can be reached from itself), and that requires some subtle
 * magic so that it works in all cases.  IOW, this is a long routine.
 */

// save_tuple writes the tuple obj.
func save_tuple(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {
	len2opcode := [4]byte{opEMPTY_TUPLE, opTUPLE1, opTUPLE2, opTUPLE3}

	length := PyTuple_Size(ts, obj)

	if length == 0 {
		var pdata [2]byte

		if self.proto != 0 {
			pdata[0] = opEMPTY_TUPLE
			length = 1
		} else {
			pdata[0] = opMARK
			pdata[1] = opTUPLE
			length = 2
		}
		if _Pickler_Write(ts, self, pdata[:length]) < 0 {
			return -1
		}
		return 0
	}

	/* The tuple isn't in the memo now.  If it shows up there after
	 * saving the tuple elements, the tuple must be recursive, in
	 * which case we'll pop everything we put on the stack, and fetch
	 * its value from the memo.
	 */
	if length <= 3 && self.proto >= 2 {
		/* Use TUPLE{1,2,3} opcodes. */
		if store_tuple_elements(ts, st, self, obj, length) < 0 {
			return -1
		}

		if _, inMemo := PyMemoTable_Get(self.memo, obj); inMemo {
			/* pop the len elements */
			for i := 0; i < length; i++ {
				if pickleWriteOp(ts, self, opPOP) < 0 {
					return -1
				}
			}
			/* fetch from memo */
			if memo_get(ts, st, self, obj) < 0 {
				return -1
			}

			return 0
		} else { /* Not recursive. */
			if pickleWriteOp(ts, self, len2opcode[length&3]) < 0 {
				return -1
			}
		}
		goto memoize
	}

	/* proto < 2 and len > 0, or proto >= 2 and len > 3.
	 * Generate MARK e1 e2 ... TUPLE
	 */
	if pickleWriteOp(ts, self, opMARK) < 0 {
		return -1
	}

	if store_tuple_elements(ts, st, self, obj, length) < 0 {
		return -1
	}

	if _, inMemo := PyMemoTable_Get(self.memo, obj); inMemo {
		/* pop the stack stuff we pushed */
		if self.bin != 0 {
			if pickleWriteOp(ts, self, opPOP_MARK) < 0 {
				return -1
			}
		} else {
			/* Note that we pop one more than len, to remove
			 * the MARK too.
			 */
			for i := 0; i <= length; i++ {
				if pickleWriteOp(ts, self, opPOP) < 0 {
					return -1
				}
			}
		}
		/* fetch from memo */
		if memo_get(ts, st, self, obj) < 0 {
			return -1
		}

		return 0
	} else { /* Not recursive. */
		if pickleWriteOp(ts, self, opTUPLE) < 0 {
			return -1
		}
	}

memoize:
	if memo_put(ts, st, self, obj) < 0 {
		return -1
	}

	return 0
}

/* iter is an iterator giving items, and we batch up chunks of
 *     MARK item item ... item APPENDS
 * opcode sequences.  Calling code should have arranged to first create an
 * empty list, or list-like object, for the APPENDS to operate on.
 * Returns 0 on success, <0 on error.
 */

// batch_list writes the items of iter in batches.
func batch_list(ts *ThreadState, st *PickleState, self *PicklerObject, iter, origobj Value) int {
	var obj Value
	var firstitem Value
	var i, n int
	total := 0

	// assert(iter != NULL)

	if self.proto == 0 {
		/* APPENDS isn't available; do one at a time. */
		for {
			obj = PyIter_Next(ts, iter)
			if obj.IsNULL() {
				if PyErr_Occurred(ts) != nil {
					return -1
				}
				break
			}
			i = save(ts, st, self, obj, false)
			if i < 0 {
				_PyErr_FormatNote(ts, "when serializing %T item %zd", origobj, total)
				return -1
			}
			if pickleWriteOp(ts, self, opAPPEND) < 0 {
				return -1
			}
			total++
		}
		return 0
	}

	/* proto > 0:  write in batches of BATCHSIZE. */
	for {
		/* Get first item */
		firstitem = PyIter_Next(ts, iter)
		if firstitem.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return -1
			}

			/* nothing more to add */
			break
		}

		/* Try to get a second item */
		obj = PyIter_Next(ts, iter)
		if obj.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return -1
			}

			/* Only one item to write */
			if save(ts, st, self, firstitem, false) < 0 {
				_PyErr_FormatNote(ts, "when serializing %T item %zd", origobj, total)
				return -1
			}
			if pickleWriteOp(ts, self, opAPPEND) < 0 {
				return -1
			}
			firstitem = NULL
			break
		}

		/* More than one item to write */

		/* Pump out MARK, items, APPENDS. */
		if pickleWriteOp(ts, self, opMARK) < 0 {
			return -1
		}

		if save(ts, st, self, firstitem, false) < 0 {
			_PyErr_FormatNote(ts, "when serializing %T item %zd", origobj, total)
			return -1
		}
		firstitem = NULL
		total++
		n = 1

		/* Fetch and save up to BATCHSIZE items */
		for !obj.IsNULL() {
			if save(ts, st, self, obj, false) < 0 {
				_PyErr_FormatNote(ts, "when serializing %T item %zd", origobj, total)
				return -1
			}
			obj = NULL
			total++
			n += 1

			if n == BATCHSIZE {
				break
			}

			obj = PyIter_Next(ts, iter)
			if obj.IsNULL() {
				if PyErr_Occurred(ts) != nil {
					return -1
				}
				break
			}
		}

		if pickleWriteOp(ts, self, opAPPENDS) < 0 {
			return -1
		}

		if n != BATCHSIZE {
			break
		}
	}
	return 0
}

/* This is a variant of batch_list() above, specialized for lists (with no
 * support for list subclasses). Like batch_list(), we batch up chunks of
 *     MARK item item ... item APPENDS
 * opcode sequences.  Calling code should have arranged to first create an
 * empty list, or list-like object, for the APPENDS to operate on.
 * Returns 0 on success, -1 on error.
 *
 * This version is considerably faster than batch_list(), if less general.
 *
 * Note that this only works for protocols > 0.
 */

// batch_list_exact writes the items of the exact list obj in batches.
func batch_list_exact(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {
	var item Value
	var thisBatch, total int

	// assert(obj != NULL)
	// assert(self.proto > 0)
	// assert(PyList_CheckExact(obj))

	listSize := PyList_GET_SIZE(asList(obj))

	/* Write in batches of BATCHSIZE. */
	total = 0
	for {
		if listSize-total == 1 {
			item = PyList_GetItemRef(ts, obj, total)
			if item.IsNULL() {
				_PyErr_FormatNote(ts, "when serializing %T item %zd", obj, total)
				return -1
			}
			err := save(ts, st, self, item, false)
			if err < 0 {
				_PyErr_FormatNote(ts, "when serializing %T item %zd", obj, total)
				return -1
			}
			if pickleWriteOp(ts, self, opAPPEND) < 0 {
				return -1
			}
			return 0
		}
		thisBatch = 0
		if pickleWriteOp(ts, self, opMARK) < 0 {
			return -1
		}
		for total < PyList_GET_SIZE(asList(obj)) {
			// orochi: PyList_GetItemRef, which finds the item, as no other
			// thread runs between the check of the size and this line.
			item = PyList_GET_ITEM(asList(obj), total)
			err := save(ts, st, self, item, false)
			if err < 0 {
				_PyErr_FormatNote(ts, "when serializing %T item %zd", obj, total)
				return -1
			}
			total++
			thisBatch++
			if thisBatch == BATCHSIZE {
				break
			}
		}
		if pickleWriteOp(ts, self, opAPPENDS) < 0 {
			return -1
		}
		if PyList_GET_SIZE(asList(obj)) != listSize {
			PyErr_Format(ts, PyExc_RuntimeError,
				"list changed size during iteration")
			return -1
		}
		if total >= listSize {
			break
		}
	}

	return 0
}

// save_list writes the list obj.
func save_list(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {
	// body returns the status of the writing, as the part of C's
	// save_list before its error label does.
	body := func() int {
		if self.fast != 0 && !fast_save_enter(ts, self, obj) {
			return -1
		}

		/* Create an empty list. */
		if self.bin != 0 {
			if pickleWriteOp(ts, self, opEMPTY_LIST) < 0 {
				return -1
			}
		} else if _Pickler_Write(ts, self, []byte{opMARK, opLIST}) < 0 {
			return -1
		}

		/* Get list length, and bow out early if empty. */
		length := PyList_Size(ts, obj)
		if length < 0 {
			return -1
		}

		if memo_put(ts, st, self, obj) < 0 {
			return -1
		}

		status := 0
		if length != 0 {
			/* Materialize the list elements. */
			if PyList_CheckExact(obj) && self.proto > 0 {
				if _Py_EnterRecursiveCall(ts, " while pickling an object") != 0 {
					return -1
				}
				status = batch_list_exact(ts, st, self, obj)
				_Py_LeaveRecursiveCall(ts)
			} else {
				iter := PyObject_GetIter(ts, obj)
				if iter.IsNULL() {
					return -1
				}

				if _Py_EnterRecursiveCall(ts, " while pickling an object") != 0 {
					return -1
				}
				status = batch_list(ts, st, self, iter, obj)
				_Py_LeaveRecursiveCall(ts)
			}
		}
		return status
	}

	status := body()
	if self.fast != 0 && !fast_save_leave(ts, self, obj) {
		status = -1
	}

	return status
}

/* iter is an iterator giving (key, value) pairs, and we batch up chunks of
 *     MARK key value ... key value SETITEMS
 * opcode sequences.  Calling code should have arranged to first create an
 * empty dict, or dict-like object, for the SETITEMS to operate on.
 * Returns 0 on success, <0 on error.
 *
 * This is very much like batch_list().  The difference between saving
 * elements directly, and picking apart two-tuples, is so long-winded at
 * the C level, though, that attempts to combine these routines were too
 * ugly to bear.
 */

// batch_dict writes the (key, value) pairs of iter in batches.
func batch_dict(ts *ThreadState, st *PickleState, self *PicklerObject, iter, origobj Value) int {
	var obj Value
	var firstitem Value
	var i, n int

	// assert(iter != NULL)

	if self.proto == 0 {
		/* SETITEMS isn't available; do one at a time. */
		for {
			obj = PyIter_Next(ts, iter)
			if obj.IsNULL() {
				if PyErr_Occurred(ts) != nil {
					return -1
				}
				break
			}
			if !PyTuple_Check(obj) || PyTuple_Size(ts, obj) != 2 {
				PyErr_SetString(ts, PyExc_TypeError, "dict items "+
					"iterator must return 2-tuples")
				return -1
			}
			i = save(ts, st, self, PyTuple_GET_ITEM(asTuple(obj), 0), false)
			if i >= 0 {
				i = save(ts, st, self, PyTuple_GET_ITEM(asTuple(obj), 1), false)
				if i < 0 {
					_PyErr_FormatNote(ts, "when serializing %T item %R",
						origobj, PyTuple_GET_ITEM(asTuple(obj), 0))
				}
			}
			if i < 0 {
				return -1
			}
			if pickleWriteOp(ts, self, opSETITEM) < 0 {
				return -1
			}
		}
		return 0
	}

	/* proto > 0:  write in batches of BATCHSIZE. */
	for {
		/* Get first item */
		firstitem = PyIter_Next(ts, iter)
		if firstitem.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return -1
			}

			/* nothing more to add */
			break
		}
		if !PyTuple_Check(firstitem) || PyTuple_Size(ts, firstitem) != 2 {
			PyErr_SetString(ts, PyExc_TypeError, "dict items "+
				"iterator must return 2-tuples")
			return -1
		}

		/* Try to get a second item */
		obj = PyIter_Next(ts, iter)
		if obj.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return -1
			}

			/* Only one item to write */
			if save(ts, st, self, PyTuple_GET_ITEM(asTuple(firstitem), 0), false) < 0 {
				return -1
			}
			if save(ts, st, self, PyTuple_GET_ITEM(asTuple(firstitem), 1), false) < 0 {
				_PyErr_FormatNote(ts, "when serializing %T item %R",
					origobj, PyTuple_GET_ITEM(asTuple(firstitem), 0))
				return -1
			}
			if pickleWriteOp(ts, self, opSETITEM) < 0 {
				return -1
			}
			firstitem = NULL
			break
		}

		/* More than one item to write */

		/* Pump out MARK, items, SETITEMS. */
		if pickleWriteOp(ts, self, opMARK) < 0 {
			return -1
		}

		if save(ts, st, self, PyTuple_GET_ITEM(asTuple(firstitem), 0), false) < 0 {
			return -1
		}
		if save(ts, st, self, PyTuple_GET_ITEM(asTuple(firstitem), 1), false) < 0 {
			_PyErr_FormatNote(ts, "when serializing %T item %R",
				origobj, PyTuple_GET_ITEM(asTuple(firstitem), 0))
			return -1
		}
		firstitem = NULL
		n = 1

		/* Fetch and save up to BATCHSIZE items */
		for !obj.IsNULL() {
			if !PyTuple_Check(obj) || PyTuple_Size(ts, obj) != 2 {
				PyErr_SetString(ts, PyExc_TypeError, "dict items "+
					"iterator must return 2-tuples")
				return -1
			}
			if save(ts, st, self, PyTuple_GET_ITEM(asTuple(obj), 0), false) < 0 {
				return -1
			}
			if save(ts, st, self, PyTuple_GET_ITEM(asTuple(obj), 1), false) < 0 {
				_PyErr_FormatNote(ts, "when serializing %T item %R",
					origobj, PyTuple_GET_ITEM(asTuple(obj), 0))
				return -1
			}
			obj = NULL
			n += 1

			if n == BATCHSIZE {
				break
			}

			obj = PyIter_Next(ts, iter)
			if obj.IsNULL() {
				if PyErr_Occurred(ts) != nil {
					return -1
				}
				break
			}
		}

		if pickleWriteOp(ts, self, opSETITEMS) < 0 {
			return -1
		}

		if n != BATCHSIZE {
			break
		}
	}
	return 0
}

/* This is a variant of batch_dict() above that specializes for dicts, with no
 * support for dict subclasses. Like batch_dict(), we batch up chunks of
 *     MARK key value ... key value SETITEMS
 * opcode sequences.  Calling code should have arranged to first create an
 * empty dict, or dict-like object, for the SETITEMS to operate on.
 * Returns 0 on success, -1 on error.
 *
 * Note that this currently doesn't work for protocol 0.
 */

// batch_dict_exact writes the items of the exact dict obj in batches
// (C's batch_dict_exact_impl and the critical section of its
// batch_dict_exact, which orochi does not need).
func batch_dict_exact(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {
	var i int
	var ppos int

	// assert(obj != NULL && PyDict_CheckExact(obj))
	// assert(self.proto > 0)

	dictSize := PyDict_GET_SIZE(asDict(obj))
	// assert(dictSize)

	/* Write in batches of BATCHSIZE. */
	total := 0
	for {
		if dictSize-total == 1 {
			key, value, next := dictNextItem(asDict(obj), ppos)
			if next < 0 {
				// orochi: C does not look whether the dict has an item left
				// (see below), and crashes.
				PyErr_Format(ts,
					PyExc_RuntimeError,
					"dictionary changed size during iteration")
				return -1
			}
			if save(ts, st, self, key, false) < 0 {
				return -1
			}
			if save(ts, st, self, value, false) < 0 {
				_PyErr_FormatNote(ts, "when serializing %T item %R", obj, key)
				return -1
			}
			if pickleWriteOp(ts, self, opSETITEM) < 0 {
				return -1
			}
			return 0
		}

		i = 0
		if pickleWriteOp(ts, self, opMARK) < 0 {
			return -1
		}
		for {
			key, value, next := dictNextItem(asDict(obj), ppos)
			if next < 0 {
				break
			}
			ppos = next
			if save(ts, st, self, key, false) < 0 {
				return -1
			}
			if save(ts, st, self, value, false) < 0 {
				_PyErr_FormatNote(ts, "when serializing %T item %R", obj, key)
				return -1
			}
			total++
			i++
			if i == BATCHSIZE {
				break
			}
		}
		if pickleWriteOp(ts, self, opSETITEMS) < 0 {
			return -1
		}
		// orochi: a pass that found no item means that the dict was emptied
		// and filled again to its old size while its items were saved. C
		// goes on for ever then, and writes to the output all the time.
		if PyDict_GET_SIZE(asDict(obj)) != dictSize || i == 0 {
			PyErr_Format(ts,
				PyExc_RuntimeError,
				"dictionary changed size during iteration")
			return -1
		}

		if total >= dictSize {
			break
		}
	}
	return 0
}

// save_dict writes the dict obj.
func save_dict(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {
	// assert(PyDict_Check(obj))

	body := func() int {
		if self.fast != 0 && !fast_save_enter(ts, self, obj) {
			return -1
		}

		/* Create an empty dict. */
		if self.bin != 0 {
			if pickleWriteOp(ts, self, opEMPTY_DICT) < 0 {
				return -1
			}
		} else if _Pickler_Write(ts, self, []byte{opMARK, opDICT}) < 0 {
			return -1
		}

		if memo_put(ts, st, self, obj) < 0 {
			return -1
		}

		status := 0
		if PyDict_GET_SIZE(asDict(obj)) != 0 {
			/* Save the dict items. */
			if PyDict_CheckExact(obj) && self.proto > 0 {
				/* We can take certain shortcuts if we know this is a dict and
				   not a dict subclass. */
				if _Py_EnterRecursiveCall(ts, " while pickling an object") != 0 {
					return -1
				}
				status = batch_dict_exact(ts, st, self, obj)
				_Py_LeaveRecursiveCall(ts)
			} else {
				items := PyObject_CallMethodNoArgs(ts, obj, _Py_ID.items.value())
				if items.IsNULL() {
					return -1
				}
				iter := PyObject_GetIter(ts, items)
				if iter.IsNULL() {
					return -1
				}
				if _Py_EnterRecursiveCall(ts, " while pickling an object") != 0 {
					return -1
				}
				status = batch_dict(ts, st, self, iter, obj)
				_Py_LeaveRecursiveCall(ts)
			}
		}
		return status
	}

	status := body()
	if self.fast != 0 && !fast_save_leave(ts, self, obj) {
		status = -1
	}

	return status
}

// save_set writes the set obj.
func save_set(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {
	var item Value
	var i int
	var ppos int
	var hash Py_hash_t

	additemsOp := []byte{opADDITEMS}

	if self.proto < 4 {
		items := PySequence_List(ts, obj)
		if items.IsNULL() {
			return -1
		}
		reduceValue := PyTuple_Pack(typeValue(&PySet_Type), PyTuple_Pack(items))
		if reduceValue.IsNULL() {
			return -1
		}
		/* save_reduce() will memoize the object automatically. */
		return save_reduce(ts, st, self, reduceValue, obj)
	}

	if pickleWriteOp(ts, self, opEMPTY_SET) < 0 {
		return -1
	}

	if memo_put(ts, st, self, obj) < 0 {
		return -1
	}

	setSize := PySet_GET_SIZE(obj)
	if setSize == 0 {
		return 0 /* nothing to do */
	}

	/* Write in batches of BATCHSIZE. */
	total := 0
	for {
		i = 0
		if pickleWriteOp(ts, self, opMARK) < 0 {
			return -1
		}

		err := 0
		for _PySet_NextEntryRef(obj, &ppos, &item, &hash) {
			err = save(ts, st, self, item, false)
			if err < 0 {
				_PyErr_FormatNote(ts, "when serializing %T element", obj)
				break
			}
			total++
			i++
			if i == BATCHSIZE {
				break
			}
		}
		if err < 0 {
			return -1
		}
		if _Pickler_Write(ts, self, additemsOp) < 0 {
			return -1
		}
		// orochi: a pass without an item: see batch_dict_exact.
		if PySet_GET_SIZE(obj) != setSize || i == 0 {
			PyErr_Format(ts,
				PyExc_RuntimeError,
				"set changed size during iteration")
			return -1
		}
		if total >= setSize {
			break
		}
	}

	return 0
}

// save_frozenset_impl writes the frozenset obj.
func save_frozenset_impl(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {

	if self.proto < 4 {
		items := PySequence_List(ts, obj)
		if items.IsNULL() {
			return -1
		}
		reduceValue := PyTuple_Pack(typeValue(&PyFrozenSet_Type),
			PyTuple_Pack(items))
		if reduceValue.IsNULL() {
			return -1
		}
		/* save_reduce() will memoize the object automatically. */
		return save_reduce(ts, st, self, reduceValue, obj)
	}

	if pickleWriteOp(ts, self, opMARK) < 0 {
		return -1
	}

	iter := PyObject_GetIter(ts, obj)
	if iter.IsNULL() {
		return -1
	}
	for {
		item := PyIter_Next(ts, iter)
		if item.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return -1
			}
			break
		}
		if save(ts, st, self, item, false) < 0 {
			_PyErr_FormatNote(ts, "when serializing %T element", obj)
			return -1
		}
	}

	/* If the object is already in the memo, this means it is
	   recursive. In this case, throw away everything we put on the
	   stack, and fetch the object back from the memo. */
	if _, inMemo := PyMemoTable_Get(self.memo, obj); inMemo {

		if pickleWriteOp(ts, self, opPOP_MARK) < 0 {
			return -1
		}
		if memo_get(ts, st, self, obj) < 0 {
			return -1
		}
		return 0
	}

	if pickleWriteOp(ts, self, opFROZENSET) < 0 {
		return -1
	}
	if memo_put(ts, st, self, obj) < 0 {
		return -1
	}

	return 0
}

// save_frozenset writes the frozenset obj, with the fast-mode guard.
func save_frozenset(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {
	if self.fast != 0 && !fast_save_enter(ts, self, obj) {
		return -1
	}
	status := save_frozenset_impl(ts, st, self, obj)
	if self.fast != 0 && !fast_save_leave(ts, self, obj) {
		return -1
	}
	return status
}

// fix_imports maps the module and global names to the Python 2 names.
func fix_imports(ts *ThreadState, st *PickleState, moduleName, globalName *Value) int {
	key := PyTuple_Pack(*moduleName, *globalName)
	if key.IsNULL() {
		return -1
	}
	item := PyDict_GetItemWithError(ts, st.name_mapping_3to2, key)
	if !item.IsNULL() {
		if !PyTuple_Check(item) || PyTuple_GET_SIZE(asTuple(item)) != 2 {
			PyErr_Format(ts, PyExc_RuntimeError,
				"_compat_pickle.REVERSE_NAME_MAPPING values "+
					"should be 2-tuples, not %.200s",
				Py_TYPE(item).TpName)
			return -1
		}
		fixedModuleName := PyTuple_GET_ITEM(asTuple(item), 0)
		fixedGlobalName := PyTuple_GET_ITEM(asTuple(item), 1)
		if !PyUnicode_Check(fixedModuleName) ||
			!PyUnicode_Check(fixedGlobalName) {
			PyErr_Format(ts, PyExc_RuntimeError,
				"_compat_pickle.REVERSE_NAME_MAPPING values "+
					"should be pairs of str, not (%.200s, %.200s)",
				Py_TYPE(fixedModuleName).TpName,
				Py_TYPE(fixedGlobalName).TpName)
			return -1
		}

		*moduleName = fixedModuleName
		*globalName = fixedGlobalName
		return 0
	} else if PyErr_Occurred(ts) != nil {
		return -1
	}

	item = PyDict_GetItemWithError(ts, st.import_mapping_3to2, *moduleName)
	if !item.IsNULL() {
		if !PyUnicode_Check(item) {
			PyErr_Format(ts, PyExc_RuntimeError,
				"_compat_pickle.REVERSE_IMPORT_MAPPING values "+
					"should be strings, not %.200s",
				Py_TYPE(item).TpName)
			return -1
		}
		*moduleName = item
	} else if PyErr_Occurred(ts) != nil {
		return -1
	}

	return 0
}

// save_global writes the global obj of the name name.
func save_global(ts *ThreadState, st *PickleState, self *PicklerObject, obj, name Value) int {
	var globalName Value
	var moduleName Value
	var dottedPath Value

	globalOp := []byte{opGLOBAL}

	if !name.IsNULL() {
		globalName = name
	} else {
		if PyObject_GetOptionalAttr(ts, obj, _Py_ID.__qualname__.value(), &globalName) < 0 {
			return -1
		}
		if globalName.IsNULL() {
			globalName = PyObject_GetAttr(ts, obj, _Py_ID.__name__.value())
			if globalName.IsNULL() {
				return -1
			}
		}
	}

	dottedPath = get_dotted_path(ts, globalName)
	if dottedPath.IsNULL() {
		return -1
	}
	switch mangle_dotted_path(ts, dottedPath) {
	case -1:
		return -1
	case 1:
		globalName = join_dotted_path(ts, dottedPath)
		if globalName.IsNULL() {
			return -1
		}
	}
	moduleName = whichmodule(ts, st, obj, globalName, dottedPath)
	if moduleName.IsNULL() {
		return -1
	}

	// genGlobal writes the GLOBAL or STACK_GLOBAL opcode of the global
	// (C's gen_global label).
	genGlobal := func() int {
		if self.proto >= 4 {
			stackGlobalOp := []byte{opSTACK_GLOBAL}

			if save(ts, st, self, moduleName, false) < 0 {
				return -1
			}
			if save(ts, st, self, globalName, false) < 0 {
				return -1
			}

			if _Pickler_Write(ts, self, stackGlobalOp) < 0 {
				return -1
			}
		} else {
			/* Generate a normal global opcode if we are using a pickle
			   protocol < 4, or if the object is not registered in the
			   extension registry.

			   Objects with multi-part __qualname__ are represented as
			   getattr(getattr(..., attrname1), attrname2). */
			var tupletwoOp byte
			if self.proto < 2 {
				tupletwoOp = opTUPLE
			} else {
				tupletwoOp = opTUPLE2
			}
			reduceOp := []byte{opREDUCE}
			if !dottedPath.IsNULL() {
				if PyList_GET_SIZE(asList(dottedPath)) > 1 {
					globalName = PyList_GET_ITEM(asList(dottedPath), 0)
				}
				for i := 1; i < PyList_GET_SIZE(asList(dottedPath)); i++ {
					if save(ts, st, self, st.getattr, false) < 0 ||
						(self.proto < 2 && pickleWriteOp(ts, self, opMARK) < 0) {
						return -1
					}
				}
			}

			if _Pickler_Write(ts, self, globalOp) < 0 {
				return -1
			}

			/* For protocol < 3 and if the user didn't request against doing
			   so, we convert module names to the old 2.x module names. */
			if self.proto < 3 && self.fixImports {
				if fix_imports(ts, st, &moduleName, &globalName) < 0 {
					return -1
				}
			}

			/* Since Python 3.0 now supports non-ASCII identifiers, we encode
			   both the module name and the global name using UTF-8. We do so
			   only when we are using the pickle protocol newer than version
			   3. This is to ensure compatibility with older Unpickler running
			   on Python 2.x. */
			var encoded Value
			if self.proto == 3 {
				encoded = PyUnicode_AsUTF8String(ts, moduleName)
			} else {
				encoded = PyUnicode_AsASCIIString(ts, moduleName)
			}
			if encoded.IsNULL() {
				if PyErr_ExceptionMatches(ts, PyExc_UnicodeEncodeError) {
					exc := PyErr_GetRaisedException(ts)
					PyErr_Format(ts, st.PicklingError,
						"can't pickle module identifier %R using "+
							"pickle protocol %i",
						moduleName, self.proto)
					_PyErr_ChainExceptions1(ts, exc)
				}
				return -1
			}
			if _Pickler_Write(ts, self, stringBytes(PyBytes_AS_STRING(encoded))) < 0 {
				return -1
			}
			if _Pickler_Write(ts, self, []byte("\n")) < 0 {
				return -1
			}

			/* Save the name of the module. */
			if self.proto == 3 {
				encoded = PyUnicode_AsUTF8String(ts, globalName)
			} else {
				encoded = PyUnicode_AsASCIIString(ts, globalName)
			}
			if encoded.IsNULL() {
				if PyErr_ExceptionMatches(ts, PyExc_UnicodeEncodeError) {
					exc := PyErr_GetRaisedException(ts)
					PyErr_Format(ts, st.PicklingError,
						"can't pickle global identifier %R using "+
							"pickle protocol %i",
						globalName, self.proto)
					_PyErr_ChainExceptions1(ts, exc)
				}
				return -1
			}
			if _Pickler_Write(ts, self, stringBytes(PyBytes_AS_STRING(encoded))) < 0 {
				return -1
			}
			if _Pickler_Write(ts, self, []byte("\n")) < 0 {
				return -1
			}

			if !dottedPath.IsNULL() {
				for i := 1; i < PyList_GET_SIZE(asList(dottedPath)); i++ {
					if save(ts, st, self, PyList_GET_ITEM(asList(dottedPath), i), false) < 0 ||
						_Pickler_Write(ts, self, []byte{tupletwoOp}) < 0 ||
						_Pickler_Write(ts, self, reduceOp) < 0 {
						return -1
					}
				}
			}
		}
		/* Memoize the object. */
		if memo_put(ts, st, self, obj) < 0 {
			return -1
		}
		return 0
	}

	if self.proto >= 2 {
		/* See whether this is in the extension registry, and if
		 * so generate an EXT opcode.
		 */
		var codeObj Value
		var pdata [5]byte

		extensionKey := PyTuple_Pack(moduleName, globalName)
		if extensionKey.IsNULL() {
			return -1
		}
		if PyDict_GetItemRef(ts, st.extension_registry, extensionKey, &codeObj) < 0 {
			return -1
		}
		if codeObj.IsNULL() {
			/* The object is not registered in the extension registry.
			   This is the most likely code path. */
			return genGlobal()
		}

		code := PyLong_AsLong(ts, codeObj)
		if code <= 0 || code > 0x7fffffff {
			/* Should never happen in normal circumstances, since the type and
			   the value of the code are checked in copyreg.add_extension(). */
			if PyErr_Occurred(ts) == nil {
				PyErr_Format(ts, PyExc_RuntimeError, "extension code %ld is out of range", code)
			}
			return -1
		}

		/* Generate an EXT opcode. */
		var n int
		if code <= 0xff {
			pdata[0] = opEXT1
			pdata[1] = byte(code)
			n = 2
		} else if code <= 0xffff {
			pdata[0] = opEXT2
			pdata[1] = byte(code & 0xff)
			pdata[2] = byte((code >> 8) & 0xff)
			n = 3
		} else {
			pdata[0] = opEXT4
			pdata[1] = byte(code & 0xff)
			pdata[2] = byte((code >> 8) & 0xff)
			pdata[3] = byte((code >> 16) & 0xff)
			pdata[4] = byte((code >> 24) & 0xff)
			n = 5
		}

		if _Pickler_Write(ts, self, pdata[:n]) < 0 {
			return -1
		}
		return 0
	}

	return genGlobal()
}

// save_singleton_type writes the type of a singleton as type(singleton).
func save_singleton_type(ts *ThreadState, st *PickleState, self *PicklerObject, obj, singleton Value) int {
	reduceValue := PyTuple_Pack(typeValue(&PyType_Type), PyTuple_Pack(singleton))
	if reduceValue.IsNULL() {
		return -1
	}
	return save_reduce(ts, st, self, reduceValue, obj)
}

// save_type writes the type obj.
func save_type(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {
	if Is(obj, typeValue(&_PyNone_Type)) {
		return save_singleton_type(ts, st, self, obj, Py_None)
	} else if Is(obj, typeValue(&PyEllipsis_Type)) {
		return save_singleton_type(ts, st, self, obj, Py_Ellipsis)
	} else if Is(obj, typeValue(&_PyNotImplemented_Type)) {
		return save_singleton_type(ts, st, self, obj, Py_NotImplemented)
	}
	return save_global(ts, st, self, obj, NULL)
}

// save_pers writes the persistent id of obj. It returns 1 when one was
// saved, 0 when none was, and -1 with an exception set on failure.
func save_pers(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {
	status := 0

	persidOp := []byte{opPERSID}
	binpersidOp := []byte{opBINPERSID}

	pid := PyObject_CallOneArg(ts, self.persistentID, obj)
	if pid.IsNULL() {
		return -1
	}

	if !Is(pid, Py_None) {
		if self.bin != 0 {
			if save(ts, st, self, pid, true) < 0 ||
				_Pickler_Write(ts, self, binpersidOp) < 0 {
				return -1
			}
		} else {
			pidStr := PyObject_Str(ts, pid)
			if pidStr.IsNULL() {
				return -1
			}

			/* XXX: Should it check whether the pid contains embedded
			   newlines? */
			if !PyUnicode_IS_ASCII(asStr(pidStr)) {
				PyErr_SetString(ts, st.PicklingError,
					"persistent IDs in protocol 0 must be "+
						"ASCII strings")
				return -1
			}

			if _Pickler_Write(ts, self, persidOp) < 0 ||
				_Pickler_Write(ts, self, PyUnicode_DATA(asStr(pidStr))[:PyUnicode_GET_LENGTH(asStr(pidStr))]) < 0 ||
				_Pickler_Write(ts, self, []byte("\n")) < 0 {
				return -1
			}
		}
		status = 1
	}

	return status
}

// get_class returns the __class__ of obj, or its type.
func get_class(ts *ThreadState, obj Value) Value {
	var cls Value
	if PyObject_GetOptionalAttr(ts, obj, _Py_ID.__class__.value(), &cls) == 0 {
		cls = typeValue(Py_TYPE(obj))
	}
	return cls
}

/* We're saving obj, and args is the 2-thru-6 tuple returned by the
 * appropriate __reduce__ method for obj.
 */

// save_reduce writes the reduction args of obj.
func save_reduce(ts *ThreadState, st *PickleState, self *PicklerObject, args, obj Value) int {
	var callable, argtup Value
	var state, listitems, dictitems, state_setter Value
	var useNewobj, useNewobjEx = false, false

	reduceOp := []byte{opREDUCE}
	buildOp := []byte{opBUILD}
	newobjOp := []byte{opNEWOBJ}
	newobjExOp := []byte{opNEWOBJ_EX}

	size := PyTuple_Size(ts, args)
	if size < 2 || size > 6 {
		PyErr_SetString(ts, st.PicklingError,
			"tuple returned by __reduce__ "+
				"must contain 2 through 6 elements")
		return -1
	}

	state = Py_None
	listitems = Py_None
	dictitems = Py_None
	state_setter = Py_None
	// PyArg_UnpackTuple(args, "save_reduce", 2, 6, ...)
	callable = PyTuple_GET_ITEM(asTuple(args), 0)
	argtup = PyTuple_GET_ITEM(asTuple(args), 1)
	if size > 2 {
		state = PyTuple_GET_ITEM(asTuple(args), 2)
	}
	if size > 3 {
		listitems = PyTuple_GET_ITEM(asTuple(args), 3)
	}
	if size > 4 {
		dictitems = PyTuple_GET_ITEM(asTuple(args), 4)
	}
	if size > 5 {
		state_setter = PyTuple_GET_ITEM(asTuple(args), 5)
	}

	if !PyCallable_Check(callable) {
		PyErr_Format(ts, st.PicklingError,
			"first item of the tuple returned by __reduce__ "+
				"must be callable, not %T", callable)
		return -1
	}
	if !PyTuple_Check(argtup) {
		PyErr_Format(ts, st.PicklingError,
			"second item of the tuple returned by __reduce__ "+
				"must be a tuple, not %T", argtup)
		return -1
	}

	if Is(state, Py_None) {
		state = NULL
	}

	if Is(listitems, Py_None) {
		listitems = NULL
	} else if !PyIter_Check(listitems) {
		PyErr_Format(ts, st.PicklingError,
			"fourth item of the tuple returned by __reduce__ "+
				"must be an iterator, not %T", listitems)
		return -1
	}

	if Is(dictitems, Py_None) {
		dictitems = NULL
	} else if !PyIter_Check(dictitems) {
		PyErr_Format(ts, st.PicklingError,
			"fifth item of the tuple returned by __reduce__ "+
				"must be an iterator, not %T", dictitems)
		return -1
	}

	if Is(state_setter, Py_None) {
		state_setter = NULL
	} else if !PyCallable_Check(state_setter) {
		PyErr_Format(ts, st.PicklingError,
			"sixth item of the tuple returned by __reduce__ "+
				"must be callable, not %T", state_setter)
		return -1
	}

	if self.proto >= 2 {
		var name Value

		if PyObject_GetOptionalAttr(ts, callable, _Py_ID.__name__.value(), &name) < 0 {
			return -1
		}
		if !name.IsNULL() && PyUnicode_Check(name) {
			useNewobjEx = _PyUnicode_Equal(asStr(name), _Py_ID.__newobj_ex__)
			if !useNewobjEx {
				useNewobj = _PyUnicode_Equal(asStr(name), _Py_ID.__newobj__)
			}
		}
	}

	if useNewobjEx {
		if PyTuple_GET_SIZE(asTuple(argtup)) != 3 {
			PyErr_Format(ts, st.PicklingError,
				"__newobj_ex__ expected 3 arguments, got %zd",
				PyTuple_GET_SIZE(asTuple(argtup)))
			return -1
		}

		cls := PyTuple_GET_ITEM(asTuple(argtup), 0)
		if !PyType_Check(cls) {
			PyErr_Format(ts, st.PicklingError,
				"first argument to __newobj_ex__() "+
					"must be a class, not %T", cls)
			return -1
		}
		args2 := PyTuple_GET_ITEM(asTuple(argtup), 1)
		if !PyTuple_Check(args2) {
			PyErr_Format(ts, st.PicklingError,
				"second argument to __newobj_ex__() "+
					"must be a tuple, not %T", args2)
			return -1
		}
		kwargs := PyTuple_GET_ITEM(asTuple(argtup), 2)
		if !PyDict_Check(kwargs) {
			PyErr_Format(ts, st.PicklingError,
				"third argument to __newobj_ex__() "+
					"must be a dict, not %T", kwargs)
			return -1
		}

		if self.proto >= 4 {
			if save(ts, st, self, cls, false) < 0 {
				_PyErr_FormatNote(ts, "when serializing %T class", obj)
				return -1
			}
			if save(ts, st, self, args2, false) < 0 ||
				save(ts, st, self, kwargs, false) < 0 {
				_PyErr_FormatNote(ts, "when serializing %T __new__ arguments", obj)
				return -1
			}
			if _Pickler_Write(ts, self, newobjExOp) < 0 {
				return -1
			}
		} else {
			newargs := PyTuple_New(PyTuple_GET_SIZE(asTuple(args2)) + 2)
			if newargs == nil {
				return -1
			}

			clsNew := PyObject_GetAttr(ts, cls, _Py_ID.__new__.value())
			if clsNew.IsNULL() {
				return -1
			}
			PyTuple_SET_ITEM(newargs, 0, clsNew)
			PyTuple_SET_ITEM(newargs, 1, cls)
			for i := 0; i < PyTuple_GET_SIZE(asTuple(args2)); i++ {
				item := PyTuple_GET_ITEM(asTuple(args2), i)
				PyTuple_SET_ITEM(newargs, i+2, item)
			}

			callableKwargs := PyObject_Call(ts, st.partial, newargs, asDict(kwargs))
			if callableKwargs.IsNULL() {
				return -1
			}

			emptyArgs := PyTuple_New(0)
			if emptyArgs == nil {
				return -1
			}

			if save(ts, st, self, callableKwargs, false) < 0 ||
				save(ts, st, self, emptyArgs.value(), false) < 0 {
				_PyErr_FormatNote(ts, "when serializing %T reconstructor", obj)
				return -1
			}
			if _Pickler_Write(ts, self, reduceOp) < 0 {
				return -1
			}
		}
	} else if useNewobj {
		/* Sanity checks. */
		if PyTuple_GET_SIZE(asTuple(argtup)) < 1 {
			PyErr_Format(ts, st.PicklingError,
				"__newobj__ expected at least 1 argument, got %zd",
				PyTuple_GET_SIZE(asTuple(argtup)))
			return -1
		}

		cls := PyTuple_GET_ITEM(asTuple(argtup), 0)
		if !PyType_Check(cls) {
			PyErr_Format(ts, st.PicklingError,
				"first argument to __newobj__() "+
					"must be a class, not %T", cls)
			return -1
		}

		if !obj.IsNULL() {
			objClass := get_class(ts, obj)
			if objClass.IsNULL() {
				return -1
			}
			if !Is(objClass, cls) {
				PyErr_Format(ts, st.PicklingError,
					"first argument to __newobj__() "+
						"must be %R, not %R", objClass, cls)
				return -1
			}
		}

		/* Save the class and its __new__ arguments. */
		if save(ts, st, self, cls, false) < 0 {
			_PyErr_FormatNote(ts, "when serializing %T class", obj)
			return -1
		}

		newargtup := PyTuple_GetSlice(ts, argtup, 1, PyTuple_GET_SIZE(asTuple(argtup)))
		if newargtup.IsNULL() {
			return -1
		}

		p := save(ts, st, self, newargtup, false)
		if p < 0 {
			_PyErr_FormatNote(ts, "when serializing %T __new__ arguments", obj)
			return -1
		}

		/* Add NEWOBJ opcode. */
		if _Pickler_Write(ts, self, newobjOp) < 0 {
			return -1
		}
	} else { /* Not using NEWOBJ. */
		if save(ts, st, self, callable, false) < 0 {
			_PyErr_FormatNote(ts, "when serializing %T reconstructor", obj)
			return -1
		}
		if save(ts, st, self, argtup, false) < 0 {
			_PyErr_FormatNote(ts, "when serializing %T reconstructor arguments", obj)
			return -1
		}
		if _Pickler_Write(ts, self, reduceOp) < 0 {
			return -1
		}
	}

	/* obj can be NULL when save_reduce() is used directly. A NULL obj means
	   the caller do not want to memoize the object. Not particularly useful,
	   but that is to mimic the behavior save_reduce() in pickle.py when
	   obj is None. */
	if !obj.IsNULL() {
		/* If the object is already in the memo, this means it is
		   recursive. In this case, throw away everything we put on the
		   stack, and fetch the object back from the memo. */
		if _, inMemo := PyMemoTable_Get(self.memo, obj); inMemo {

			if pickleWriteOp(ts, self, opPOP) < 0 {
				return -1
			}
			if memo_get(ts, st, self, obj) < 0 {
				return -1
			}

			return 0
		} else if memo_put(ts, st, self, obj) < 0 {
			return -1
		}
	}

	if !listitems.IsNULL() && batch_list(ts, st, self, listitems, obj) < 0 {
		return -1
	}

	if !dictitems.IsNULL() && batch_dict(ts, st, self, dictitems, obj) < 0 {
		return -1
	}

	if !state.IsNULL() {
		if state_setter.IsNULL() {
			if save(ts, st, self, state, false) < 0 {
				_PyErr_FormatNote(ts, "when serializing %T state", obj)
				return -1
			}
			if _Pickler_Write(ts, self, buildOp) < 0 {
				return -1
			}
		} else {
			/* If a state_setter is specified, call it instead of load_build to
			 * update obj's with its previous state.
			 * The first 4 save/write instructions push state_setter and its
			 * tuple of expected arguments (obj, state) onto the stack. The
			 * REDUCE opcode triggers the state_setter(obj, state) function
			 * call. Finally, because state-updating routines only do in-place
			 * modification, the whole operation has to be stack-transparent.
			 * Thus, we finally pop the call's output from the stack.*/

			tupletwoOp := []byte{opTUPLE2}
			if save(ts, st, self, state_setter, false) < 0 {
				_PyErr_FormatNote(ts, "when serializing %T state setter", obj)
				return -1
			}
			if save(ts, st, self, obj, false) < 0 {
				return -1
			}
			if save(ts, st, self, state, false) < 0 {
				_PyErr_FormatNote(ts, "when serializing %T state", obj)
				return -1
			}
			if _Pickler_Write(ts, self, tupletwoOp) < 0 ||
				_Pickler_Write(ts, self, reduceOp) < 0 ||
				pickleWriteOp(ts, self, opPOP) < 0 {
				return -1
			}
		}
	}
	return 0
}

// save writes the object obj. The extra persSave argument is necessary
// to avoid calling save_pers() on its returned object.
func save(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value, persSave bool) int {
	var reduceFunc Value
	var reduceValue Value
	status := 0

	// _Pickler_OpcodeBoundary(self). orochi: C's compiler puts the test of
	// this static function in place; Go does not inline the function, so
	// the test is here and the call only commits a full frame.
	if self.framing && self.frameStart != -1 &&
		self.outputLen-self.frameStart-FRAME_HEADER_SIZE >= FRAME_SIZE_TARGET &&
		_Pickler_OpcodeBoundary(ts, self) < 0 {
		return -1
	}

	/* The extra pers_save argument is necessary to avoid calling save_pers()
	   on its returned object. */
	if !persSave && !self.persistentID.IsNULL() {
		/* save_pers() returns:
		   -1   to signal an error;
		    0   if it did nothing successfully;
		    1   if a persistent id was saved.
		*/
		if status = save_pers(ts, st, self, obj); status != 0 {
			return status
		}
	}

	typ := Py_TYPE(obj)

	/* Atom types; these aren't memoized, so don't check the memo. */

	if Is(obj, Py_None) {
		return save_none(ts, self, obj)
	} else if Is(obj, Py_False) || Is(obj, Py_True) {
		return save_bool(ts, self, obj)
	} else if typ == &PyLong_Type {
		return save_long(ts, self, obj)
	} else if typ == &PyFloat_Type {
		return save_float(ts, self, obj)
	}

	/* Check the memo to see if it has the object. If so, generate
	   a GET (or BINGET) opcode, instead of pickling the object
	   once again. */
	if value, inMemo := PyMemoTable_Get(self.memo, obj); inMemo {
		return pickleWriteGet(ts, st, self, value)
	}

	if typ == &PyBytes_Type {
		return save_bytes(ts, st, self, obj)
	} else if typ == &PyUnicode_Type {
		return save_unicode(ts, st, self, obj)
	}

	/* We're only calling _Py_EnterRecursiveCall here so that atomic
	   types above are pickled faster. */
	if _Py_CheckVisit(ts) || _Py_EnterRecursiveCallTstate(ts, " while pickling an object") != 0 {
		return -1
	}

	if typ == &PyDict_Type {
		status = save_dict(ts, st, self, obj)
		goto done
	} else if typ == &PySet_Type {
		status = save_set(ts, st, self, obj)
		goto done
	} else if typ == &PyFrozenSet_Type {
		status = save_frozenset(ts, st, self, obj)
		goto done
	} else if typ == &PyList_Type {
		status = save_list(ts, st, self, obj)
		goto done
	} else if typ == &PyTuple_Type {
		status = save_tuple(ts, st, self, obj)
		goto done
	} else if typ == &PyByteArray_Type {
		status = save_bytearray(ts, st, self, obj)
		goto done
	} else if typ == &PyPickleBuffer_Type {
		status = save_picklebuffer(ts, st, self, obj)
		goto done
	}

	/* Now, check reducer_override.  If it returns NotImplemented,
	 * fallback to save_type or save_global, and then perhaps to the
	 * regular reduction mechanism.
	 */
	if !self.reducerOverride.IsNULL() {
		reduceValue = PyObject_CallOneArg(ts, self.reducerOverride, obj)
		if reduceValue.IsNULL() {
			goto error
		}
		if !Is(reduceValue, Py_NotImplemented) {
			goto reduce
		}
		reduceValue = NULL
	}

	if typ == &PyType_Type {
		status = save_type(ts, st, self, obj)
		goto done
	} else if typ == &PyFunction_Type {
		status = save_global(ts, st, self, obj, NULL)
		goto done
	}

	/* Get a reduction callable, and call it.  This may come from
	 * self.dispatch_table, copyreg.dispatch_table, the object's
	 * __reduce_ex__ method, or the object's __reduce__ method.
	 */
	if self.dispatchTable.IsNULL() {
		reduceFunc = PyDict_GetItemWithError(ts, st.dispatch_table, typeValue(typ))
		if reduceFunc.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				goto error
			}
		}
	} else if PyMapping_GetOptionalItem(ts, self.dispatchTable, typeValue(typ), &reduceFunc) < 0 {
		goto error
	}

	if !reduceFunc.IsNULL() {
		reduceValue = _Pickle_FastCall(ts, reduceFunc, obj)
	} else if PyType_IsSubtype(typ, &PyType_Type) {
		status = save_global(ts, st, self, obj, NULL)
		goto done
	} else {
		/* Check for a __reduce_ex__ method. */
		if PyObject_GetOptionalAttr(ts, obj, _Py_ID.__reduce_ex__.value(), &reduceFunc) < 0 {
			goto error
		}
		if !reduceFunc.IsNULL() {
			proto := PyLong_FromLong(int64(self.proto))
			reduceValue = _Pickle_FastCall(ts, reduceFunc, proto)
		} else {
			/* Check for a __reduce__ method. */
			if PyObject_GetOptionalAttr(ts, obj, _Py_ID.__reduce__.value(), &reduceFunc) < 0 {
				goto error
			}
			if !reduceFunc.IsNULL() {
				reduceValue = PyObject_CallNoArgs(ts, reduceFunc)
			} else {
				PyErr_Format(ts, st.PicklingError,
					"Can't pickle %T object", obj)
				goto error
			}
		}
	}

	if reduceValue.IsNULL() {
		goto error
	}

reduce:
	if PyUnicode_Check(reduceValue) {
		status = save_global(ts, st, self, obj, reduceValue)
		goto done
	}

	if !PyTuple_Check(reduceValue) {
		PyErr_Format(ts, st.PicklingError,
			"__reduce__ must return a string or tuple, not %T", reduceValue)
		_PyErr_FormatNote(ts, "when serializing %T object", obj)
		goto error
	}

	status = save_reduce(ts, st, self, reduceValue, obj)
	if status < 0 {
		_PyErr_FormatNote(ts, "when serializing %T object", obj)
	}
	goto done

error:
	status = -1
done:

	_Py_LeaveRecursiveCall(ts)

	return status
}

// persistent_id is the persistent_id method of a Pickler: None.
func persistent_id(ts *ThreadState, self, obj Value) Value {
	return Py_None
}

// dump writes the pickle of obj to the output of self.
func dump(ts *ThreadState, st *PickleState, self *PicklerObject, obj Value) int {
	status := -1

	/* Cache the persistent_id method. */
	tmp := PyObject_GetAttr(ts, valueOf(self), _Py_ID.persistent_id.value())
	if tmp.IsNULL() {
		goto error
	}
	if PyCFunction_Check(tmp) {
		cf := cast[PyCFunctionObject](tmp.O)
		/* The unmodified persistent_id method of the Pickler type itself
		   resolves to a builtin function bound to self whose methoddef
		   has the name and flags of the entry of Pickler_methods: the
		   only way to obtain one is the binding of that descriptor, as
		   the binding of a descriptor is the only way a builtin method
		   object is made (C compares the C function pointer with
		   persistent_id). */
		if Is(cf.mSelf, valueOf(self)) && cf.mMl.MlName == "persistent_id" &&
			cf.mMl.MlFlags == METH_O {
			tmp = NULL
		}
	}
	self.persistentID = tmp

	/* Cache the reducer_override method, if it exists. reducer_override is
	   not persistent_id, so the lookup of a type whose tp_getattro is
	   Pickler_getattr is the lookup of PyObject_GenericGetAttr, whose
	   missing-attribute error PyObject_GetOptionalAttr would clear: look
	   it up with the error suppressed. */
	{
		var ro Value
		if isFunc(Py_TYPE(valueOf(self)).TpGetattro, Pickler_getattr) {
			ro = _PyObject_GenericGetAttrWithDict(ts, valueOf(self), asStr(_Py_ID.reducer_override.value()), nil, true)
			if ro.IsNULL() && PyErr_Occurred(ts) != nil {
				goto error
			}
		} else {
			if PyObject_GetOptionalAttr(ts, valueOf(self), _Py_ID.reducer_override.value(), &ro) < 0 {
				goto error
			}
		}
		self.reducerOverride = ro
	}

	if self.proto >= 2 {
		header := []byte{opPROTO, byte(self.proto)}
		if _Pickler_Write(ts, self, header) < 0 {
			goto error
		}
		if self.proto >= 4 {
			self.framing = true
		}
	}

	if save(ts, st, self, obj, false) < 0 ||
		pickleWriteOp(ts, self, opSTOP) < 0 {
		goto error
	}
	_Pickler_CommitFrame(self)

	// Success
	status = 0

error:
	self.framing = false

	/* Break the reference cycle we generated at the beginning this function
	 * call when setting the persistent_id and the reducer_override attributes
	 * of the Pickler instance to a bound method of the same instance.
	 * This is important as the Pickler instance holds a reference to each
	 * object it has pickled (through its memo): thus, these objects won't
	 * be garbage-collected as long as the Pickler itself is not collected. */
	self.persistentID = NULL
	self.reducerOverride = NULL
	return status
}

/* Temporary helper for calling self.find_class().

   XXX: It would be nice to able to avoid Python function call overhead, by
   using directly the C version of find_class(), when find_class() is not
   overridden by a subclass. Although, this could become rather hackish. A
   simpler optimization would be to call the C function when self is not a
   subclass instance. */

// find_class calls the find_class method of self.
func find_class(ts *ThreadState, self *UnpicklerObject, moduleName, globalName Value) Value {
	return PyObject_CallMethodObjArgs(ts, valueOf(self), _Py_ID.find_class.value(),
		moduleName, globalName)
}

// marker pops the topmost mark of the mark stack.
func marker(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	if self.numMarks < 1 {
		PyErr_SetString(ts, st.UnpicklingError, "could not find MARK")
		return -1
	}

	self.numMarks--
	mark := self.marks[self.numMarks]
	self.stack.markSet = self.numMarks != 0
	if self.numMarks != 0 {
		self.stack.fence = self.marks[self.numMarks-1]
	} else {
		self.stack.fence = 0
	}
	return mark
}

// load_none pushes None.
func load_none(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	Pdata_push(self.stack, Py_None)
	return 0
}

// load_int pushes the int of the INT opcode.
func load_int(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	var value Value

	s, length := _Unpickler_Readline(ts, st, self)
	if length < 0 {
		return -1
	}
	if length < 2 {
		return bad_readline(ts, st)
	}

	// x = strtol(s, &endptr, 10) with errno (orochi: strconv of the prefix)
	cs := cstringOf(s)
	x, endptr, errno := strtolBytes(cs)

	// orochi: C checks *endptr != '\n' && *endptr != '\0'; the end of
	// the Go slice is the NUL.
	var endch byte
	if endptr < len(cs) {
		endch = cs[endptr]
	}
	if errno || (endch != '\n' && endch != 0) {
		/* Hm, maybe we've got something long.  Let's try reading
		 * it as a Python int object. */
		var errPos int
		value, errPos = PyLong_FromString(ts, string(cs), 10)
		_ = errPos
		if value.IsNULL() {
			PyErr_SetString(ts, PyExc_ValueError,
				"could not convert string to int")
			return -1
		}
	} else {
		if length == 3 && s[0] == '0' && (s[1] == '0' || s[1] == '1') {
			value = PyBool_FromLong(x != 0)
		} else {
			value = PyLong_FromLong(x)
		}
	}

	Pdata_push(self.stack, value)
	return 0
}

// cstringOf returns the bytes of the line s up to its first NUL: C reads
// the line as a NUL-terminated char *, which strtol, PyLong_FromString and
// PyOS_string_to_double stop at (a NUL inside the line of an opcode that
// parses its text is the end of its text).
func cstringOf(s []byte) []byte {
	for i, c := range s {
		if c == 0 {
			return s[:i]
		}
	}
	return s
}

// strtolBytes parses the signed decimal integer at the start of s as C's
// strtol(s, &endptr, 10) does, reporting the end offset and errno: no
// digits, or an overflow (which the callers of load_int handle by falling
// back to PyLong_FromString, as C's fallback does).
func strtolBytes(s []byte) (x int64, endptr int, errno bool) {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' ||
		s[i] == '\v' || s[i] == '\f' || s[i] == '\r') {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	start := i
	var v uint64
	overflow := false
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		d := uint64(s[i] - '0')
		if v > (mathMaxUint64-d)/10 {
			overflow = true
		} else if !overflow {
			v = v*10 + d
		}
		i++
	}
	if i == start {
		// no digits: strtol returns 0 and endptr is s itself
		return 0, 0, false
	}
	lim := uint64(mathMaxInt64)
	if neg {
		lim++
	}
	if overflow || v > lim {
		// ERANGE
		return 0, i, true
	}
	if neg {
		return -int64(v), i, false
	}
	return int64(v), i, false
}

const mathMaxUint64 = ^uint64(0)

const mathMaxInt64 = int64(^uint64(0) >> 1)

// load_bool pushes the bool boolean.
func load_bool(ts *ThreadState, st *PickleState, self *UnpicklerObject, boolean Value) int {
	// assert(boolean == Py_True || boolean == Py_False)
	Pdata_push(self.stack, boolean)
	return 0
}

/* s contains x bytes of an unsigned little-endian integer.  Return its value
 * as a C Py_ssize_t, or -1 if it's higher than maxSsize.
 */

// calc_binsize returns the unsigned little-endian integer of the nbytes
// of bytes, or -1 if it does not fit an int.
func calc_binsize(bytes_ []byte, nbytes int) int {
	if nbytes > 8 {
		/* Check for integer overflow.  BINBYTES8 and BINUNICODE8 opcodes
		 * have 64-bit size that can't be represented on 32-bit platform.
		 */
		for i := 8; i < nbytes; i++ {
			if bytes_[i] != 0 {
				return -1
			}
		}
		nbytes = 8
	}
	var x uint64
	for i := 0; i < nbytes; i++ {
		x |= uint64(bytes_[i]) << (8 * i)
	}

	if x > mathMaxInt64uint {
		return -1
	}
	return int(x)
}

const mathMaxInt64uint = uint64(mathMaxInt64)

/* s contains x bytes of a little-endian integer.  Return its value as a
 * C int.  Obscure:  when x is 1 or 2, this is an unsigned little-endian
 * int, but when x is 4 it's a signed one.  This is a historical source
 * of x-platform bugs.
 */

// calc_binint returns the little-endian integer of the nbytes of bytes:
// unsigned for 1 and 2 bytes, signed for 4.
func calc_binint(bytes_ []byte, nbytes int) int64 {
	var x int64

	for i := 0; i < nbytes; i++ {
		x |= int64(bytes_[i]) << (8 * i)
	}

	/* Unlike BININT1 and BININT2, BININT (more accurately BININT4)
	 * is signed, so on a box with longs bigger than 4 bytes we need
	 * to extend a BININT's sign bit to the full width.
	 */
	if nbytes == 4 {
		x |= -(x & (1 << 31))
	}

	return x
}

// load_binintx pushes the int of the size bytes of s.
func load_binintx(self *UnpicklerObject, s []byte, size int) int {
	x := calc_binint(s, size)
	value := PyLong_FromLong(x)

	Pdata_push(self.stack, value)
	return 0
}

// load_binint pushes the int of a BININT opcode.
func load_binint(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, n := _Unpickler_Read(ts, self, st, 4)
	if n < 0 {
		return -1
	}

	return load_binintx(self, s, 4)
}

// load_binint1 pushes the int of a BININT1 opcode.
func load_binint1(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, n := _Unpickler_Read(ts, self, st, 1)
	if n < 0 {
		return -1
	}

	return load_binintx(self, s, 1)
}

// load_binint2 pushes the int of a BININT2 opcode.
func load_binint2(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, n := _Unpickler_Read(ts, self, st, 2)
	if n < 0 {
		return -1
	}

	return load_binintx(self, s, 2)
}

// load_long pushes the int of a LONG opcode.
func load_long(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, length := _Unpickler_Readline(ts, st, self)
	if length < 0 {
		return -1
	}
	if length < 2 {
		return bad_readline(ts, st)
	}

	/* s[len-2] will usually be 'L' (and s[len-1] is '\n'); we need to remove
	   the 'L' before calling PyLong_FromString.  In order to maintain
	   compatibility with Python 3.0.0, we don't actually *require*
	   the 'L' to be present. */
	line := s
	if s[length-2] == 'L' {
		/* C writes a NUL over the 'L'; orochi: s is the input itself, which
		   it must not change, so the NUL is the end of the slice. */
		line = s[:length-2]
		self.inputLineSize = len(line) + 1
	}
	value, _ := PyLong_FromString(ts, string(cstringOf(line)), 10)
	if value.IsNULL() {
		return -1
	}

	Pdata_push(self.stack, value)
	return 0
}

/* 'size' bytes contain the # of bytes of little-endian 256's-complement
 * data following.
 */

// load_counted_long pushes the int of a LONG1 or LONG4 opcode.
func load_counted_long(ts *ThreadState, st *PickleState, self *UnpicklerObject, size int) int {
	var value Value

	// assert(size == 1 || size == 4)
	nbytes, n := _Unpickler_Read(ts, self, st, size)
	if n < 0 {
		return -1
	}

	size = int(calc_binint(nbytes, size))
	if size < 0 {
		/* Corrupt or hostile pickle -- we never write one like this */
		PyErr_SetString(ts, st.UnpicklingError,
			"LONG pickle has negative byte count")
		return -1
	}

	if size == 0 {
		value = PyLong_FromLong(0)
	} else {
		/* Read the raw little-endian bytes and convert. */
		pdata, n := _Unpickler_Read(ts, self, st, size)
		if n < 0 {
			return -1
		}
		if size <= 8 {
			// orochi: the int that a value holds.
			x := uint64(int64(int8(pdata[size-1])))
			for i := size - 2; i >= 0; i-- {
				x = x<<8 | uint64(pdata[i])
			}
			value = MakeInt(int64(x))
		} else {
			value = _PyLong_FromByteArray(ts, pdata, true, true)
		}
	}
	if value.IsNULL() {
		return -1
	}
	Pdata_push(self.stack, value)
	return 0
}

// load_float pushes the float of a FLOAT opcode.
func load_float(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	var endptr int

	s, length := _Unpickler_Readline(ts, st, self)
	if length < 0 {
		return -1
	}
	if length < 2 {
		return bad_readline(ts, st)
	}

	s = cstringOf(s)
	d := PyOS_string_to_double(ts, string(s), &endptr, PyExc_OverflowError)
	if d == -1.0 && PyErr_Occurred(ts) != nil {
		return -1
	}
	// orochi: C checks *endptr != '\n' && *endptr != '\0'; the end of
	// the Go string is the NUL.
	if endptr < len(s) && s[endptr] != '\n' {
		PyErr_SetString(ts, PyExc_ValueError, "could not convert string to float")
		return -1
	}
	value := PyFloat_FromDouble(d)

	Pdata_push(self.stack, value)
	return 0
}

// load_binfloat pushes the float of a BINFLOAT opcode.
func load_binfloat(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, n := _Unpickler_Read(ts, self, st, 8)
	if n < 0 {
		return -1
	}

	x := PyFloat_Unpack8(s, 0)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		return -1
	}

	value := PyFloat_FromDouble(x)

	Pdata_push(self.stack, value)
	return 0
}

// load_string pushes the str of a STRING opcode.
func load_string(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	var obj Value

	s, length := _Unpickler_Readline(ts, st, self)
	if length < 0 {
		return -1
	}
	/* Strip the newline */
	length--
	/* Strip outermost quotes */
	var p []byte
	if length >= 2 && s[0] == s[length-1] && (s[0] == '\'' || s[0] == '"') {
		p = s[1:]
		length -= 2
	} else {
		PyErr_SetString(ts, st.UnpicklingError,
			"the STRING opcode argument must be quoted")
		return -1
	}
	// assert(len >= 0)

	/* Use the PyBytes API to decode the string, since that is what is used
	   to encode, and then coerce the result to Unicode. */
	text, ok := copiedString(ts, p[:length])
	if !ok {
		return -1
	}
	bytes_ := PyBytes_DecodeEscape(ts, text, cstring{}, 0, cstring{})
	if bytes_.IsNULL() {
		return -1
	}

	/* Leave the Python 2.x strings as bytes if the *encoding* given to the
	   Unpickler was 'bytes'. Otherwise, convert them to unicode. */
	if self.encoding == "bytes" {
		obj = bytes_
	} else {
		obj = PyUnicode_FromEncodedObject(ts, bytes_, cstr(self.encoding), cstr(self.errors))
		if obj.IsNULL() {
			return -1
		}
	}

	Pdata_push(self.stack, obj)
	return 0
}

// load_counted_binstring pushes the str or bytes of a BINSTRING or
// SHORT_BINSTRING opcode.
func load_counted_binstring(ts *ThreadState, st *PickleState, self *UnpicklerObject, nbytes int) int {
	var obj Value

	s, n := _Unpickler_Read(ts, self, st, nbytes)
	if n < 0 {
		return -1
	}

	size := calc_binint(s, nbytes)
	if size < 0 {
		PyErr_SetString(ts, st.UnpicklingError,
			"BINSTRING pickle has negative byte count")
		return -1
	}

	data, n2 := _Unpickler_Read(ts, self, st, int(size))
	if n2 < 0 {
		return -1
	}

	/* Convert Python 2.x strings to bytes if the *encoding* given to the
	   Unpickler was 'bytes'. Otherwise, convert them to unicode. */
	if self.encoding == "bytes" {
		if largeRefused(ts, len(data)) {
			return -1
		}
		obj = bytesCopy(data)
	} else {
		text, ok := copiedString(ts, data)
		if !ok {
			return -1
		}
		obj = PyUnicode_Decode(ts, text, cstr(self.encoding), cstr(self.errors))
	}
	if obj.IsNULL() {
		return -1
	}

	Pdata_push(self.stack, obj)
	return 0
}

// load_counted_binbytes pushes the bytes of a BINBYTES, SHORT_BINBYTES or
// BINBYTES8 opcode.
func load_counted_binbytes(ts *ThreadState, st *PickleState, self *UnpicklerObject, nbytes int) int {
	s, n := _Unpickler_Read(ts, self, st, nbytes)
	if n < 0 {
		return -1
	}

	size := calc_binsize(s, nbytes)
	if size < 0 {
		PyErr_Format(ts, PyExc_OverflowError,
			"BINBYTES exceeds system's maximum size of %zd bytes",
			maxSsize)
		return -1
	}

	cursize := min(size, MIN_READ_BUF_SIZE)
	prevsize := 0
	bytes_ := PyBytes_FromStringAndSizeNULL(ts, cursize)
	if bytes_.IsNULL() {
		return -1
	}
	for {
		if _Unpickler_ReadInto(ts, st, self,
			bytesData(bytes_)[prevsize:cursize], cursize-prevsize) < 0 {
			return -1
		}
		if cursize >= size {
			break
		}
		prevsize = cursize
		cursize += min(cursize, size-cursize)
		if _PyBytes_Resize(ts, &bytes_, cursize) < 0 {
			return -1
		}
	}

	if self.leaked {
		bytes_ = bytesCopy(bytesData(bytes_)) // orochi: memory of its own
	}
	Pdata_push(self.stack, bytes_)
	return 0
}

// load_counted_bytearray pushes the bytearray of a BYTEARRAY8 opcode.
func load_counted_bytearray(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, n := _Unpickler_Read(ts, self, st, 8)
	if n < 0 {
		return -1
	}

	size := calc_binsize(s, 8)
	if size < 0 {
		PyErr_Format(ts, PyExc_OverflowError,
			"BYTEARRAY8 exceeds system's maximum size of %zd bytes",
			maxSsize)
		return -1
	}

	cursize := min(size, MIN_READ_BUF_SIZE)
	prevsize := 0
	bytearray := PyByteArray_FromStringAndSize(ts, nil, cursize)
	if bytearray.IsNULL() {
		return -1
	}
	for {
		str := PyByteArray_AS_STRING(bytearray)
		if _Unpickler_ReadInto(ts, st, self,
			str[prevsize:cursize], cursize-prevsize) < 0 {
			return -1
		}
		if cursize >= size {
			break
		}
		prevsize = cursize
		cursize += min(cursize, size-cursize)
		if PyByteArray_Resize(ts, bytearray, cursize) < 0 {
			return -1
		}
	}

	if self.leaked {
		// orochi: memory of its own, which take_bytes() may give away.
		data := PyByteArray_AS_STRING(bytearray)[:size]
		if bytearray = PyByteArray_FromStringAndSize(ts, data, size); bytearray.IsNULL() {
			return -1
		}
	}
	Pdata_push(self.stack, bytearray)
	return 0
}

// load_next_buffer pushes the next out-of-band buffer.
func load_next_buffer(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	if self.buffers.IsNULL() {
		PyErr_SetString(ts, st.UnpicklingError,
			"pickle stream refers to out-of-band data "+
				"but no *buffers* argument was given")
		return -1
	}
	buf := PyIter_Next(ts, self.buffers)
	if buf.IsNULL() {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, st.UnpicklingError,
				"not enough out-of-band buffers")
		}
		return -1
	}

	Pdata_push(self.stack, buf)
	return 0
}

// load_readonly_buffer makes the topmost buffer of the stack read-only.
func load_readonly_buffer(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	length := len(self.stack.data)
	if length <= self.stack.fence {
		return Pdata_stack_underflow(ts, st, self.stack)
	}

	obj := self.stack.data[length-1]
	view := PyMemoryView_FromObject(ts, obj)
	if view.IsNULL() {
		return -1
	}
	if PyMemoryView_GET_BUFFER(view).Readonly == 0 {
		/* Original object is writable */
		PyMemoryView_GET_BUFFER(view).Readonly = 1
		self.stack.data[length-1] = view
	}
	/* else: Original object is read-only, no need to replace it */
	return 0
}

// load_unicode pushes the str of a UNICODE opcode.
func load_unicode(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, length := _Unpickler_Readline(ts, st, self)
	if length < 0 {
		return -1
	}
	if length < 1 {
		return bad_readline(ts, st)
	}

	text, ok := copiedString(ts, s[:length-1])
	if !ok {
		return -1
	}
	str := PyUnicode_DecodeRawUnicodeEscape(ts, text, cstring{})
	if str.IsNULL() {
		return -1
	}

	Pdata_push(self.stack, str)
	return 0
}

// load_counted_binunicode pushes the str of a BINUNICODE,
// SHORT_BINUNICODE or BINUNICODE8 opcode.
func load_counted_binunicode(ts *ThreadState, st *PickleState, self *UnpicklerObject, nbytes int) int {
	s, n := _Unpickler_Read(ts, self, st, nbytes)
	if n < 0 {
		return -1
	}

	size := calc_binsize(s, nbytes)
	if size < 0 {
		PyErr_Format(ts, PyExc_OverflowError,
			"BINUNICODE exceeds system's maximum size of %zd bytes",
			maxSsize)
		return -1
	}

	data, n2 := _Unpickler_Read(ts, self, st, size)
	if n2 < 0 {
		return -1
	}

	if size > 1 && size <= strInlineSize {
		// orochi: most strs of data are short and ASCII. One pass over them,
		// eight bytes at a time, checks and copies them.
		s := newStrAlloc(size, PyUnicode_1BYTE_KIND, true)
		to := unsafe.Pointer(&s.inlineData[0])
		var all uint64
		i := 0
		for ; i+8 <= len(data); i += 8 {
			w := binary.LittleEndian.Uint64(data[i:])
			all |= w
			putWord(to, i, w)
		}
		if rest := data[i:]; len(rest) != 0 {
			var w uint64
			for k := len(rest) - 1; k >= 0; k-- {
				w = w<<8 | uint64(rest[k])
			}
			all |= w
			putWord(to, i, w)
		}
		if all&0x8080808080808080 == 0 {
			Pdata_push(self.stack, s.value())
			return 0
		}
	}

	str := PyUnicode_DecodeUTF8Bytes(ts, data, cstr("surrogatepass"))
	if str.IsNULL() {
		return -1
	}

	Pdata_push(self.stack, str)
	return 0
}

// load_counted_tuple pushes a tuple of the len topmost items of the
// stack.
func load_counted_tuple(ts *ThreadState, st *PickleState, self *UnpicklerObject, length int) int {
	if len(self.stack.data) < length {
		return Pdata_stack_underflow(ts, st, self.stack)
	}

	tuple := Pdata_poptuple(ts, st, self.stack, len(self.stack.data)-length)
	if tuple == nil {
		return -1
	}
	Pdata_push(self.stack, tuple.value())
	return 0
}

// load_tuple pushes the tuple of a TUPLE opcode.
func load_tuple(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	i := marker(ts, st, self)
	if i < 0 {
		return -1
	}

	return load_counted_tuple(ts, st, self, len(self.stack.data)-i)
}

// load_empty_list pushes an empty list.
func load_empty_list(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	list := PyList_New(0)
	if list == nil {
		return -1
	}
	Pdata_push(self.stack, list.value())
	return 0
}

// load_empty_dict pushes an empty dict.
func load_empty_dict(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	dict := PyDict_New()
	Pdata_push(self.stack, dict)
	return 0
}

// load_empty_set pushes an empty set.
func load_empty_set(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	set := PySet_New(ts, NULL)
	if set.IsNULL() {
		return -1
	}
	Pdata_push(self.stack, set)
	return 0
}

// load_list pushes the list of a LIST opcode.
func load_list(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	i := marker(ts, st, self)
	if i < 0 || largeRefused(ts, (len(self.stack.data)-i)*sizeofValue) {
		return -1
	}

	list := Pdata_poplist(self.stack, i)
	if list == nil {
		return -1
	}
	Pdata_push(self.stack, list.value())
	return 0
}

// load_dict pushes the dict of a DICT opcode.
func load_dict(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	i := marker(ts, st, self)
	if i < 0 {
		return -1
	}
	j := len(self.stack.data)

	dict := PyDict_New()

	if (j-i)%2 != 0 {
		PyErr_SetString(ts, st.UnpicklingError, "odd number of items for DICT")
		return -1
	}

	for k := i + 1; k < j; k += 2 {
		key := self.stack.data[k-1]
		value := self.stack.data[k]
		if PyDict_SetItem(ts, dict, key, value) < 0 {
			return -1
		}
	}
	Pdata_clear(self.stack, i)
	Pdata_push(self.stack, dict)
	return 0
}

// load_frozenset pushes the frozenset of a FROZENSET opcode.
func load_frozenset(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	i := marker(ts, st, self)
	if i < 0 {
		return -1
	}

	items := Pdata_poptuple(ts, st, self.stack, i)
	if items == nil {
		return -1
	}

	frozenset := PyFrozenSet_New(ts, items.value())
	if frozenset.IsNULL() {
		return -1
	}

	Pdata_push(self.stack, frozenset)
	return 0
}

// instantiate calls cls(*args), or cls.__new__(cls) for a class without
// arguments and no __getinitargs__.
func instantiate(ts *ThreadState, cls, args Value) Value {
	// assert(PyTuple_Check(args))
	if PyTuple_GET_SIZE(asTuple(args)) == 0 && PyType_Check(cls) {
		rc := PyObject_HasAttrWithError(ts, cls, _Py_ID.__getinitargs__.value())
		if rc < 0 {
			return NULL
		}
		if rc == 0 {
			return PyObject_CallMethodOneArg(ts, cls, _Py_ID.__new__.value(), cls)
		}
	}
	return PyObject_CallObject(ts, cls, args)
}

// load_obj pushes the object of an OBJ opcode.
func load_obj(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	i := marker(ts, st, self)
	if i < 0 {
		return -1
	}

	if len(self.stack.data)-i < 1 {
		return Pdata_stack_underflow(ts, st, self.stack)
	}

	args := Pdata_poptuple(ts, st, self.stack, i+1)
	if args == nil {
		return -1
	}

	cls := Pdata_pop(ts, st, self.stack)
	if cls.IsNULL() {
		return -1
	}
	obj := instantiate(ts, cls, args.value())
	if obj.IsNULL() {
		return -1
	}

	Pdata_push(self.stack, obj)
	return 0
}

// load_inst pushes the object of an INST opcode.
func load_inst(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	var cls Value
	var args *TupleObject
	var obj Value

	i := marker(ts, st, self)
	if i < 0 {
		return -1
	}
	s, length := _Unpickler_Readline(ts, st, self)
	if length < 0 {
		return -1
	}
	if length < 2 {
		return bad_readline(ts, st)
	}

	/* Here it is safe to use PyUnicode_DecodeASCII(), even though non-ASCII
	   identifiers are permitted in Python 3.0, since the INST opcode is only
	   supported by older protocols on Python 2.x. */
	moduleName := PyUnicode_DecodeASCII(ts, string(s[:length-1]), cstr("strict"))
	if moduleName.IsNULL() {
		return -1
	}

	s, length = _Unpickler_Readline(ts, st, self)
	if length >= 0 {
		if length < 2 {
			return bad_readline(ts, st)
		}
		className := PyUnicode_DecodeASCII(ts, string(s[:length-1]), cstr("strict"))
		if !className.IsNULL() {
			cls = find_class(ts, self, moduleName, className)
		}
	}

	if cls.IsNULL() {
		return -1
	}

	args = Pdata_poptuple(ts, st, self.stack, i)
	if args != nil {
		obj = instantiate(ts, cls, args.value())
	}

	if obj.IsNULL() {
		return -1
	}

	Pdata_push(self.stack, obj)
	return 0
}

// newobj_unpickling_error raises the UnpicklingError of a bad NEWOBJ or
// NEWOBJ_EX argument.
func newobj_unpickling_error(ts *ThreadState, st *PickleState, msg string, useKwargs bool,
	arg Value) {
	var which string
	if useKwargs {
		which = "NEWOBJ_EX"
	} else {
		which = "NEWOBJ"
	}
	PyErr_Format(ts, st.UnpicklingError, msg, which, Py_TYPE(arg).TpName)
}

// load_newobj pushes the object of a NEWOBJ or NEWOBJ_EX opcode.
func load_newobj(ts *ThreadState, st *PickleState, self *UnpicklerObject, useKwargs bool) int {
	var cls, args, kwargs Value
	var obj Value

	/* Stack is ... cls args [kwargs], and we want to call
	 * cls.__new__(cls, *args, **kwargs).
	 */
	if useKwargs {
		kwargs = Pdata_pop(ts, st, self.stack)
		if kwargs.IsNULL() {
			return -1
		}
	}
	args = Pdata_pop(ts, st, self.stack)
	if args.IsNULL() {
		return -1
	}
	cls = Pdata_pop(ts, st, self.stack)
	if cls.IsNULL() {
		return -1
	}

	err := -1
	if !PyType_Check(cls) {
		newobj_unpickling_error(ts, st,
			"%s class argument must be a type, not %.200s",
			useKwargs, cls)
		return err
	}
	if asType(cls).TpNew == nil {
		newobj_unpickling_error(ts, st,
			"%s class argument '%.200s' doesn't have __new__",
			useKwargs, cls)
		return err
	}
	if !PyTuple_Check(args) {
		newobj_unpickling_error(ts, st,
			"%s args argument must be a tuple, not %.200s",
			useKwargs, args)
		return err
	}
	if useKwargs && !PyDict_Check(kwargs) {
		newobj_unpickling_error(ts, st,
			"%s kwargs argument must be a dict, not %.200s",
			useKwargs, kwargs)
		return err
	}

	obj = asType(cls).TpNew(ts, asType(cls), asTuple(args), dictOrNil(kwargs))
	if obj.IsNULL() {
		return err
	}
	Pdata_push(self.stack, obj)
	return 0
}

// dictOrNil returns the dict of v, or nil when v is NULL.
func dictOrNil(v Value) *DictObject {
	if v.IsNULL() {
		return nil
	}
	return asDict(v)
}

// load_global pushes the global of a GLOBAL opcode.
func load_global(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	var global Value

	s, length := _Unpickler_Readline(ts, st, self)
	if length < 0 {
		return -1
	}
	if length < 2 {
		return bad_readline(ts, st)
	}
	moduleName := PyUnicode_DecodeUTF8(ts, string(s[:length-1]), cstr("strict"))
	if moduleName.IsNULL() {
		return -1
	}

	s, length = _Unpickler_Readline(ts, st, self)
	if length >= 0 {
		if length < 2 {
			return bad_readline(ts, st)
		}
		globalName := PyUnicode_DecodeUTF8(ts, string(s[:length-1]), cstr("strict"))
		if !globalName.IsNULL() {
			global = find_class(ts, self, moduleName, globalName)
		}
	}

	if global.IsNULL() {
		return -1
	}
	Pdata_push(self.stack, global)
	return 0
}

// load_stack_global pushes the global of a STACK_GLOBAL opcode.
func load_stack_global(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	globalName := Pdata_pop(ts, st, self.stack)
	if globalName.IsNULL() {
		return -1
	}
	moduleName := Pdata_pop(ts, st, self.stack)
	if moduleName.IsNULL() {
		return -1
	}
	if !PyUnicode_CheckExact(moduleName) ||
		!PyUnicode_CheckExact(globalName) {
		PyErr_SetString(ts, st.UnpicklingError, "STACK_GLOBAL requires str")
		return -1
	}
	global := find_class(ts, self, moduleName, globalName)
	if global.IsNULL() {
		return -1
	}
	Pdata_push(self.stack, global)
	return 0
}

// load_persid pushes the persistent object of a PERSID opcode.
func load_persid(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, length := _Unpickler_Readline(ts, st, self)
	if length < 0 {
		return -1
	}
	if length < 1 {
		return bad_readline(ts, st)
	}

	pid := PyUnicode_DecodeASCII(ts, string(s[:length-1]), cstr("strict"))
	if pid.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_UnicodeDecodeError) {
			PyErr_SetString(ts, st.UnpicklingError,
				"persistent IDs in protocol 0 must be "+
					"ASCII strings")
		}
		return -1
	}

	obj := PyObject_CallOneArg(ts, self.persistentLoad, pid)
	if obj.IsNULL() {
		return -1
	}

	Pdata_push(self.stack, obj)
	return 0
}

// load_binpersid pushes the persistent object of a BINPERSID opcode.
func load_binpersid(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	pid := Pdata_pop(ts, st, self.stack)
	if pid.IsNULL() {
		return -1
	}

	obj := PyObject_CallOneArg(ts, self.persistentLoad, pid)
	if obj.IsNULL() {
		return -1
	}

	Pdata_push(self.stack, obj)
	return 0
}

// load_pop pops the topmost item of the stack, or the mark.
func load_pop(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	length := len(self.stack.data)

	/* Note that we split the (pickle.py) stack into two stacks,
	 * an object stack and a mark stack. We have to be clever and
	 * pop the right one. We do this by looking at the top of the
	 * mark stack first, and only signalling a stack underflow if
	 * the object stack is empty and the mark stack doesn't match
	 * our expectations.
	 */
	if self.numMarks > 0 && self.marks[self.numMarks-1] == length {
		self.numMarks--
		self.stack.markSet = self.numMarks != 0
		if self.numMarks != 0 {
			self.stack.fence = self.marks[self.numMarks-1]
		} else {
			self.stack.fence = 0
		}
	} else if length <= self.stack.fence {
		return Pdata_stack_underflow(ts, st, self.stack)
	} else {
		length--
		self.stack.data[length] = NULL
		self.stack.data = self.stack.data[:length]
	}
	return 0
}

// load_pop_mark pops the items of the topmost mark.
func load_pop_mark(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	i := marker(ts, st, self)
	if i < 0 {
		return -1
	}

	Pdata_clear(self.stack, i)

	return 0
}

// load_dup duplicates the topmost item of the stack.
func load_dup(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	length := len(self.stack.data)

	if length <= self.stack.fence {
		return Pdata_stack_underflow(ts, st, self.stack)
	}
	last := self.stack.data[length-1]
	Pdata_push(self.stack, last)
	return 0
}

// load_get pushes the memo item of a GET opcode.
func load_get(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, length := _Unpickler_Readline(ts, st, self)
	if length < 0 {
		return -1
	}
	if length < 2 {
		return bad_readline(ts, st)
	}

	key, _ := PyLong_FromString(ts, string(cstringOf(s)), 10)
	if key.IsNULL() {
		return -1
	}
	idx := PyLong_AsSsize_t(ts, key)
	if idx == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}

	value := _Unpickler_MemoGet(ts, st, self, idx)
	if value.IsNULL() {
		return -1
	}

	Pdata_push(self.stack, value)
	return 0
}

// load_binget pushes the memo item of a BINGET opcode.
func load_binget(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, n := _Unpickler_Read(ts, self, st, 1)
	if n < 0 {
		return -1
	}

	idx := int(s[0])

	value := _Unpickler_MemoGet(ts, st, self, idx)
	if value.IsNULL() {
		return -1
	}

	Pdata_push(self.stack, value)
	return 0
}

// load_long_binget pushes the memo item of a LONG_BINGET opcode.
func load_long_binget(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, n := _Unpickler_Read(ts, self, st, 4)
	if n < 0 {
		return -1
	}

	idx := calc_binsize(s, 4)

	value := _Unpickler_MemoGet(ts, st, self, idx)
	if value.IsNULL() {
		return -1
	}

	Pdata_push(self.stack, value)
	return 0
}

/* Push an object from the extension registry (EXT[124]).  nbytes is
 * the number of bytes following the opcode, holding the index (code) value.
 */

// load_extension pushes the object of an EXT1, EXT2 or EXT4 opcode.
func load_extension(ts *ThreadState, st *PickleState, self *UnpicklerObject, nbytes int) int {
	// assert(nbytes == 1 || nbytes == 2 || nbytes == 4)
	codebytes, n := _Unpickler_Read(ts, self, st, nbytes)
	if n < 0 {
		return -1
	}
	code := calc_binint(codebytes, nbytes)
	if code <= 0 { /* note that 0 is forbidden */
		/* Corrupt or hostile pickle. */
		PyErr_SetString(ts, st.UnpicklingError, "EXT specifies code <= 0")
		return -1
	}

	/* Look for the code in the cache. */
	pyCode := PyLong_FromLong(code)
	obj := PyDict_GetItemWithError(ts, st.extension_cache, pyCode)
	if !obj.IsNULL() {
		/* Bingo. */
		Pdata_push(self.stack, obj)
		return 0
	}
	if PyErr_Occurred(ts) != nil {
		return -1
	}

	/* Look up the (module_name, class_name) pair. */
	pair := PyDict_GetItemWithError(ts, st.inverted_registry, pyCode)
	if pair.IsNULL() {
		if PyErr_Occurred(ts) == nil {
			PyErr_Format(ts, PyExc_ValueError, "unregistered extension "+
				"code %ld", code)
		}
		return -1
	}
	/* Since the extension registry is manipulable via Python code,
	 * confirm that pair is really a 2-tuple of strings.
	 */
	if !PyTuple_Check(pair) || PyTuple_Size(ts, pair) != 2 {
		goto error
	}

	{
		moduleName := PyTuple_GET_ITEM(asTuple(pair), 0)
		if !PyUnicode_Check(moduleName) {
			goto error
		}

		className := PyTuple_GET_ITEM(asTuple(pair), 1)
		if !PyUnicode_Check(className) {
			goto error
		}

		/* Load the object. */
		obj = find_class(ts, self, moduleName, className)
		if obj.IsNULL() {
			return -1
		}
		/* Cache code -> obj. */
		if PyDict_SetItem(ts, st.extension_cache, pyCode, obj) < 0 {
			return -1
		}
		Pdata_push(self.stack, obj)
		return 0
	}

error:
	PyErr_Format(ts, PyExc_ValueError, "_inverted_registry[%ld] "+
		"isn't a 2-tuple of strings", code)
	return -1
}

// load_put stores the topmost item of the stack at the memo index of a
// PUT opcode.
func load_put(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, length := _Unpickler_Readline(ts, st, self)
	if length < 0 {
		return -1
	}
	if length < 2 {
		return bad_readline(ts, st)
	}
	if len(self.stack.data) <= self.stack.fence {
		return Pdata_stack_underflow(ts, st, self.stack)
	}
	value := self.stack.data[len(self.stack.data)-1]

	key, _ := PyLong_FromString(ts, string(cstringOf(s)), 10)
	if key.IsNULL() {
		return -1
	}
	idx := PyLong_AsSsize_t(ts, key)
	if idx < 0 {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_ValueError,
				"negative PUT argument")
		}
		return -1
	}

	return _Unpickler_MemoPut(ts, self, idx, value)
}

// load_binput stores the topmost item of the stack at the memo index of
// a BINPUT opcode.
func load_binput(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, n := _Unpickler_Read(ts, self, st, 1)
	if n < 0 {
		return -1
	}

	if len(self.stack.data) <= self.stack.fence {
		return Pdata_stack_underflow(ts, st, self.stack)
	}
	value := self.stack.data[len(self.stack.data)-1]

	idx := int(s[0])

	return _Unpickler_MemoPut(ts, self, idx, value)
}

// load_long_binput stores the topmost item of the stack at the memo
// index of a LONG_BINPUT opcode.
func load_long_binput(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, n := _Unpickler_Read(ts, self, st, 4)
	if n < 0 {
		return -1
	}

	if len(self.stack.data) <= self.stack.fence {
		return Pdata_stack_underflow(ts, st, self.stack)
	}
	value := self.stack.data[len(self.stack.data)-1]

	idx := calc_binsize(s, 4)
	if idx < 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"negative LONG_BINPUT argument")
		return -1
	}

	return _Unpickler_MemoPut(ts, self, idx, value)
}

// load_memoize stores the topmost item of the stack at the next memo
// index.
func load_memoize(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	if len(self.stack.data) <= self.stack.fence {
		return Pdata_stack_underflow(ts, st, self.stack)
	}
	value := self.stack.data[len(self.stack.data)-1]

	if i := self.memoLen; i < self.memoSize && i < len(self.memo) && self.memo[i].IsNULL() {
		// orochi: _Unpickler_MemoPut for the next entry of the array.
		self.memo[i] = value
		self.memoLen = i + 1
		return 0
	}
	return _Unpickler_MemoPut(ts, self, int(self.memoLen), value)
}

// do_append appends the items of the stack from x on to the list below
// them, popping them.
func do_append(ts *ThreadState, st *PickleState, self *UnpicklerObject, x int) int {
	length := len(self.stack.data)
	if x > length || x <= self.stack.fence {
		return Pdata_stack_underflow(ts, st, self.stack)
	}

	list := self.stack.data[x-1]

	if PyList_CheckExact(list) {
		// slice = Pdata_poplist(self->stack, x);
		// ret = PyList_SetSlice(list, list_len, list_len, slice);
		// Py_DECREF(slice);
		// orochi: the items go from the stack to the end of the list, as
		// PyList_SetSlice puts there those of the list Pdata_poplist
		// makes, which C frees at once, without making that list:
		// list_resize grows the list as list_ass_slice does, and the stack
		// drops the items whether it succeeds or not, as it does once
		// Pdata_poplist has taken them.
		a := asList(list)
		listLen := len(a.ObItem)
		ret := list_resize(ts, a, listLen+(length-x))
		if ret == 0 {
			copy(a.ObItem[listLen:], self.stack.data[x:])
		}
		Pdata_clear(self.stack, x)
		return ret
	} else {
		var extendFunc Value
		if PyObject_GetOptionalAttr(ts, list, _Py_ID.extend.value(), &extendFunc) < 0 {
			return -1
		}
		if !extendFunc.IsNULL() {
			if largeRefused(ts, (length-x)*sizeofValue) {
				return -1
			}
			slice := Pdata_poplist(self.stack, x)
			if slice == nil {
				return -1
			}
			result := _Pickle_FastCall(ts, extendFunc, slice.value())
			if result.IsNULL() {
				return -1
			}
		} else {
			/* Even if the PEP 307 requires extend() and append() methods,
			   fall back on append() if the object has no extend() method
			   for backward compatibility. */
			appendFunc := PyObject_GetAttr(ts, list, _Py_ID.append.value())
			if appendFunc.IsNULL() {
				return -1
			}
			for i := x; i < length; i++ {
				value := self.stack.data[i]
				result := _Pickle_FastCall(ts, appendFunc, value)
				if result.IsNULL() {
					Pdata_clear(self.stack, i+1)
					self.stack.data = self.stack.data[:x]
					return -1
				}
			}
			Pdata_clear(self.stack, x)
		}
	}

	return 0
}

// load_appends appends the items of the topmost mark to the list below.
func load_appends(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	i := marker(ts, st, self)
	if i < 0 {
		return -1
	}
	return do_append(ts, st, self, i)
}

// load_append appends the topmost item of the stack to the list below.
func load_append(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	if len(self.stack.data)-1 <= self.stack.fence {
		return Pdata_stack_underflow(ts, st, self.stack)
	}
	return do_append(ts, st, self, len(self.stack.data)-1)
}

// load_additems adds the items of the topmost mark to the set below.
func load_additems(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	mark := marker(ts, st, self)
	if mark < 0 {
		return -1
	}
	length := len(self.stack.data)
	if mark > length || mark <= self.stack.fence {
		return Pdata_stack_underflow(ts, st, self.stack)
	}

	set := self.stack.data[mark-1]

	if PySet_Check(set) {
		items := Pdata_poptuple(ts, st, self.stack, mark)
		if items == nil {
			return -1
		}

		return _PySet_Update(ts, set, items.value())
	} else {
		addFunc := PyObject_GetAttr(ts, set, _Py_ID.add.value())
		if addFunc.IsNULL() {
			return -1
		}
		for i := mark; i < length; i++ {
			item := self.stack.data[i]
			result := _Pickle_FastCall(ts, addFunc, item)
			if result.IsNULL() {
				Pdata_clear(self.stack, i+1)
				self.stack.data = self.stack.data[:mark]
				return -1
			}
		}
		Pdata_clear(self.stack, mark)
	}

	return 0
}

// do_setitems stores the (key, value) pairs of the stack from x on into
// the dict below them, popping them.
func do_setitems(ts *ThreadState, st *PickleState, self *UnpicklerObject, x int) int {
	status := 0

	length := len(self.stack.data)
	if x > length || x <= self.stack.fence {
		return Pdata_stack_underflow(ts, st, self.stack)
	}
	if (length-x)%2 != 0 {
		/* Corrupt or hostile pickle -- we never write one like this. */
		PyErr_SetString(ts, st.UnpicklingError,
			"odd number of items for SETITEMS")
		return -1
	}

	/* Here, dict does not actually need to be a PyDict; it could be anything
	   that supports the __setitem__ attribute. */
	dict := self.stack.data[x-1]
	exact := PyDict_CheckExact(dict)

	i := x + 1
	if first := min(length, x+2*dictFillMost); exact && dictFillFromStrs(asDict(dict), self.stack.data[x:first]) {
		// orochi: a new dict of str keys, whose table is made once.
		i = first + 1
	} else if exact && i < length && asDict(dict).maKeys == Py_EMPTY_KEYS && PyUnicode_CheckExact(self.stack.data[x]) {
		// orochi: the table of a small dict gets room for its items alone.
		key := self.stack.data[x]
		insert_first_of(asDict(dict), key, unicodeHash(asStr(key)), self.stack.data[i], (length-x)/2)
		i += 2
	}
	for ; i < length; i += 2 {
		key := self.stack.data[i-1]
		value := self.stack.data[i]
		if exact && dictSetFast(asDict(dict), key, value) {
			continue
		}
		if PyObject_SetItem(ts, dict, key, value) < 0 {
			status = -1
			break
		}
	}

	Pdata_clear(self.stack, x)
	return status
}

// load_setitem stores the (key, value) pair of the topmost items of the
// stack into the dict below.
func load_setitem(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	return do_setitems(ts, st, self, len(self.stack.data)-2)
}

// load_setitems stores the (key, value) pairs of the topmost mark into
// the dict below.
func load_setitems(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	x := marker(ts, st, self)
	if x < 0 {
		return -1
	}
	return do_setitems(ts, st, self, x)
}

// load_reduce pops the argument tuple and the callable of the topmost
// items of the stack and pushes the result of calling it.
func load_reduce(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	argtup := Pdata_pop(ts, st, self.stack)
	if argtup.IsNULL() {
		return -1
	}
	callable := Pdata_pop(ts, st, self.stack)
	var obj Value
	if !callable.IsNULL() {
		obj = PyObject_CallObject(ts, callable, argtup)
	}

	if obj.IsNULL() {
		return -1
	}

	Pdata_push(self.stack, obj)
	return 0
}

// load_proto validates the protocol of a PROTO opcode.
func load_proto(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, n := _Unpickler_Read(ts, self, st, 1)
	if n < 0 {
		return -1
	}

	i := int(s[0])
	if i <= HIGHEST_PROTOCOL {
		self.proto = i
		return 0
	}

	PyErr_Format(ts, PyExc_ValueError, "unsupported pickle protocol: %d", i)
	return -1
}

// load_frame reads the length of a frame, prefetches its bytes, and
// rewinds to the start of the frame.
func load_frame(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	s, n := _Unpickler_Read(ts, self, st, 8)
	if n < 0 {
		return -1
	}

	/* A new frame must not begin before the current one ends (PEP 3154).  Its
	   header may lie at the tail of the current frame if it drains it. */
	if self.frameEnd >= 0 {
		if self.nextReadIdx < self.frameEnd {
			PyErr_SetString(ts, st.UnpicklingError,
				"beginning of a new frame before end of current frame")
			return -1
		}
		_Unpickler_EndFrame(self)
	}

	frameLen := calc_binsize(s, 8)
	if frameLen < 0 {
		PyErr_Format(ts, PyExc_OverflowError,
			"FRAME length exceeds system's maximum of %zd bytes",
			maxSsize)
		return -1
	}

	if _, n := _Unpickler_Read(ts, self, st, frameLen); n < 0 {
		return -1
	}

	/* Rewind to start of frame */
	self.nextReadIdx -= frameLen

	/* Cap inputLen at the frame end so reads can't cross it (PEP 3154);
	   _Unpickler_EndFrame() restores it when the frame is fully read. */
	self.frameEnd = self.nextReadIdx + frameLen
	self.savedInputLen = self.inputLen
	self.inputLen = self.frameEnd
	self.lookEnd = 0
	return 0
}

// load_build applies the state of the topmost item of the stack to the
// instance below it.
func load_build(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {
	var slotstate Value
	status := 0

	/* Stack is ... instance, state.  We want to leave instance at
	 * the stack top, possibly mutated via instance.__setstate__(state).
	 */
	if len(self.stack.data)-2 < self.stack.fence {
		return Pdata_stack_underflow(ts, st, self.stack)
	}

	state := Pdata_pop(ts, st, self.stack)
	if state.IsNULL() {
		return -1
	}

	inst := self.stack.data[len(self.stack.data)-1]

	var setstate Value
	if PyObject_GetOptionalAttr(ts, inst, _Py_ID.__setstate__.value(), &setstate) < 0 {
		return -1
	}
	if !setstate.IsNULL() {
		/* The explicit __setstate__ is responsible for everything. */
		result := _Pickle_FastCall(ts, setstate, state)
		if result.IsNULL() {
			return -1
		}
		return 0
	}

	/* A default __setstate__.  First see whether state embeds a
	 * slot state dict too (a proto 2 addition).
	 */
	if PyTuple_Check(state) && PyTuple_GET_SIZE(asTuple(state)) == 2 {
		tmp := state

		state = PyTuple_GET_ITEM(asTuple(tmp), 0)
		slotstate = PyTuple_GET_ITEM(asTuple(tmp), 1)
	} else {
		slotstate = NULL
	}

	/* Set inst.__dict__ from the state dict (if any). */
	if !Is(state, Py_None) {
		var dict Value

		if !PyDict_Check(state) {
			PyErr_SetString(ts, st.UnpicklingError, "state is not a dictionary")
			goto error
		}
		dict = PyObject_GetAttr(ts, inst, _Py_ID.__dict__.value())
		if dict.IsNULL() {
			goto error
		}

		{
			var i int
			var dKey, dValue Value
			for PyDict_Next(state, &i, &dKey, &dValue) {
				/* normally the keys for instance attributes are
				   interned.  we should try to do that here. */
				if PyUnicode_CheckExact(dKey) {
					interned := PyUnicode_InternMortal(ts, asStr(dKey))
					if interned != asStr(dKey) {
						dKey = interned.value()
					}
				}
				if PyObject_SetItem(ts, dict, dKey, dValue) < 0 {
					goto error
				}
			}
		}
	}

	/* Also set instance attributes from the slotstate dict (if any). */
	if !slotstate.IsNULL() {
		var i int
		var dKey, dValue Value

		if !PyDict_Check(slotstate) {
			PyErr_SetString(ts, st.UnpicklingError,
				"slot state is not a dictionary")
			goto error
		}
		for PyDict_Next(slotstate, &i, &dKey, &dValue) {
			if PyObject_SetAttr(ts, inst, dKey, dValue) < 0 {
				goto error
			}
		}
	}

	goto done

error:
	status = -1

done:
	return status
}

// load_mark pushes a mark onto the mark stack.
func load_mark(ts *ThreadState, st *PickleState, self *UnpicklerObject) int {

	/* Note that we split the (pickle.py) stack into two stacks, an
	 * object stack and a mark stack. Here we push a mark onto the
	 * mark stack.
	 */

	if self.numMarks >= len(self.marks) {
		alloc := self.numMarks*2 + 20
		if alloc <= cap(self.marks) {
			// orochi: the memory of a recycled mark stack (unpicklerSpare)
			// has room, as when realloc grows a block in place.
			self.marks = self.marks[:alloc]
		} else {
			if largeRefused(ts, alloc*int(unsafe.Sizeof(int(0)))) {
				return -1
			}
			marksNew := make([]int, alloc)
			copy(marksNew, self.marks)
			self.marks = marksNew
		}
	}

	self.stack.markSet = true
	self.marks[self.numMarks] = len(self.stack.data)
	self.numMarks++
	self.stack.fence = len(self.stack.data)

	return 0
}

// load reads and executes the opcodes of the pickle of self until the
// STOP opcode, returning the unpickled object.
//
// orochi: C's compiler puts _Unpickler_Read into this loop, here and
// for the operands of the opcodes. Go calls it, so the opcode and the
// operands of small ints, which are most of the opcodes of data, are
// read in place while the input has them.
// C's loop has no check either: unpickler_look is for a long pickle in memory.
//
// The profile matches the calls of this function by their line in it: a line
// added before them costs their inlining.
func load(ts *ThreadState, st *PickleState, self *UnpicklerObject) Value {
	self.numMarks, self.lookEnd, self.looked = 0, 0, 0
	self.stack.markSet = false
	self.stack.fence = 0
	self.proto = 0
	if len(self.stack.data) != 0 {
		Pdata_clear(self.stack, 0)
	}

	/* Cache the persistent_load method. */
	tmp := PyObject_GetAttr(ts, valueOf(self), _Py_ID.persistent_load.value())
	if tmp.IsNULL() {
		return NULL
	}
	self.persistentLoad = tmp

mainloop:
	for {
		i, op := self.nextReadIdx, byte(0)
		input := self.inputBuffer[:self.lookEnd]
		if uint(i) < uint(len(input)) {
			op = input[i]
			self.nextReadIdx = i + 1
			input = input[i+1:]
		} else if i < self.inputLen {
			if unpickler_look(ts, self) < 0 {
				break mainloop
			}
			continue
		} else {
			s, n := _Unpickler_Read(ts, self, st, 1)
			if n < 0 {
				if PyErr_ExceptionMatches(ts, st.UnpicklingError) {
					PyErr_Format(ts, PyExc_EOFError, "Ran out of input")
				}
				break mainloop
			}
			op, input = s[0], nil
		}

		switch op {
		case opNONE:
			if load_none(ts, st, self) < 0 {
				break mainloop
			}
		case opBININT:
			if len(input) >= 4 {
				self.nextReadIdx = i + 5
				Pdata_push(self.stack, MakeInt(int64(int32(binary.LittleEndian.Uint32(input)))))
			} else if load_binint(ts, st, self) < 0 {
				break mainloop
			}
		case opBININT1:
			if len(input) >= 1 {
				self.nextReadIdx = i + 2
				Pdata_push(self.stack, MakeInt(int64(input[0])))
			} else if load_binint1(ts, st, self) < 0 {
				break mainloop
			}
		case opBININT2:
			if len(input) >= 2 {
				self.nextReadIdx = i + 3
				Pdata_push(self.stack, MakeInt(int64(binary.LittleEndian.Uint16(input))))
			} else if load_binint2(ts, st, self) < 0 {
				break mainloop
			}
		case opINT:
			if load_int(ts, st, self) < 0 {
				break mainloop
			}
		case opLONG:
			if load_long(ts, st, self) < 0 {
				break mainloop
			}
		case opLONG1:
			if load_counted_long(ts, st, self, 1) < 0 {
				break mainloop
			}
		case opLONG4:
			if load_counted_long(ts, st, self, 4) < 0 {
				break mainloop
			}
		case opFLOAT:
			if load_float(ts, st, self) < 0 {
				break mainloop
			}
		case opBINFLOAT:
			if load_binfloat(ts, st, self) < 0 {
				break mainloop
			}
		case opSHORT_BINBYTES:
			if load_counted_binbytes(ts, st, self, 1) < 0 {
				break mainloop
			}
		case opBINBYTES:
			if load_counted_binbytes(ts, st, self, 4) < 0 {
				break mainloop
			}
		case opBINBYTES8:
			if load_counted_binbytes(ts, st, self, 8) < 0 {
				break mainloop
			}
		case opBYTEARRAY8:
			if load_counted_bytearray(ts, st, self) < 0 {
				break mainloop
			}
		case opNEXT_BUFFER:
			if load_next_buffer(ts, st, self) < 0 {
				break mainloop
			}
		case opREADONLY_BUFFER:
			if load_readonly_buffer(ts, st, self) < 0 {
				break mainloop
			}
		case opSHORT_BINSTRING:
			if load_counted_binstring(ts, st, self, 1) < 0 {
				break mainloop
			}
		case opBINSTRING:
			if load_counted_binstring(ts, st, self, 4) < 0 {
				break mainloop
			}
		case opSTRING:
			if load_string(ts, st, self) < 0 {
				break mainloop
			}
		case opUNICODE:
			if load_unicode(ts, st, self) < 0 {
				break mainloop
			}
		case opSHORT_BINUNICODE:
			if load_counted_binunicode(ts, st, self, 1) < 0 {
				break mainloop
			}
		case opBINUNICODE:
			if load_counted_binunicode(ts, st, self, 4) < 0 {
				break mainloop
			}
		case opBINUNICODE8:
			if load_counted_binunicode(ts, st, self, 8) < 0 {
				break mainloop
			}
		case opEMPTY_TUPLE:
			if load_counted_tuple(ts, st, self, 0) < 0 {
				break mainloop
			}
		case opTUPLE1:
			if load_counted_tuple(ts, st, self, 1) < 0 {
				break mainloop
			}
		case opTUPLE2:
			if load_counted_tuple(ts, st, self, 2) < 0 {
				break mainloop
			}
		case opTUPLE3:
			if load_counted_tuple(ts, st, self, 3) < 0 {
				break mainloop
			}
		case opTUPLE:
			if load_tuple(ts, st, self) < 0 {
				break mainloop
			}
		case opEMPTY_LIST:
			if load_empty_list(ts, st, self) < 0 {
				break mainloop
			}
		case opLIST:
			if load_list(ts, st, self) < 0 {
				break mainloop
			}
		case opEMPTY_DICT:
			if load_empty_dict(ts, st, self) < 0 {
				break mainloop
			}
		case opDICT:
			if load_dict(ts, st, self) < 0 {
				break mainloop
			}
		case opEMPTY_SET:
			if load_empty_set(ts, st, self) < 0 {
				break mainloop
			}
		case opADDITEMS:
			if load_additems(ts, st, self) < 0 {
				break mainloop
			}
		case opFROZENSET:
			if load_frozenset(ts, st, self) < 0 {
				break mainloop
			}
		case opOBJ:
			if load_obj(ts, st, self) < 0 {
				break mainloop
			}
		case opINST:
			if load_inst(ts, st, self) < 0 {
				break mainloop
			}
		case opNEWOBJ:
			if load_newobj(ts, st, self, false) < 0 {
				break mainloop
			}
		case opNEWOBJ_EX:
			if load_newobj(ts, st, self, true) < 0 {
				break mainloop
			}
		case opGLOBAL:
			if load_global(ts, st, self) < 0 {
				break mainloop
			}
		case opSTACK_GLOBAL:
			if load_stack_global(ts, st, self) < 0 {
				break mainloop
			}
		case opAPPEND:
			if load_append(ts, st, self) < 0 {
				break mainloop
			}
		case opAPPENDS:
			if load_appends(ts, st, self) < 0 {
				break mainloop
			}
		case opBUILD:
			if load_build(ts, st, self) < 0 {
				break mainloop
			}
		case opDUP:
			if load_dup(ts, st, self) < 0 {
				break mainloop
			}
		case opBINGET:
			if load_binget(ts, st, self) < 0 {
				break mainloop
			}
		case opLONG_BINGET:
			if load_long_binget(ts, st, self) < 0 {
				break mainloop
			}
		case opGET:
			if load_get(ts, st, self) < 0 {
				break mainloop
			}
		case opMARK:
			if load_mark(ts, st, self) < 0 {
				break mainloop
			}
		case opBINPUT:
			if load_binput(ts, st, self) < 0 {
				break mainloop
			}
		case opLONG_BINPUT:
			if load_long_binput(ts, st, self) < 0 {
				break mainloop
			}
		case opPUT:
			if load_put(ts, st, self) < 0 {
				break mainloop
			}
		case opMEMOIZE:
			if load_memoize(ts, st, self) < 0 {
				break mainloop
			}
		case opPOP:
			if load_pop(ts, st, self) < 0 {
				break mainloop
			}
		case opPOP_MARK:
			if load_pop_mark(ts, st, self) < 0 {
				break mainloop
			}
		case opSETITEM:
			if load_setitem(ts, st, self) < 0 {
				break mainloop
			}
		case opSETITEMS:
			if load_setitems(ts, st, self) < 0 {
				break mainloop
			}
		case opPERSID:
			if load_persid(ts, st, self) < 0 {
				break mainloop
			}
		case opBINPERSID:
			if load_binpersid(ts, st, self) < 0 {
				break mainloop
			}
		case opREDUCE:
			if load_reduce(ts, st, self) < 0 {
				break mainloop
			}
		case opPROTO:
			if load_proto(ts, st, self) < 0 {
				break mainloop
			}
		case opFRAME:
			if load_frame(ts, st, self) < 0 {
				break mainloop
			}
		case opEXT1:
			if load_extension(ts, st, self, 1) < 0 {
				break mainloop
			}
		case opEXT2:
			if load_extension(ts, st, self, 2) < 0 {
				break mainloop
			}
		case opEXT4:
			if load_extension(ts, st, self, 4) < 0 {
				break mainloop
			}
		case opNEWTRUE:
			if load_bool(ts, st, self, Py_True) < 0 {
				break mainloop
			}
		case opNEWFALSE:
			if load_bool(ts, st, self, Py_False) < 0 {
				break mainloop
			}
		case opSTOP:
			break mainloop

		default:
			c := op
			if 0x20 <= c && c <= 0x7e && c != '\'' && c != '\\' {
				PyErr_Format(ts, st.UnpicklingError,
					"invalid load key, '%c'.", c)
			} else {
				PyErr_Format(ts, st.UnpicklingError,
					"invalid load key, '\\x%02x'.", c)
			}
			break mainloop
		}
	}

	if PyErr_Occurred(ts) != nil {
		goto error
	}

	if _Unpickler_SkipConsumed(ts, self) < 0 {
		goto error
	}

	self.persistentLoad = NULL
	return Pdata_pop(ts, st, self.stack)

error:
	self.persistentLoad = NULL
	return NULL
}

/*[clinic input]

_pickle.Pickler.clear_memo

Clears the pickler's "memo".

The memo is the data structure that remembers which objects the
pickler has already seen, so that shared or recursive objects are
pickled by reference and not by value.  This method is useful when
re-using picklers.
[clinic start generated code]*/

// _pickle_Pickler_clear_memo_impl is Pickler.clear_memo().
func _pickle_Pickler_clear_memo_impl(self *PicklerObject) Value {
	if self.memo != nil {
		PyMemoTable_Clear(self.memo)
	}

	return Py_None
}

// _pickle_Pickler_clear_memo is the method wrapper of
// Pickler.clear_memo.
func _pickle_Pickler_clear_memo(ts *ThreadState, self Value) Value {
	return _pickle_Pickler_clear_memo_impl(PicklerObject_CAST(self))
}

/*[clinic input]

_pickle.Pickler.dump

  cls: defining_class
  obj: object
  /

Write a pickled representation of the given object to the open file.
[clinic start generated code]*/

// _Pickle_GetStateByClass returns the state of the module of the class
// cls (CPython's _Pickle_GetStateByClass). orochi: the module state is
// per-interpreter, so this is the state of the current interpreter,
// which the clinic input of dump passes the defining class for as in C.
func _Pickle_GetStateByClass(ts *ThreadState, cls *TypeObject) *PickleState {
	return _pickle_get_state(ts)
}

// _pickle_Pickler_dump_impl is Pickler.dump().
func _pickle_Pickler_dump_impl(ts *ThreadState, self *PicklerObject, cls *TypeObject, obj Value) Value {
	st := _Pickle_GetStateByClass(ts, cls)
	if st == nil {
		return NULL
	}
	/* Check whether the Pickler was initialized correctly (issue3664).
	   Developers often forget to call __init__() in their subclasses, which
	   would trigger a segfault without this check. */
	if self.write.IsNULL() {
		PyErr_Format(ts, st.PicklingError,
			"Pickler.__init__() was not called by %s.__init__()",
			Py_TYPE(valueOf(self)).TpName)
		return NULL
	}
	// BEGIN_USING_PICKLER(self, NULL)
	if self.running {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"Pickler object is already used")
		return NULL
	}
	self.running = true

	_Pickler_ClearBuffer(self)
	if dump(ts, st, self, obj) < 0 {
		goto error
	}
	if _Pickler_FlushToFile(ts, self) < 0 {
		goto error
	}
	self.running = false // END_USING_PICKLER
	return Py_None

error:
	self.running = false // END_USING_PICKLER
	return NULL
}

// pickleArgsError raises the TypeError of a method of name that takes
// exactly n positional-only arguments but was given given positional
// arguments, in the words of Argument Clinic generated code.
func pickleArgsError(ts *ThreadState, name string, n, given, total int) {
	plural := ""
	if n != 1 {
		plural = "s"
	}
	if given > n || total > n {
		PyErr_Format(ts, PyExc_TypeError,
			"%s() takes at most %d argument%s (%d given)", name, n, plural, total)
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"%s() takes exactly %d positional argument%s (%d given)", name, n, plural, given)
	}
}

// _pickle_Pickler_dump is the method wrapper of Pickler.dump.
func _pickle_Pickler_dump(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	// 1 positional-only argument, no keyword arguments.
	nargs := builtinNargs(args, kwnames)
	if len(args) != 1 || (kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0) {
		pickleArgsError(ts, "dump", 1, nargs, len(args))
		return NULL
	}
	return _pickle_Pickler_dump_impl(ts, PicklerObject_CAST(self), cls, args[0])
}

/*[clinic input]

_pickle.Pickler.__sizeof__ -> size_t

Returns size in memory, in bytes.
[clinic start generated code]*/

// _pickle_Pickler___sizeof___impl is Pickler.__sizeof__().
func _pickle_Pickler___sizeof___impl(ts *ThreadState, self *PicklerObject) int64 {
	res := int64(self.ObType.TpBasicsize) // _PyObject_SIZE(Py_TYPE(self))
	if self.memo != nil {
		res += 32                                // sizeof(PyMemoTable)
		res += int64(self.memo.mtAllocated) * 16 // sizeof(PyMemoEntry)
	}
	if self.outputBuffer != nil {
		// orochi: the output buffer is a []byte, not a bytes object, whose
		// size sys.getsizeof gives as 33 bytes and its length.
		res += 33 + int64(self.maxOutputLen)
	}
	return res
}

// _pickle_Pickler___sizeof__ is the method wrapper of
// Pickler.__sizeof__.
func _pickle_Pickler___sizeof__(ts *ThreadState, self Value) Value {
	res := _pickle_Pickler___sizeof___impl(ts, PicklerObject_CAST(self))
	if res < 0 {
		return NULL
	}
	return PyLong_FromSsize_t(int(res))
}

var (
	// PICKLE_PICKLER_PERSISTENT_ID_METHODDEF is the method persistent_id
	// of a Pickler.
	PICKLE_PICKLER_PERSISTENT_ID_METHODDEF = PyMethodDef{MlName: "persistent_id", MlMeth: methO(persistent_id), MlFlags: METH_O, MlDoc: "persistent_id($self, obj, /)\n--\n\n"}
	_PICKLE_PICKLER_DUMP_METHODDEF         = PyMethodDef{MlName: "dump", MlMeth: methMethod(_pickle_Pickler_dump), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: "dump($self, obj, /)\n--\n\nWrite a pickled representation of the given object to the open file."}
	_PICKLE_PICKLER_CLEAR_MEMO_METHODDEF   = PyMethodDef{MlName: "clear_memo", MlMeth: methNoargs(_pickle_Pickler_clear_memo), MlFlags: METH_NOARGS, MlDoc: _pickle_Pickler_clear_memo__doc__}
	_PICKLE_PICKLER___SIZEOF___METHODDEF   = PyMethodDef{MlName: "__sizeof__", MlMeth: methNoargs(_pickle_Pickler___sizeof__), MlFlags: METH_NOARGS, MlDoc: "__sizeof__($self, /)\n--\n\nReturns size in memory, in bytes."}
)

const _pickle_Pickler_clear_memo__doc__ = "clear_memo($self, /)\n--\n\n" +
	"Clears the pickler's \"memo\".\n\n" +
	"The memo is the data structure that remembers which objects the\n" +
	"pickler has already seen, so that shared or recursive objects are\n" +
	"pickled by reference and not by value.  This method is useful when\n" +
	"re-using picklers."

// Pickler_methods are the methods of a Pickler.
var Pickler_methods = []PyMethodDef{
	PICKLE_PICKLER_PERSISTENT_ID_METHODDEF,
	_PICKLE_PICKLER_DUMP_METHODDEF,
	_PICKLE_PICKLER_CLEAR_MEMO_METHODDEF,
	_PICKLE_PICKLER___SIZEOF___METHODDEF,
}

/* Define a proxy object for the Pickler's internal memo object. This is to
 * avoid breaking code like:
 *  pickler.memo.clear()
 * and
 *  pickler.memo = saved_memo
 * Is this a good idea? Not really, but we don't want to break code that uses
 * it. Note that we don't implement the entire mapping API here. This is
 * intentional, as these should be treated as black-box implementation details.
 */

/*[clinic input]
_pickle.PicklerMemoProxy.clear

Remove all items from memo.
[clinic start generated code]*/

// owner returns the Pickler whose memo self shows. orochi: a proxy that a
// call of the type made has none, where C dereferences NULL: it shows the memo
// of a Pickler of its own, which is empty.
func (self *PicklerMemoProxyObject) owner() *PicklerObject {
	if self.pickler.IsNULL() {
		return &PicklerObject{}
	}
	return PicklerObject_CAST(self.pickler)
}

// _pickle_PicklerMemoProxy_clear_impl is PicklerMemoProxy.clear().
func _pickle_PicklerMemoProxy_clear_impl(self *PicklerMemoProxyObject) Value {
	if pickler := self.owner(); pickler.memo != nil {
		PyMemoTable_Clear(pickler.memo)
	}
	return Py_None
}

// _pickle_PicklerMemoProxy_clear is the method wrapper of
// PicklerMemoProxy.clear.
func _pickle_PicklerMemoProxy_clear(ts *ThreadState, self Value) Value {
	return _pickle_PicklerMemoProxy_clear_impl(PicklerMemoProxyObject_CAST(self))
}

/*[clinic input]
_pickle.PicklerMemoProxy.copy

Copy the memo to a new object.
[clinic start generated code]*/

// _pickle_PicklerMemoProxy_copy_impl is PicklerMemoProxy.copy().
func _pickle_PicklerMemoProxy_copy_impl(ts *ThreadState, self *PicklerMemoProxyObject) Value {
	memo := self.owner().memo

	newMemo := PyDict_New()
	if memo == nil {
		// orochi: a Pickler whose __init__ never ran has no memo, where C
		// dereferences NULL.
		return newMemo
	}

	for i := 0; i < memo.mtAllocated; i++ {
		entry := memo.mtTable[i]
		if !entry.meKey.IsNULL() {
			key := builtin_id_of(entry.meKey) // PyLong_FromVoidPtr(entry.me_key)
			value := PyTuple_Pack(PyLong_FromSsize_t(entry.meValue), entry.meKey)
			status := PyDict_SetItem(ts, newMemo, key, value)
			if status < 0 {
				return NULL
			}
		}
	}
	return newMemo
}

// _pickle_PicklerMemoProxy_copy is the method wrapper of
// PicklerMemoProxy.copy.
func _pickle_PicklerMemoProxy_copy(ts *ThreadState, self Value) Value {
	return _pickle_PicklerMemoProxy_copy_impl(ts, PicklerMemoProxyObject_CAST(self))
}

/*[clinic input]
_pickle.PicklerMemoProxy.__reduce__

Implement pickle support.
[clinic start generated code]*/

// _pickle_PicklerMemoProxy___reduce___impl is
// PicklerMemoProxy.__reduce__().
func _pickle_PicklerMemoProxy___reduce___impl(ts *ThreadState, self *PicklerMemoProxyObject) Value {
	contents := _pickle_PicklerMemoProxy_copy_impl(ts, self)
	if contents.IsNULL() {
		return NULL
	}

	reduceValue := PyTuple_New(2)
	if reduceValue == nil {
		return NULL
	}
	dictArgs := PyTuple_New(1)
	if dictArgs == nil {
		return NULL
	}
	PyTuple_SET_ITEM(dictArgs, 0, contents)
	PyTuple_SET_ITEM(reduceValue, 0, typeValue(&PyDict_Type))
	PyTuple_SET_ITEM(reduceValue, 1, dictArgs.value())
	return reduceValue.value()
}

// _pickle_PicklerMemoProxy___reduce__ is the method wrapper of
// PicklerMemoProxy.__reduce__.
func _pickle_PicklerMemoProxy___reduce__(ts *ThreadState, self Value) Value {
	return _pickle_PicklerMemoProxy___reduce___impl(ts, PicklerMemoProxyObject_CAST(self))
}

var (
	_PICKLE_PICKLERMEMOPROXY_CLEAR_METHODDEF      = PyMethodDef{MlName: "clear", MlMeth: methNoargs(_pickle_PicklerMemoProxy_clear), MlFlags: METH_NOARGS, MlDoc: "clear($self, /)\n--\n\nRemove all items from memo."}
	_PICKLE_PICKLERMEMOPROXY_COPY_METHODDEF       = PyMethodDef{MlName: "copy", MlMeth: methNoargs(_pickle_PicklerMemoProxy_copy), MlFlags: METH_NOARGS, MlDoc: "copy($self, /)\n--\n\nCopy the memo to a new object."}
	_PICKLE_PICKLERMEMOPROXY___REDUCE___METHODDEF = PyMethodDef{MlName: "__reduce__", MlMeth: methNoargs(_pickle_PicklerMemoProxy___reduce__), MlFlags: METH_NOARGS, MlDoc: "__reduce__($self, /)\n--\n\nImplement pickle support."}
)

// picklerproxy_methods are the methods of a PicklerMemoProxy.
var picklerproxy_methods = []PyMethodDef{
	_PICKLE_PICKLERMEMOPROXY_CLEAR_METHODDEF,
	_PICKLE_PICKLERMEMOPROXY_COPY_METHODDEF,
	_PICKLE_PICKLERMEMOPROXY___REDUCE___METHODDEF,
}

// PicklerMemoProxy_New returns a new memo proxy of pickler.
func PicklerMemoProxy_New(pickler *PicklerObject) Value {
	self := &PicklerMemoProxyObject{
		Object:  Object{ObType: &PyPicklerMemoProxy_Type},
		pickler: valueOf(pickler),
	}
	return valueOf(self)
}

/*****************************************************************************/

// Pickler_get_memo returns the memo proxy of self.
func Pickler_get_memo(ts *ThreadState, op Value, closure any) Value {
	self := PicklerObject_CAST(op)
	return PicklerMemoProxy_New(self)
}

// Pickler_set_memo sets the memo of self from a proxy or a dict.
func Pickler_set_memo(ts *ThreadState, op Value, obj Value, closure any) int {
	var newMemo *PyMemoTable
	self := PicklerObject_CAST(op)

	if obj.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError,
			"attribute deletion is not supported")
		return -1
	}

	if Py_IS_TYPE(obj, &PyPicklerMemoProxy_Type) {
		pickler := PicklerMemoProxyObject_CAST(obj).owner()

		newMemo = PyMemoTable_Copy(ts, pickler.memo)
		if newMemo == nil {
			return -1
		}
	} else if PyDict_Check(obj) {
		var i int
		var key, value Value

		newMemo = PyMemoTable_New()

		for PyDict_Next(obj, &i, &key, &value) {
			if !PyTuple_Check(value) || PyTuple_GET_SIZE(asTuple(value)) != 2 {
				PyErr_SetString(ts, PyExc_TypeError,
					"'memo' values must be 2-item tuples")
				return -1
			}
			memoID := PyLong_AsSsize_t(ts, PyTuple_GET_ITEM(asTuple(value), 0))
			if memoID == -1 && PyErr_Occurred(ts) != nil {
				return -1
			}
			memoObj := PyTuple_GET_ITEM(asTuple(value), 1)
			if PyMemoTable_Set(ts, newMemo, memoObj, memoID) < 0 {
				return -1
			}
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"'memo' attribute must be a PicklerMemoProxy object "+
				"or dict, not %.200s", Py_TYPE(obj).TpName)
		return -1
	}

	self.memo = newMemo

	return 0
}

// Pickler_getattr is the tp_getattro of a Pickler, which intercepts
// persistent_id.
func Pickler_getattr(ts *ThreadState, self Value, name *StrObject) Value {
	po := PicklerObject_CAST(self)
	if pyUnicode_EqualToASCIIString(ts, name.value(), "persistent_id") &&
		!po.persistentIDAttr.IsNULL() {
		return po.persistentIDAttr
	}

	return PyObject_GenericGetAttr(ts, self, name)
}

// pyUnicode_EqualToASCIIString reports whether the str v is the ASCII
// string s (PyUnicode_EqualToUTF8).
func pyUnicode_EqualToASCIIString(ts *ThreadState, v Value, s string) bool {
	if !PyUnicode_Check(v) {
		return false
	}
	return PyUnicode_CompareWithASCIIString(asStr(v), s) == 0
}

// Pickler_setattr is the tp_setattro of a Pickler, which intercepts
// persistent_id.
func Pickler_setattr(ts *ThreadState, self Value, name *StrObject, value Value) int {
	if pyUnicode_EqualToASCIIString(ts, name.value(), "persistent_id") {
		po := PicklerObject_CAST(self)
		po.persistentIDAttr = value
		return 0
	}

	return PyObject_GenericSetAttr(ts, self, name, value)
}

// picklerIntMember is a member of a Pickler of the type Py_T_INT: bin or
// fast.
func picklerIntMember(name string, field func(*PicklerObject) *int) PyMemberDef {
	return PyMemberDef{
		Name: name,
		Get: func(ts *ThreadState, obj Value) Value {
			return PyLong_FromLong(int64(*field(PicklerObject_CAST(obj))))
		},
		Set: func(ts *ThreadState, obj, value Value) int {
			if value.IsNULL() {
				PyErr_SetString(ts, PyExc_TypeError, "can't delete numeric/char attribute")
				return -1
			}
			v := PyLong_AsLong(ts, value)
			if v == -1 && PyErr_Occurred(ts) != nil {
				return -1
			}
			*field(PicklerObject_CAST(obj)) = int(int32(v))
			if v > math.MaxInt32 || v < math.MinInt32 {
				return PyErr_WarnEx(ts, PyExc_RuntimeWarning, "Truncation of value to int", 1)
			}
			return 0
		},
	}
}

// Pickler_members are the members of a Pickler.
var Pickler_members = []PyMemberDef{
	picklerIntMember("bin", func(p *PicklerObject) *int { return &p.bin }),
	picklerIntMember("fast", func(p *PicklerObject) *int { return &p.fast }),
	objectExMember[PicklerObject]("dispatch_table", func(p *PicklerObject) *Value { return &p.dispatchTable }, ""),
}

// objectExMember returns a member of type Py_T_OBJECT_EX: field gives the
// field of the instance; NULL raises AttributeError on reads and deletion
// stores NULL.
func objectExMember[T any](name string, field func(*T) *Value, doc string) PyMemberDef {
	return PyMemberDef{
		Name: name,
		Get: func(ts *ThreadState, obj Value) Value {
			v := *field(cast[T](obj.O))
			if v.IsNULL() {
				PyErr_Format(ts, PyExc_AttributeError,
					"'%.200s' object has no attribute '%s'",
					Py_TYPE(obj).TpName, name)
				return NULL
			}
			return v
		},
		Set: func(ts *ThreadState, obj, value Value) int {
			p := field(cast[T](obj.O))
			if value.IsNULL() && p.IsNULL() {
				/* Check if the attribute is set. */
				PyErr_SetString(ts, PyExc_AttributeError, name)
				return -1
			}
			*p = value
			return 0
		},
		Doc: doc,
	}
}

// Pickler_getsets are the getsets of a Pickler.
var Pickler_getsets = []PyGetSetDef{
	{Name: "memo", Get: Pickler_get_memo, Set: Pickler_set_memo},
}

/*[clinic input]
_pickle.UnpicklerMemoProxy.clear

Remove all items from memo.
[clinic start generated code]*/

// owner returns the Unpickler whose memo self shows, as
// PicklerMemoProxyObject.owner does.
func (self *UnpicklerMemoProxyObject) owner() *UnpicklerObject {
	if self.unpickler.IsNULL() {
		return &UnpicklerObject{}
	}
	return UnpicklerObject_CAST(self.unpickler)
}

// _pickle_UnpicklerMemoProxy_clear_impl is UnpicklerMemoProxy.clear().
func _pickle_UnpicklerMemoProxy_clear_impl(ts *ThreadState, self *UnpicklerMemoProxyObject) Value {
	unpickler := self.owner()
	memo := _Unpickler_NewMemo(unpickler.memoSize)
	if memo == nil {
		return NULL
	}
	unpickler.memoDict = NULL
	unpickler.memoLen = 0
	_Unpickler_MemoCleanup(unpickler, memo)
	return Py_None
}

// _pickle_UnpicklerMemoProxy_clear is the method wrapper of
// UnpicklerMemoProxy.clear.
func _pickle_UnpicklerMemoProxy_clear(ts *ThreadState, self Value) Value {
	return _pickle_UnpicklerMemoProxy_clear_impl(ts, UnpicklerMemoProxyObject_CAST(self))
}

/*[clinic input]
_pickle.UnpicklerMemoProxy.copy

Copy the memo to a new object.
[clinic start generated code]*/

// _pickle_UnpicklerMemoProxy_copy_impl is UnpicklerMemoProxy.copy().
func _pickle_UnpicklerMemoProxy_copy_impl(ts *ThreadState, self *UnpicklerMemoProxyObject) Value {
	unpickler := self.owner()

	newMemo := PyDict_New()

	for i := 0; i < unpickler.memoSize; i++ {
		value := unpickler.memo[i]
		if value.IsNULL() {
			continue
		}

		key := PyLong_FromSsize_t(i)
		status := PyDict_SetItem(ts, newMemo, key, value)
		if status < 0 {
			return NULL
		}
	}
	return newMemo
}

// _pickle_UnpicklerMemoProxy_copy is the method wrapper of
// UnpicklerMemoProxy.copy.
func _pickle_UnpicklerMemoProxy_copy(ts *ThreadState, self Value) Value {
	return _pickle_UnpicklerMemoProxy_copy_impl(ts, UnpicklerMemoProxyObject_CAST(self))
}

/*[clinic input]
_pickle.UnpicklerMemoProxy.__reduce__

Implement pickling support.
[clinic start generated code]*/

// _pickle_UnpicklerMemoProxy___reduce___impl is
// UnpicklerMemoProxy.__reduce__().
func _pickle_UnpicklerMemoProxy___reduce___impl(ts *ThreadState, self *UnpicklerMemoProxyObject) Value {
	contents := _pickle_UnpicklerMemoProxy_copy_impl(ts, self)
	if contents.IsNULL() {
		return NULL
	}

	reduceValue := PyTuple_New(2)
	if reduceValue == nil {
		return NULL
	}
	constructorArgs := PyTuple_New(1)
	if constructorArgs == nil {
		return NULL
	}
	PyTuple_SET_ITEM(constructorArgs, 0, contents)
	PyTuple_SET_ITEM(reduceValue, 0, typeValue(&PyDict_Type))
	PyTuple_SET_ITEM(reduceValue, 1, constructorArgs.value())
	return reduceValue.value()
}

// _pickle_UnpicklerMemoProxy___reduce__ is the method wrapper of
// UnpicklerMemoProxy.__reduce__.
func _pickle_UnpicklerMemoProxy___reduce__(ts *ThreadState, self Value) Value {
	return _pickle_UnpicklerMemoProxy___reduce___impl(ts, UnpicklerMemoProxyObject_CAST(self))
}

var (
	_PICKLE_UNPICKLERMEMOPROXY_CLEAR_METHODDEF      = PyMethodDef{MlName: "clear", MlMeth: methNoargs(_pickle_UnpicklerMemoProxy_clear), MlFlags: METH_NOARGS, MlDoc: "clear($self, /)\n--\n\nRemove all items from memo."}
	_PICKLE_UNPICKLERMEMOPROXY_COPY_METHODDEF       = PyMethodDef{MlName: "copy", MlMeth: methNoargs(_pickle_UnpicklerMemoProxy_copy), MlFlags: METH_NOARGS, MlDoc: "copy($self, /)\n--\n\nCopy the memo to a new object."}
	_PICKLE_UNPICKLERMEMOPROXY___REDUCE___METHODDEF = PyMethodDef{MlName: "__reduce__", MlMeth: methNoargs(_pickle_UnpicklerMemoProxy___reduce__), MlFlags: METH_NOARGS, MlDoc: "__reduce__($self, /)\n--\n\nImplement pickling support."}
)

// unpicklerproxy_methods are the methods of an UnpicklerMemoProxy.
var unpicklerproxy_methods = []PyMethodDef{
	_PICKLE_UNPICKLERMEMOPROXY_CLEAR_METHODDEF,
	_PICKLE_UNPICKLERMEMOPROXY_COPY_METHODDEF,
	_PICKLE_UNPICKLERMEMOPROXY___REDUCE___METHODDEF,
}

// UnpicklerMemoProxy_New returns a new memo proxy of unpickler.
func UnpicklerMemoProxy_New(unpickler *UnpicklerObject) Value {
	self := &UnpicklerMemoProxyObject{
		Object:    Object{ObType: &PyUnpicklerMemoProxy_Type},
		unpickler: valueOf(unpickler),
	}
	return valueOf(self)
}

/*****************************************************************************/

// Unpickler_get_memo returns the memo proxy of self.
func Unpickler_get_memo(ts *ThreadState, op Value, closure any) Value {
	self := UnpicklerObject_CAST(op)
	return UnpicklerMemoProxy_New(self)
}

// Unpickler_set_memo sets the memo of self from a proxy or a dict.
func Unpickler_set_memo(ts *ThreadState, op Value, obj Value, closure any) int {
	var newMemo []Value
	self := UnpicklerObject_CAST(op)
	newMemoSize := 0

	if obj.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError,
			"attribute deletion is not supported")
		return -1
	}

	if Py_IS_TYPE(obj, &PyUnpicklerMemoProxy_Type) {
		unpickler := UnpicklerMemoProxyObject_CAST(obj).owner()

		newMemoSize = unpickler.memoSize
		newMemo = _Unpickler_NewMemo(newMemoSize)

		for i := 0; i < newMemoSize; i++ {
			newMemo[i] = unpickler.memo[i]
		}
	} else if PyDict_Check(obj) {
		var i int
		var key, value Value

		newMemoSize = PyDict_GET_SIZE(asDict(obj))
		newMemo = _Unpickler_NewMemo(newMemoSize)

		for PyDict_Next(obj, &i, &key, &value) {
			if !PyLong_Check(key) {
				PyErr_SetString(ts, PyExc_TypeError,
					"memo key must be integers")
				return -1
			}
			idx := PyLong_AsSsize_t(ts, key)
			if idx == -1 && PyErr_Occurred(ts) != nil {
				return -1
			}
			if idx < 0 {
				PyErr_SetString(ts, PyExc_ValueError,
					"memo key must be positive integers.")
				return -1
			}
			// orochi: as in C, this writes into self's memo, which the
			// assignment below then discards.
			if _Unpickler_MemoPut(ts, self, idx, value) < 0 {
				return -1
			}
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"'memo' attribute must be an UnpicklerMemoProxy object "+
				"or dict, not %.200s", Py_TYPE(obj).TpName)
		return -1
	}

	_Unpickler_MemoCleanup(self, nil)
	self.memoSize = newMemoSize
	self.memo = newMemo

	return 0
}

// Unpickler_getattr is the tp_getattro of an Unpickler, which intercepts
// persistent_load.
func Unpickler_getattr(ts *ThreadState, self Value, name *StrObject) Value {
	obj := UnpicklerObject_CAST(self)
	if pyUnicode_EqualToASCIIString(ts, name.value(), "persistent_load") &&
		!obj.persistentLoadAttr.IsNULL() {
		return obj.persistentLoadAttr
	}

	return PyObject_GenericGetAttr(ts, self, name)
}

// Unpickler_setattr is the tp_setattro of an Unpickler, which intercepts
// persistent_load.
func Unpickler_setattr(ts *ThreadState, self Value, name *StrObject, value Value) int {
	if pyUnicode_EqualToASCIIString(ts, name.value(), "persistent_load") {
		obj := UnpicklerObject_CAST(self)
		obj.persistentLoadAttr = value
		return 0
	}

	return PyObject_GenericSetAttr(ts, self, name, value)
}

// Unpickler_getsets are the getsets of an Unpickler.
var Unpickler_getsets = []PyGetSetDef{
	{Name: "memo", Get: Unpickler_get_memo, Set: Unpickler_set_memo},
}

// _pickle_Unpickler_persistent_load_impl is Unpickler.persistent_load(),
// which raises an UnpicklingError.
func _pickle_Unpickler_persistent_load_impl(ts *ThreadState, self *UnpicklerObject,
	cls *TypeObject, pid Value) Value {
	st := _Pickle_GetStateByClass(ts, cls)
	if st == nil {
		return NULL
	}
	PyErr_SetString(ts, st.UnpicklingError,
		"A load persistent id instruction was encountered, "+
			"but no persistent_load function was specified.")
	return NULL
}

// _pickle_Unpickler_persistent_load is the method wrapper of
// Unpickler.persistent_load.
func _pickle_Unpickler_persistent_load(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	if len(args) != 1 || (kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0) {
		pickleArgsError(ts, "persistent_load", 1, nargs, len(args))
		return NULL
	}
	return _pickle_Unpickler_persistent_load_impl(ts, UnpicklerObject_CAST(self), cls, args[0])
}

/*[clinic input]

_pickle.Unpickler.load

    cls: defining_class

Load a pickle.

Read a pickled object representation from the open file object given
in the constructor, and return the reconstituted object hierarchy
specified therein.
[clinic start generated code]*/

// _pickle_Unpickler_load_impl is Unpickler.load().
func _pickle_Unpickler_load_impl(ts *ThreadState, self *UnpicklerObject, cls *TypeObject) Value {
	st := _Pickle_GetStateByClass(ts, cls)
	if st == nil {
		return NULL
	}

	/* Check whether the Unpickler was initialized correctly. This prevents
	   segfaulting if a subclass overridden __init__ with a function that does
	   not call Unpickler.__init__(). Here, we simply ensure that self->read
	   is not NULL. */
	if self.read.IsNULL() {
		PyErr_Format(ts, st.UnpicklingError,
			"Unpickler.__init__() was not called by %s.__init__()",
			Py_TYPE(valueOf(self)).TpName)
		return NULL
	}
	// BEGIN_USING_UNPICKLER(self, NULL)
	if self.running {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"Unpickler object is already used")
		return NULL
	}
	self.running = true
	res := load(ts, st, self)
	self.running = false // END_USING_UNPICKLER
	_Unpickler_ReleaseInput(ts, self)
	return res
}

// _pickle_Unpickler_load is the method wrapper of Unpickler.load.
func _pickle_Unpickler_load(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if len(args) != 0 {
		PyErr_SetString(ts, PyExc_TypeError, "load() takes no arguments")
		return NULL
	}
	if kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0 {
		PyErr_SetString(ts, PyExc_TypeError, "load() takes no keyword arguments")
		return NULL
	}
	return _pickle_Unpickler_load_impl(ts, UnpicklerObject_CAST(self), cls)
}

/* The name of find_class() is misleading. In newer pickle protocols, this
   function is used for loading any global (i.e., functions), not just
   classes. The name is kept only for backward compatibility. */

/*[clinic input]

_pickle.Unpickler.find_class

  cls: defining_class
  module_name: object
  global_name: object
  /

Return an object from a specified module.

If necessary, the module will be imported. Subclasses may override
this method (e.g. to restrict unpickling of arbitrary classes and
functions).

This method is called whenever a class or a function object is
loaded.  If it is not overridden, the default implementation will
look up the object in the module's global namespace.
[clinic start generated code]*/

// _pickle_Unpickler_find_class_impl is Unpickler.find_class().
func _pickle_Unpickler_find_class_impl(ts *ThreadState, self *UnpicklerObject, cls *TypeObject,
	moduleName, globalName Value) Value {
	var global Value
	var module Value

	if PySys_Audit(ts, "pickle.find_class", moduleName, globalName) < 0 {
		return NULL
	}

	/* Try to map the old names used in Python 2.x to the new ones used in
	   Python 3.x.  We do this only with old pickle protocols and when the
	   user has not disabled the feature. */
	if self.proto < 3 && self.fixImports {
		st := _Pickle_GetStateByClass(ts, cls)
		if st == nil {
			return NULL
		}

		/* Check if the global (i.e., a function or a class) was renamed
		   or moved to another module. */
		key := PyTuple_Pack(moduleName, globalName)
		if key.IsNULL() {
			return NULL
		}
		item := PyDict_GetItemWithError(ts, st.name_mapping_2to3, key)
		if !item.IsNULL() {
			if !PyTuple_Check(item) || PyTuple_GET_SIZE(asTuple(item)) != 2 {
				PyErr_Format(ts, PyExc_RuntimeError,
					"_compat_pickle.NAME_MAPPING values should be "+
						"2-tuples, not %.200s", Py_TYPE(item).TpName)
				return NULL
			}
			moduleName = PyTuple_GET_ITEM(asTuple(item), 0)
			globalName = PyTuple_GET_ITEM(asTuple(item), 1)
			if !PyUnicode_Check(moduleName) ||
				!PyUnicode_Check(globalName) {
				PyErr_Format(ts, PyExc_RuntimeError,
					"_compat_pickle.NAME_MAPPING values should be "+
						"pairs of str, not (%.200s, %.200s)",
					Py_TYPE(moduleName).TpName,
					Py_TYPE(globalName).TpName)
				return NULL
			}
		} else if PyErr_Occurred(ts) != nil {
			return NULL
		} else {
			/* Check if the module was renamed. */
			item = PyDict_GetItemWithError(ts, st.import_mapping_2to3, moduleName)
			if !item.IsNULL() {
				if !PyUnicode_Check(item) {
					PyErr_Format(ts, PyExc_RuntimeError,
						"_compat_pickle.IMPORT_MAPPING values should be "+
							"strings, not %.200s", Py_TYPE(item).TpName)
					return NULL
				}
				moduleName = item
			} else if PyErr_Occurred(ts) != nil {
				return NULL
			}
		}
	}

	/*
	 * we don't use PyImport_GetModule here, because it can return partially-
	 * initialised modules, which then cause the getattribute to fail.
	 */
	module = PyImport_Import(ts, moduleName)
	if module.IsNULL() {
		return NULL
	}
	if self.proto >= 4 {
		dottedPath := get_dotted_path(ts, globalName)
		if dottedPath.IsNULL() {
			return NULL
		}
		global = getattribute(ts, module, dottedPath, true)
		// assert(global != NULL || PyErr_Occurred())
		if global.IsNULL() && PyList_GET_SIZE(asList(dottedPath)) > 1 {
			exc := PyErr_GetRaisedException(ts)
			PyErr_Format(ts, PyExc_AttributeError,
				"Can't resolve path %R on module %R",
				globalName, moduleName)
			_PyErr_ChainExceptions1(ts, exc)
		}
	} else {
		global = PyObject_GetAttr(ts, module, globalName)
	}
	return global
}

// _pickle_Unpickler_find_class is the method wrapper of
// Unpickler.find_class.
func _pickle_Unpickler_find_class(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	if len(args) != 2 || (kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0) {
		pickleArgsError(ts, "find_class", 2, nargs, len(args))
		return NULL
	}
	return _pickle_Unpickler_find_class_impl(ts, UnpicklerObject_CAST(self), cls, args[0], args[1])
}

/*[clinic input]

_pickle.Unpickler.__sizeof__ -> size_t

Returns size in memory, in bytes.
[clinic start generated code]*/

// _pickle_Unpickler___sizeof___impl is Unpickler.__sizeof__().
func _pickle_Unpickler___sizeof___impl(ts *ThreadState, self *UnpicklerObject) int64 {
	res := int64(self.ObType.TpBasicsize) // _PyObject_SIZE(Py_TYPE(self))
	if self.memo != nil {
		res += int64(self.memoSize) * 8 // sizeof(PyObject *)
	}
	if self.marks != nil {
		res += int64(len(self.marks)) * 8 // sizeof(Py_ssize_t)
	}
	// orochi: there is no input_line buffer; its size is kept.
	res += int64(self.inputLineSize)
	res += int64(len(self.encoding) + 1)
	res += int64(len(self.errors) + 1)
	return res
}

// _pickle_Unpickler___sizeof__ is the method wrapper of
// Unpickler.__sizeof__.
func _pickle_Unpickler___sizeof__(ts *ThreadState, self Value) Value {
	res := _pickle_Unpickler___sizeof___impl(ts, UnpicklerObject_CAST(self))
	if res < 0 {
		return NULL
	}
	return PyLong_FromSsize_t(int(res))
}

var (
	_PICKLE_UNPICKLER_PERSISTENT_LOAD_METHODDEF = PyMethodDef{MlName: "persistent_load", MlMeth: methMethod(_pickle_Unpickler_persistent_load), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: "persistent_load($self, pid, /)\n--\n\n"}
	_PICKLE_UNPICKLER_LOAD_METHODDEF            = PyMethodDef{MlName: "load", MlMeth: methMethod(_pickle_Unpickler_load), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _pickle_Unpickler_load__doc__}
	_PICKLE_UNPICKLER_FIND_CLASS_METHODDEF      = PyMethodDef{MlName: "find_class", MlMeth: methMethod(_pickle_Unpickler_find_class), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _pickle_Unpickler_find_class__doc__}
	_PICKLE_UNPICKLER___SIZEOF___METHODDEF      = PyMethodDef{MlName: "__sizeof__", MlMeth: methNoargs(_pickle_Unpickler___sizeof__), MlFlags: METH_NOARGS, MlDoc: "__sizeof__($self, /)\n--\n\nReturns size in memory, in bytes."}
)

// Unpickler_methods are the methods of an Unpickler.
var Unpickler_methods = []PyMethodDef{
	_PICKLE_UNPICKLER_PERSISTENT_LOAD_METHODDEF,
	_PICKLE_UNPICKLER_LOAD_METHODDEF,
	_PICKLE_UNPICKLER_FIND_CLASS_METHODDEF,
	_PICKLE_UNPICKLER___SIZEOF___METHODDEF,
}

// _pickle_Pickler___init___parser describes the parameters of
// Pickler.__init__.
var _pickle_Pickler___init___parser = _PyArg_Parser{
	keywords: []string{"file", "protocol", "fix_imports", "buffer_callback"},
	fname:    "Pickler",
}

/*[clinic input]

_pickle.Pickler.__init__

  file: object
  protocol: object = None
  fix_imports: bool = True
  buffer_callback: object = None

This takes a binary file for writing a pickle data stream.

The optional *protocol* argument tells the pickler to use the given
protocol; supported protocols are 0, 1, 2, 3, 4 and 5.  The default
protocol is 5. It was introduced in Python 3.8, and is incompatible
with previous versions.

Specifying a negative protocol version selects the highest protocol
version supported.  The higher the protocol used, the more recent the
version of Python needed to read the pickle produced.

The *file* argument must have a write() method that accepts a single
bytes argument. It can thus be a file object opened for binary
writing, an io.BytesIO instance, or any other custom object that meets
this interface.

If *fix_imports* is True and protocol is less than 3, pickle will try
to map the new Python 3 names to the old module names used in Python
2, so that the pickle data stream is readable with Python 2.

If *buffer_callback* is None (the default), buffer views are
serialized into *file* as part of the pickle stream.

If *buffer_callback* is not None, then it can be called any number
of times with a buffer view.  If the callback returns a false value
(such as None), the given buffer is out-of-band; otherwise the
buffer is serialized in-band, i.e. inside the pickle stream.

It is an error if *buffer_callback* is not None and *protocol*
is None or smaller than 5.

[clinic start generated code]*/

// _pickle_Pickler___init___impl is Pickler.__init__().
func _pickle_Pickler___init___impl(ts *ThreadState, self *PicklerObject, file Value,
	protocol Value, fixImports bool, bufferCallback Value) int {
	// BEGIN_USING_PICKLER(self, -1)
	if self.running {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"Pickler object is already used")
		return -1
	}
	self.running = true

	returnValue := -1
	/* In case of multiple __init__() calls, clear previous content. */
	if !self.write.IsNULL() {
		Pickler_clear(self)
	}

	/* memo and output_buffer may have already been created in _Pickler_New */
	// orochi: C makes the memo after the next three steps. One of them can
	// fail, or run Python code that looks at the memo (file.write as a
	// property), which leaves a Pickler without a memo that dump() accepts.
	if self.memo == nil {
		self.memo = PyMemoTable_New()
	}

	if _Pickler_SetProtocol(ts, self, protocol, fixImports) < 0 {
		goto error
	}
	if _Pickler_SetOutputStream(ts, self, file) < 0 {
		goto error
	}
	if _Pickler_SetBufferCallback(ts, self, bufferCallback) < 0 {
		goto error
	}
	self.outputLen = 0
	if self.outputBuffer == nil {
		self.maxOutputLen = WRITE_BUF_SIZE
		self.outputBuffer = make([]byte, WRITE_BUF_SIZE)
	}

	self.fast = 0
	self.fastNesting = 0
	self.fastMemo = NULL

	if self.dispatchTable.IsNULL() {
		if PyObject_GetOptionalAttr(ts, valueOf(self), _Py_ID.dispatch_table.value(),
			&self.dispatchTable) < 0 {
			goto error
		}
	}

	self.running = false // END_USING_PICKLER
	return 0

error:
	self.running = false // END_USING_PICKLER
	return returnValue
}

// Pickler_clear drops the references of self (C's Pickler_clear).
func Pickler_clear(self *PicklerObject) {
	self.outputBuffer = nil
	self.write = NULL
	self.persistentID = NULL
	self.persistentIDAttr = NULL
	self.dispatchTable = NULL
	self.fastMemo = NULL
	self.reducerOverride = NULL
	self.bufferCallback = NULL

	if self.memo != nil {
		self.memo = nil
	}
}

// _pickle_Pickler___init__ is the parsing of Pickler.__init__'s
// arguments that Argument Clinic generates.
func _pickle_Pickler___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	returnValue := -1
	var argsbuf [4]Value
	nargs := PyTuple_GET_SIZE(args)
	var file Value
	protocol := Py_None
	fixImports := true
	bufferCallback := Py_None

	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &_pickle_Pickler___init___parser,
		/*minpos*/ 1 /*maxpos*/, 4 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	fastargs = picklePadArgs(fastargs, argsbuf[:])
	file = fastargs[0]
	if !fastargs[1].IsNULL() {
		protocol = fastargs[1]
	}
	if !fastargs[2].IsNULL() {
		t := PyObject_IsTrue(ts, fastargs[2])
		if t < 0 {
			goto exit
		}
		fixImports = t != 0
	}
	if !fastargs[3].IsNULL() {
		bufferCallback = fastargs[3]
	}
	returnValue = _pickle_Pickler___init___impl(ts, PicklerObject_CAST(self), file, protocol, fixImports, bufferCallback)

exit:
	return returnValue
}

// _pickle_Unpickler___init___parser describes the parameters of
// Unpickler.__init__.
var _pickle_Unpickler___init___parser = _PyArg_Parser{
	keywords: []string{"file", "fix_imports", "encoding", "errors", "buffers"},
	fname:    "Unpickler",
}

/*[clinic input]

_pickle.Unpickler.__init__

  file: object
  *
  fix_imports: bool = True
  encoding: str = 'ASCII'
  errors: str = 'strict'
  buffers: object(c_default="NULL") = ()

This takes a binary file for reading a pickle data stream.
[clinic start generated code]*/

// _pickle_Unpickler___init___impl is Unpickler.__init__().
func _pickle_Unpickler___init___impl(ts *ThreadState, self *UnpicklerObject, file Value,
	fixImports bool, encoding, errors cstring, buffers Value) int {
	// BEGIN_USING_UNPICKLER(self, -1)
	if self.running {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"Unpickler object is already used")
		return -1
	}
	self.running = true

	/* In case of multiple __init__() calls, clear previous content. */
	if !self.read.IsNULL() {
		Unpickler_clear(ts, self)
	}

	// orochi: C makes the stack and the memo after the next three steps. One
	// of them can fail, or run Python code that looks at the memo (file.read
	// as a property), which leaves an Unpickler without a stack or a memo that
	// load() accepts.
	self.stack = Pdata_New()
	self.memoSize = 32
	self.memo = _Unpickler_NewMemo(self.memoSize)

	if _Unpickler_SetInputStream(ts, self, file) < 0 {
		goto error
	}
	if _Unpickler_SetInputEncoding(self, encoding, errors) < 0 {
		goto error
	}
	if _Unpickler_SetBuffers(ts, self, buffers) < 0 {
		goto error
	}
	self.fixImports = fixImports

	self.frameEnd = -1
	self.savedInputLen = 0
	self.proto = 0

	self.running = false // END_USING_UNPICKLER
	return 0

error:
	self.running = false // END_USING_UNPICKLER
	return -1
}

// Unpickler_clear drops the references of self (C's Unpickler_clear).
func Unpickler_clear(ts *ThreadState, self *UnpicklerObject) {
	self.readline = NULL
	self.readinto = NULL
	self.read = NULL
	self.peek = NULL
	self.buffers = NULL
	self.persistentLoad = NULL
	self.persistentLoadAttr = NULL
	self.inputBuffer = nil
	self.inputLen = 0
	self.lookEnd = 0
	self.nextReadIdx = 0
	self.prefetchedIdx = 0
	self.frameEnd = -1
	self.savedInputLen = 0
	self.memo = nil
	self.memoSize = 0 // orochi: C keeps the size of the memo that it frees
	self.memoDict = NULL
	if !self.buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &self.buffer)
	}
	if self.stack != nil {
		Pdata_clear(self.stack, 0)
	}
}

// _pickle_Unpickler___init__ is the parsing of Unpickler.__init__'s
// arguments that Argument Clinic generates.
func _pickle_Unpickler___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	returnValue := -1
	var argsbuf [5]Value
	nargs := PyTuple_GET_SIZE(args)
	var file Value
	fixImports := true
	encoding := cstr("ASCII")
	errors := cstr("strict")
	buffers := NULL

	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &_pickle_Unpickler___init___parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	fastargs = picklePadArgs(fastargs, argsbuf[:])
	file = fastargs[0]
	if !fastargs[1].IsNULL() {
		t := PyObject_IsTrue(ts, fastargs[1])
		if t < 0 {
			goto exit
		}
		fixImports = t != 0
	}
	if !fastargs[2].IsNULL() {
		if !PyUnicode_Check(fastargs[2]) {
			PyErr_Format(ts, PyExc_TypeError,
				"Unpickler() argument 'encoding' must be str, not %.50s",
				typeNameOrNone(fastargs[2]))
			goto exit
		}
		enc, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(fastargs[2]))
		if !ok {
			goto exit
		}
		if strings.IndexByte(string(enc), 0) >= 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"embedded null character")
			goto exit
		}
		encoding = cstr(string(enc))
	}
	if !fastargs[3].IsNULL() {
		if !PyUnicode_Check(fastargs[3]) {
			PyErr_Format(ts, PyExc_TypeError,
				"Unpickler() argument 'errors' must be str, not %.50s",
				typeNameOrNone(fastargs[3]))
			goto exit
		}
		errs, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(fastargs[3]))
		if !ok {
			goto exit
		}
		if strings.IndexByte(string(errs), 0) >= 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"embedded null character")
			goto exit
		}
		errors = cstr(string(errs))
	}
	if !fastargs[4].IsNULL() {
		buffers = fastargs[4]
	}
	returnValue = _pickle_Unpickler___init___impl(ts, UnpicklerObject_CAST(self), file, fixImports, encoding, errors, buffers)

exit:
	return returnValue
}

/*[clinic input]
module _pickle
[clinic start generated code]*/

// picklePadArgs pads the result of _PyArg_UnpackKeywords, which the
// fast path of returns as the unpadded arguments, to the length of buf
// with NULLs (orochi: the C copies into a fixed-size buffer and never
// reads past the arguments the callers pass; Go slices are bounds-checked).
func picklePadArgs(args, buf []Value) []Value {
	if len(args) >= len(buf) {
		return args
	}
	for i := range buf {
		buf[i] = NULL
	}
	copy(buf, args)
	return buf
}

// _pickle_dump_impl is _pickle.dump().
func _pickle_dump_impl(ts *ThreadState, module, obj, file, protocol Value,
	fixImports bool, bufferCallback Value) Value {
	state := _pickle_get_state(ts)
	if state == nil {
		return NULL
	}
	pickler := _Pickler_New(ts)

	if pickler == nil {
		return NULL
	}

	if _Pickler_SetProtocol(ts, pickler, protocol, fixImports) < 0 {
		goto error
	}

	if _Pickler_SetOutputStream(ts, pickler, file) < 0 {
		goto error
	}

	if _Pickler_SetBufferCallback(ts, pickler, bufferCallback) < 0 {
		goto error
	}

	if dump(ts, state, pickler, obj) < 0 {
		goto error
	}

	if _Pickler_FlushToFile(ts, pickler) < 0 {
		goto error
	}

	pickleFreePrivateMemo(pickler)
	return Py_None

error:
	pickleFreePrivateMemo(pickler)
	return NULL
}

var _pickle_dump_parser = _PyArg_Parser{
	keywords: []string{"obj", "file", "protocol", "fix_imports", "buffer_callback"},
	fname:    "dump",
}

// _pickle_dump is the parsing of _pickle.dump's arguments that Argument
// Clinic generates.
func _pickle_dump(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [5]Value
	var obj, file Value
	protocol := Py_None
	fixImports := true
	bufferCallback := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_pickle_dump_parser,
		/*minpos*/ 2 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	args = picklePadArgs(args, argsbuf[:])
	obj = args[0]
	file = args[1]
	if !args[2].IsNULL() {
		protocol = args[2]
	}
	if !args[3].IsNULL() {
		t := PyObject_IsTrue(ts, args[3])
		if t < 0 {
			return NULL
		}
		fixImports = t != 0
	}
	if !args[4].IsNULL() {
		bufferCallback = args[4]
	}
	return _pickle_dump_impl(ts, module, obj, file, protocol, fixImports, bufferCallback)
}

// _pickle_dumps_impl is _pickle.dumps().
func _pickle_dumps_impl(ts *ThreadState, module, obj, protocol Value,
	fixImports bool, bufferCallback Value) Value {
	var result Value
	state := _pickle_get_state(ts)
	if state == nil {
		return NULL
	}
	pickler := _Pickler_New(ts)

	if pickler == nil {
		return NULL
	}

	if _Pickler_SetProtocol(ts, pickler, protocol, fixImports) < 0 {
		goto error
	}

	if _Pickler_SetBufferCallback(ts, pickler, bufferCallback) < 0 {
		goto error
	}

	if dump(ts, state, pickler, obj) < 0 {
		goto error
	}

	result = _Pickler_GetString(ts, pickler)
	pickleFreePrivateMemo(pickler)
	return result

error:
	pickleFreePrivateMemo(pickler)
	return NULL
}

// pickleFreePrivateMemo recycles the memo table of the pickler of dumps or
// dump, which no other code holds, as Py_DECREF(pickler) frees it in C.
func pickleFreePrivateMemo(pickler *PicklerObject) {
	if memo := pickler.memo; memo != nil {
		pickler.memo = nil
		pickleFreeMemoEntries(memo.mtTable)
		memo.mtTable = nil
	}
}

var _pickle_dumps_parser = _PyArg_Parser{
	keywords: []string{"obj", "protocol", "fix_imports", "buffer_callback"},
	fname:    "dumps",
}

// _pickle_dumps is the parsing of _pickle.dumps's arguments that
// Argument Clinic generates.
func _pickle_dumps(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [4]Value
	var obj Value
	protocol := Py_None
	fixImports := true
	bufferCallback := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_pickle_dumps_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	args = picklePadArgs(args, argsbuf[:])
	obj = args[0]
	if !args[1].IsNULL() {
		protocol = args[1]
	}
	if !args[2].IsNULL() {
		t := PyObject_IsTrue(ts, args[2])
		if t < 0 {
			return NULL
		}
		fixImports = t != 0
	}
	if !args[3].IsNULL() {
		bufferCallback = args[3]
	}
	return _pickle_dumps_impl(ts, module, obj, protocol, fixImports, bufferCallback)
}

// _pickle_load_impl is _pickle.load().
func _pickle_load_impl(ts *ThreadState, module, file Value, fixImports bool,
	encoding, errors cstring, buffers Value) Value {
	unpickler := _Unpickler_New(ts)

	if unpickler == nil {
		return NULL
	}

	if _Unpickler_SetInputStream(ts, unpickler, file) < 0 {
		goto error
	}

	if _Unpickler_SetInputEncoding(unpickler, encoding, errors) < 0 {
		goto error
	}

	if _Unpickler_SetBuffers(ts, unpickler, buffers) < 0 {
		goto error
	}

	unpickler.fixImports = fixImports

	{
		state := _pickle_get_state(ts)
		if state == nil {
			return NULL
		}
		result := load(ts, state, unpickler)
		_Unpickler_Recycle(ts, unpickler)
		return result
	}

error:
	_Unpickler_Recycle(ts, unpickler)
	return NULL
}

var _pickle_load_parser = _PyArg_Parser{
	keywords: []string{"file", "fix_imports", "encoding", "errors", "buffers"},
	fname:    "load",
}

// pickleStrArg converts the str argument name of the function fname to
// its UTF-8, as clinic's str converter does.
func pickleStrArg(ts *ThreadState, fname, name string, v Value, out *cstring) bool {
	if !PyUnicode_Check(v) {
		PyErr_Format(ts, PyExc_TypeError,
			"%s() argument '%s' must be str, not %.50s",
			fname, name, typeNameOrNone(v))
		return false
	}
	s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(v))
	if !ok {
		return false
	}
	if strings.IndexByte(string(s), 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"embedded null character")
		return false
	}
	*out = cstr(string(s))
	return true
}

// _pickle_load is the parsing of _pickle.load's arguments that Argument
// Clinic generates.
func _pickle_load(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [5]Value
	var file Value
	fixImports := true
	encoding := cstr("ASCII")
	errors := cstr("strict")
	buffers := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_pickle_load_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	args = picklePadArgs(args, argsbuf[:])
	file = args[0]
	if !args[1].IsNULL() {
		t := PyObject_IsTrue(ts, args[1])
		if t < 0 {
			return NULL
		}
		fixImports = t != 0
	}
	if !args[2].IsNULL() {
		if !pickleStrArg(ts, "load", "encoding", args[2], &encoding) {
			return NULL
		}
	}
	if !args[3].IsNULL() {
		if !pickleStrArg(ts, "load", "errors", args[3], &errors) {
			return NULL
		}
	}
	if !args[4].IsNULL() {
		buffers = args[4]
	}
	return _pickle_load_impl(ts, module, file, fixImports, encoding, errors, buffers)
}

// _pickle_loads_impl is _pickle.loads().
func _pickle_loads_impl(ts *ThreadState, module, data Value, fixImports bool,
	encoding, errors cstring, buffers Value) Value {
	unpickler := _Unpickler_New(ts)

	if unpickler == nil {
		return NULL
	}

	if _Unpickler_SetStringInput(ts, unpickler, data) < 0 {
		goto error
	}

	if _Unpickler_SetInputEncoding(unpickler, encoding, errors) < 0 {
		goto error
	}

	if _Unpickler_SetBuffers(ts, unpickler, buffers) < 0 {
		goto error
	}

	unpickler.fixImports = fixImports

	{
		state := _pickle_get_state(ts)
		if state == nil {
			return NULL
		}
		result := load(ts, state, unpickler)
		_Unpickler_Recycle(ts, unpickler)
		return result
	}

error:
	_Unpickler_Recycle(ts, unpickler)
	return NULL
}

var _pickle_loads_parser = _PyArg_Parser{
	keywords: []string{"", "fix_imports", "encoding", "errors", "buffers"},
	fname:    "loads",
}

// _pickle_loads is the parsing of _pickle.loads's arguments that
// Argument Clinic generates.
func _pickle_loads(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [5]Value
	var data Value
	fixImports := true
	encoding := cstr("ASCII")
	errors := cstr("strict")
	buffers := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_pickle_loads_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	args = picklePadArgs(args, argsbuf[:])
	data = args[0]
	if !args[1].IsNULL() {
		t := PyObject_IsTrue(ts, args[1])
		if t < 0 {
			return NULL
		}
		fixImports = t != 0
	}
	if !args[2].IsNULL() {
		if !pickleStrArg(ts, "loads", "encoding", args[2], &encoding) {
			return NULL
		}
	}
	if !args[3].IsNULL() {
		if !pickleStrArg(ts, "loads", "errors", args[3], &errors) {
			return NULL
		}
	}
	if !args[4].IsNULL() {
		buffers = args[4]
	}
	return _pickle_loads_impl(ts, module, data, fixImports, encoding, errors, buffers)
}

var (
	_PICKLE_DUMP_METHODDEF  = PyMethodDef{MlName: "dump", MlMeth: methFastcallKw(_pickle_dump), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _pickle_dump__doc__}
	_PICKLE_DUMPS_METHODDEF = PyMethodDef{MlName: "dumps", MlMeth: methFastcallKw(_pickle_dumps), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _pickle_dumps__doc__}
	_PICKLE_LOAD_METHODDEF  = PyMethodDef{MlName: "load", MlMeth: methFastcallKw(_pickle_load), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _pickle_load__doc__}
	_PICKLE_LOADS_METHODDEF = PyMethodDef{MlName: "loads", MlMeth: methFastcallKw(_pickle_loads), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _pickle_loads__doc__}
)

// pickle_methods are the module functions of _pickle.
var pickle_methods = []PyMethodDef{
	_PICKLE_DUMP_METHODDEF,
	_PICKLE_DUMPS_METHODDEF,
	_PICKLE_LOAD_METHODDEF,
	_PICKLE_LOADS_METHODDEF,
}

/*****************************************************************************/

// _pickle_exec is the exec of the _pickle module (C's _pickle_exec).
func _pickle_exec(ts *ThreadState, m Value) int {
	st := _pickle_get_state(ts)
	if st == nil {
		return -1
	}
	asModule(m).mdState = st

	/* Add types */
	if PyModule_AddType(ts, m, &PyPickleBuffer_Type) < 0 {
		return -1
	}
	if PyModule_AddType(ts, m, asType(st.Pickler_Type)) < 0 {
		return -1
	}
	if PyModule_AddType(ts, m, asType(st.Unpickler_Type)) < 0 {
		return -1
	}

	/* Initialize the exceptions: _pickle_get_state makes them. */
	if PyModule_AddObjectRef(ts, m, "PickleError", typeValue(st.PickleError)) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, m, "PicklingError", typeValue(st.PicklingError)) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, m, "UnpicklingError", typeValue(st.UnpicklingError)) < 0 {
		return -1
	}

	return 0
}

// _picklemodule is the definition of the _pickle module.
var _picklemodule = PyModuleDef{
	MName:    "_pickle",
	MDoc:     pickle_module_doc,
	MMethods: pickle_methods,
	MExec:    _pickle_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__pickle makes the _pickle module.
func PyInit__pickle(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_picklemodule)
}

func init() {
	// pickler_type_slots and pickler_type_spec.
	PyPickler_Type = TypeObject{
		TpName:      "_pickle.Pickler",
		specSlots:   true,
		TpBasicsize: 152, // sizeof(PicklerObject)
		// Py_tp_dealloc, Py_tp_clear, Py_tp_traverse, Py_tp_alloc and
		// Py_tp_free: see the header.
		TpGetattro: Pickler_getattr,
		TpSetattro: Pickler_setattr,
		TpMethods:  Pickler_methods,
		TpMembers:  Pickler_members,
		TpGetset:   Pickler_getsets,
		TpDoc:      _pickle_Pickler___init____doc__,
		TpInit:     _pickle_Pickler___init__,
		TpNew:      PyType_GenericNew,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[PicklerObject](0),
	}

	// unpickler_type_slots and unpickler_type_spec.
	PyUnpickler_Type = TypeObject{
		TpName:      "_pickle.Unpickler",
		specSlots:   true,
		TpBasicsize: 304, // sizeof(UnpicklerObject)
		TpGetattro:  Unpickler_getattr,
		TpSetattro:  Unpickler_setattr,
		TpMethods:   Unpickler_methods,
		TpGetset:    Unpickler_getsets,
		TpDoc:       _pickle_Unpickler___init____doc__,
		TpInit:      _pickle_Unpickler___init__,
		TpNew:       PyType_GenericNew,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[UnpicklerObject](0),
	}

	// memoproxy_slots and memoproxy_spec.
	PyPicklerMemoProxy_Type = TypeObject{
		TpName:      "_pickle.PicklerMemoProxy",
		specSlots:   true,
		TpBasicsize: int(unsafe.Sizeof(PicklerMemoProxyObject{})),
		TpMethods:   picklerproxy_methods,
		TpHash:      PyObject_HashNotImplemented,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[PicklerMemoProxyObject](0),
	}

	// unpickler_memoproxy_slots and unpickler_memoproxy_spec.
	PyUnpicklerMemoProxy_Type = TypeObject{
		TpName:      "_pickle.UnpicklerMemoProxy",
		specSlots:   true,
		TpBasicsize: int(unsafe.Sizeof(UnpicklerMemoProxyObject{})),
		TpMethods:   unpicklerproxy_methods,
		TpHash:      PyObject_HashNotImplemented,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[UnpicklerMemoProxyObject](0),
	}

	registerStaticType(&PyPickler_Type)
	registerStaticType(&PyUnpickler_Type)
	registerStaticType(&PyPicklerMemoProxy_Type)
	registerStaticType(&PyUnpicklerMemoProxy_Type)

	PyImport_AppendInittab("_pickle", PyInit__pickle)
}

const _pickle_Pickler___init____doc__ = "Pickler(file, protocol=None, fix_imports=True, buffer_callback=None)\n" +
	"--\n" +
	"\n" +
	"This takes a binary file for writing a pickle data stream.\n" +
	"\n" +
	"The optional *protocol* argument tells the pickler to use the given\n" +
	"protocol; supported protocols are 0, 1, 2, 3, 4 and 5.  The default\n" +
	"protocol is 5. It was introduced in Python 3.8, and is incompatible\n" +
	"with previous versions.\n" +
	"\n" +
	"Specifying a negative protocol version selects the highest protocol\n" +
	"version supported.  The higher the protocol used, the more recent the\n" +
	"version of Python needed to read the pickle produced.\n" +
	"\n" +
	"The *file* argument must have a write() method that accepts a single\n" +
	"bytes argument. It can thus be a file object opened for binary\n" +
	"writing, an io.BytesIO instance, or any other custom object that meets\n" +
	"this interface.\n" +
	"\n" +
	"If *fix_imports* is True and protocol is less than 3, pickle will try\n" +
	"to map the new Python 3 names to the old module names used in Python\n" +
	"2, so that the pickle data stream is readable with Python 2.\n" +
	"\n" +
	"If *buffer_callback* is None (the default), buffer views are\n" +
	"serialized into *file* as part of the pickle stream.\n" +
	"\n" +
	"If *buffer_callback* is not None, then it can be called any number\n" +
	"of times with a buffer view.  If the callback returns a false value\n" +
	"(such as None), the given buffer is out-of-band; otherwise the\n" +
	"buffer is serialized in-band, i.e. inside the pickle stream.\n" +
	"\n" +
	"It is an error if *buffer_callback* is not None and *protocol*\n" +
	"is None or smaller than 5."

const _pickle_Unpickler_load__doc__ = "load($self, /)\n" +
	"--\n" +
	"\n" +
	"Load a pickle.\n" +
	"\n" +
	"Read a pickled object representation from the open file object given\n" +
	"in the constructor, and return the reconstituted object hierarchy\n" +
	"specified therein."

const _pickle_Unpickler_find_class__doc__ = "find_class($self, module_name, global_name, /)\n" +
	"--\n" +
	"\n" +
	"Return an object from a specified module.\n" +
	"\n" +
	"If necessary, the module will be imported. Subclasses may override\n" +
	"this method (e.g. to restrict unpickling of arbitrary classes and\n" +
	"functions).\n" +
	"\n" +
	"This method is called whenever a class or a function object is\n" +
	"needed.  Both arguments passed are str objects."

const _pickle_dump__doc__ = "dump($module, /, obj, file, protocol=None, *, fix_imports=True,\n" +
	"     buffer_callback=None)\n" +
	"--\n" +
	"\n" +
	"Write a pickled representation of obj to the open file object file.\n" +
	"\n" +
	"This is equivalent to ``Pickler(file, protocol).dump(obj)``, but may\n" +
	"be more efficient.\n" +
	"\n" +
	"The optional *protocol* argument tells the pickler to use the given\n" +
	"protocol; supported protocols are 0, 1, 2, 3, 4 and 5.  The default\n" +
	"protocol is 5. It was introduced in Python 3.8, and is incompatible\n" +
	"with previous versions.\n" +
	"\n" +
	"Specifying a negative protocol version selects the highest protocol\n" +
	"version supported.  The higher the protocol used, the more recent the\n" +
	"version of Python needed to read the pickle produced.\n" +
	"\n" +
	"The *file* argument must have a write() method that accepts a single\n" +
	"bytes argument.  It can thus be a file object opened for binary\n" +
	"writing, an io.BytesIO instance, or any other custom object that meets\n" +
	"this interface.\n" +
	"\n" +
	"If *fix_imports* is True and protocol is less than 3, pickle will try\n" +
	"to map the new Python 3 names to the old module names used in Python\n" +
	"2, so that the pickle data stream is readable with Python 2.\n" +
	"\n" +
	"If *buffer_callback* is None (the default), buffer views are serialized\n" +
	"into *file* as part of the pickle stream.  It is an error if\n" +
	"*buffer_callback* is not None and *protocol* is None or smaller than 5."

const _pickle_dumps__doc__ = "dumps($module, /, obj, protocol=None, *, fix_imports=True,\n" +
	"      buffer_callback=None)\n" +
	"--\n" +
	"\n" +
	"Return the pickled representation of the object as a bytes object.\n" +
	"\n" +
	"The optional *protocol* argument tells the pickler to use the given\n" +
	"protocol; supported protocols are 0, 1, 2, 3, 4 and 5.  The default\n" +
	"protocol is 5. It was introduced in Python 3.8, and is incompatible\n" +
	"with previous versions.\n" +
	"\n" +
	"Specifying a negative protocol version selects the highest protocol\n" +
	"version supported.  The higher the protocol used, the more recent the\n" +
	"version of Python needed to read the pickle produced.\n" +
	"\n" +
	"If *fix_imports* is True and *protocol* is less than 3, pickle will\n" +
	"try to map the new Python 3 names to the old module names used in\n" +
	"Python 2, so that the pickle data stream is readable with Python 2.\n" +
	"\n" +
	"If *buffer_callback* is None (the default), buffer views are serialized\n" +
	"into *file* as part of the pickle stream.  It is an error if\n" +
	"*buffer_callback* is not None and *protocol* is None or smaller than 5."

const _pickle_load__doc__ = "load($module, /, file, *, fix_imports=True, encoding='ASCII',\n" +
	"     errors='strict', buffers=())\n" +
	"--\n" +
	"\n" +
	"Read and return an object from the pickle data stored in a file.\n" +
	"\n" +
	"This is equivalent to ``Unpickler(file).load()``, but may be more\n" +
	"efficient.\n" +
	"\n" +
	"The protocol version of the pickle is detected automatically, so no\n" +
	"protocol argument is needed.  Bytes past the pickled object's\n" +
	"representation are ignored.\n" +
	"\n" +
	"The argument *file* must have two methods, a read() method that takes\n" +
	"an integer argument, and a readline() method that requires no\n" +
	"arguments.  Both methods should return bytes.  Thus *file* can be a\n" +
	"binary file object opened for reading, an io.BytesIO object, or any\n" +
	"other custom object that meets this interface.\n" +
	"\n" +
	"Optional keyword arguments are *fix_imports*, *encoding* and *errors*,\n" +
	"which are used to control compatibility support for pickle stream\n" +
	"generated by Python 2.  If *fix_imports* is True, pickle will try to\n" +
	"map the old Python 2 names to the new names used in Python 3.  The\n" +
	"*encoding* and *errors* tell pickle how to decode 8-bit string\n" +
	"instances pickled by Python 2; these default to 'ASCII' and 'strict',\n" +
	"respectively.  The *encoding* can be 'bytes' to read these 8-bit\n" +
	"string instances as bytes objects."

const _pickle_loads__doc__ = "loads($module, data, /, *, fix_imports=True, encoding='ASCII',\n" +
	"      errors='strict', buffers=())\n" +
	"--\n" +
	"\n" +
	"Read and return an object from the given pickle data.\n" +
	"\n" +
	"The protocol version of the pickle is detected automatically, so no\n" +
	"protocol argument is needed.  Bytes past the pickled object's\n" +
	"representation are ignored.\n" +
	"\n" +
	"Optional keyword arguments are *fix_imports*, *encoding* and *errors*,\n" +
	"which are used to control compatibility support for pickle stream\n" +
	"generated by Python 2.  If *fix_imports* is True, pickle will try to\n" +
	"map the old Python 2 names to the new names used in Python 3.  The\n" +
	"*encoding* and *errors* tell pickle how to decode 8-bit string\n" +
	"instances pickled by Python 2; these default to 'ASCII' and 'strict',\n" +
	"respectively.  The *encoding* can be 'bytes' to read these 8-bit\n" +
	"string instances as bytes objects."

const _pickle_Unpickler___init____doc__ = "Unpickler(file, *, fix_imports=True, encoding='ASCII', errors='strict',\n" +
	"          buffers=())\n" +
	"--\n" +
	"\n" +
	"This takes a binary file for reading a pickle data stream.\n" +
	"\n" +
	"The protocol version of the pickle is detected automatically, so no\n" +
	"protocol argument is needed.  Bytes past the pickled object's\n" +
	"representation are ignored.\n" +
	"\n" +
	"The argument *file* must have two methods, a read() method that takes\n" +
	"an integer argument, and a readline() method that requires no\n" +
	"arguments.  Both methods should return bytes.  Thus *file* can be a\n" +
	"binary file object opened for reading, an io.BytesIO object, or any\n" +
	"other custom object that meets this interface.\n" +
	"\n" +
	"Optional keyword arguments are *fix_imports*, *encoding* and *errors*,\n" +
	"which are used to control compatibility support for pickle stream\n" +
	"generated by Python 2.  If *fix_imports* is True, pickle will try to\n" +
	"map the old Python 2 names to the new names used in Python 3.  The\n" +
	"*encoding* and *errors* tell pickle how to decode 8-bit string\n" +
	"instances pickled by Python 2; these default to 'ASCII' and 'strict',\n" +
	"respectively.  The *encoding* can be 'bytes' to read these 8-bit\n" +
	"string instances as bytes objects."
