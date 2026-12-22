// Translates Modules/blake2module.c of CPython 3.15.3 with
// Modules/clinic/blake2module.c.h: the built-in module _blake2 (BLAKE2b and
// BLAKE2s), which hashlib uses for blake2b and blake2s.
//
// orochi: how this differs from CPython:
//   - BLAKE2b and BLAKE2s are blake2_hacl.go, the translation of HACL*'s
//     portable Hacl_Hash_Blake2b.c and Hacl_Hash_Blake2s.c. The SIMD
//     versions (Hacl_Hash_Blake2b_Simd256.c, Hacl_Hash_Blake2s_Simd128.c)
//     are not translated, as CPython's build for macOS on arm64 leaves them
//     out: the code under _Py_HACL_CAN_COMPILE_VEC128 and
//     _Py_HACL_CAN_COMPILE_VEC256 (has_simd128, has_simd256,
//     blake2_get_state_from_type, the impl cases Blake2s_128 and
//     Blake2b_256, the union members blake2s_128_state and
//     blake2b_256_state) is left out, so the impl of an object is Blake2b or
//     Blake2s. They compute the same digests.
//   - detect_cpu_features runs no cpuid (C does only with __x86_64__ and
//     GCC, or _M_X64), so the flags stay false, as on arm64; they would only
//     choose the SIMD versions.
//   - The C macros ECX_SSE3 through EDX_CMOV, ADD_INT, ADD_INT_CONST,
//     HACL_UPDATE_LOOP and HACL_UPDATE, which hmacmodule.c and other modules
//     also define, start with blake2_ here, and the static function update
//     is blake2_update. The macros become functions.
//   - The union of Blake2Object, of which impl tells the member in use, is
//     two fields.
//   - The types _blake2.blake2b and _blake2.blake2s are static types, shared
//     by all interpreters (registerStaticType), with CPython's names, slots,
//     flags, sizes and docstrings. CPython makes them heap types per
//     module object with PyType_FromModuleAndSpec. They stand for those heap
//     types (see specSlots of TypeObject): Python code sees the __flags__ and
//     the __module__ of heap types, but every _blake2 module object of every
//     interpreter has the same types; SALT_SIZE, PERSON_SIZE, MAX_KEY_SIZE
//     and MAX_DIGEST_SIZE, which blake2_exec adds to their dicts in C, are
//     added once, to the dicts that the interpreters copy
//     (blake2_init_type_dicts). Their Go names are PyBlake2_BLAKE2bType and
//     PyBlake2_BLAKE2sType, the names of CPython's static types before they
//     became heap types.
//   - The module state (Blake2State) holds those static types and the CPU
//     flags. Each module object has one (PyModule_SetState in blake2_exec,
//     where C allocates m_size bytes with the module).
//   - Deallocation, GC traversal and clearing (py_blake2_clear,
//     py_blake2_dealloc, py_blake2_traverse, _blake2_traverse,
//     _blake2_clear, _blake2_free) disappear: Go's collector frees the
//     objects and the HACL* states.

package vm

/*
 * Written in 2013 by Dmitry Chestnykh <dmitry@codingrobots.com>
 * Modified for CPython by Christian Heimes <christian@python.org>
 * Updated to use HACL* by Jonathan Protzenko <jonathan@protzenko.fr>
 * Additional work by Bénédikt Tran <10796600+picnixz@users.noreply.github.com>
 *
 * To the extent possible under law, the author have dedicated all
 * copyright and related and neighboring rights to this software to
 * the public domain worldwide. This software is distributed without
 * any warranty. http://creativecommons.org/publicdomain/zero/1.0/
 */

// QUICK CPU AUTODETECTION
//
// See https://github.com/python/cpython/pull/119316 -- we only enable
// vectorized versions for Intel CPUs, even though HACL*'s "vec128" modules also
// run on ARM NEON. (We could enable them on POWER -- but I don't have access to
// a test machine to see if that speeds anything up.)
//
// Note that configure.ac and the rest of the build are written in such a way
// that if the configure script finds suitable flags to compile HACL's SIMD128
// (resp. SIMD256) files, then Hacl_Hash_Blake2b_Simd128.c (resp. ...) will be
// pulled into the build automatically, and then only the CPU autodetection will
// need to be updated here.

// SIMD256 can't be compiled on macOS ARM64, and performance of SIMD128 isn't
// great; but when compiling a universal2 binary, autoconf will set
// _Py_HACL_CAN_COMPILE_VEC{128,256} because they *can* be compiled on x86_64.
// If we're on macOS ARM64, we however disable these preprocessor symbols.

const (
	// ECX
	blake2_ECX_SSE3   = 1 << 0  // ECX_SSE3
	blake2_ECX_SSSE3  = 1 << 9  // ECX_SSSE3
	blake2_ECX_SSE4_1 = 1 << 19 // ECX_SSE4_1
	blake2_ECX_SSE4_2 = 1 << 20 // ECX_SSE4_2
	blake2_ECX_AVX    = 1 << 28 // ECX_AVX

	// EBX
	blake2_EBX_AVX2 = 1 << 5 // EBX_AVX2

	// EDX
	blake2_EDX_SSE  = 1 << 25 // EDX_SSE
	blake2_EDX_SSE2 = 1 << 26 // EDX_SSE2
	blake2_EDX_CMOV = 1 << 15 // EDX_CMOV
)

// zero-initialized by default

// cpu_flags are the features of the CPU that choose the SIMD versions of
// BLAKE2.
type cpu_flags struct {
	sse, sse2, sse3, sse41, sse42, cmov, avx, avx2 bool
	done                                           bool
}

// detect_cpu_features fills in flags once (orochi: without cpuid, see the
// header).
func detect_cpu_features(flags *cpu_flags) {
	if !flags.done {
		eax1, ebx1, ecx1, edx1 := 0, 0, 0, 0
		eax7, ebx7, ecx7, edx7 := 0, 0, 0, 0
		// orochi: the branches of __x86_64__ with __GNUC__ (__cpuid_count)
		// and of _M_X64 (__cpuidex) are left out (see the header).
		_, _, _, _ = eax1, ebx1, ecx1, edx1
		_, _, _, _ = eax7, ebx7, ecx7, edx7

		flags.avx = (ecx1 & blake2_ECX_AVX) != 0

		flags.avx2 = (ebx7 & blake2_EBX_AVX2) != 0

		flags.sse = (edx1 & blake2_EDX_SSE) != 0
		flags.sse2 = (edx1 & blake2_EDX_SSE2) != 0
		flags.cmov = (edx1 & blake2_EDX_CMOV) != 0

		flags.sse3 = (ecx1 & blake2_ECX_SSE3) != 0
		/* ssse3 = (ecx1 & ECX_SSSE3) != 0; */
		flags.sse41 = (ecx1 & blake2_ECX_SSE4_1) != 0
		flags.sse42 = (ecx1 & blake2_ECX_SSE4_2) != 0

		flags.done = true
	}
}

// orochi: has_simd128 and has_simd256 are left out (see the header).

// HACL* expects HACL_CAN_COMPILE_VEC* macros to be set in order to enable
// the corresponding SIMD instructions so we need to "forward" the values
// we just deduced above.

// MODULE TYPE SLOTS

const blake2mod__doc__ = "_blake2 provides BLAKE2b and BLAKE2s for hashlib\n"

// Blake2State is the state of the _blake2 module (orochi: see the header).
type Blake2State struct {
	blake2b_type *TypeObject
	blake2s_type *TypeObject
	flags        cpu_flags
}

// blake2_get_state returns the state of the module.
func blake2_get_state(module Value) *Blake2State {
	state := asModule(module).mdState // _PyModule_GetState(module)
	return state.(*Blake2State)
}

// orochi: blake2_get_state_from_type is left out (see the header).

// blake2mod_functions are the functions of the _blake2 module: none.
var blake2mod_functions = []PyMethodDef{}

// orochi: _blake2_traverse, _blake2_clear and _blake2_free disappear (see
// the header).

// blake2_ADD_INT is the macro ADD_INT(d, name, value): it sets d[name] to
// the int value. It returns 0, or -1 with an exception set, where the macro
// returns -1 from the function that uses it.
func blake2_ADD_INT(ts *ThreadState, d Value, name string, value int64) int {
	x := PyLong_FromLong(value)
	if x.IsNULL() {
		return -1
	}
	if PyDict_SetItemString(ts, d, name, x) < 0 {
		return -1
	}
	return 0
}

// blake2_ADD_INT_CONST is the macro ADD_INT_CONST(NAME, VALUE) of the
// module m: it adds the int constant NAME. It returns 0, or -1 with an
// exception set, where the macro returns -1 from the function that uses it.
func blake2_ADD_INT_CONST(ts *ThreadState, m Value, NAME string, VALUE int64) int {
	if PyModule_AddIntConstant(ts, m, NAME, VALUE) < 0 {
		return -1
	}
	return 0
}

// blake2_init_type_dicts adds the constants that blake2_exec adds to the
// dicts of the types in C (see the header).
func blake2_init_type_dicts(ts *ThreadState) int {
	for _, c := range []struct {
		t                               *TypeObject
		salt, person, maxKey, maxDigest int64
	}{
		{&PyBlake2_BLAKE2bType, HACL_HASH_BLAKE2B_SALT_BYTES, HACL_HASH_BLAKE2B_PERSONAL_BYTES,
			HACL_HASH_BLAKE2B_KEY_BYTES, HACL_HASH_BLAKE2B_OUT_BYTES},
		{&PyBlake2_BLAKE2sType, HACL_HASH_BLAKE2S_SALT_BYTES, HACL_HASH_BLAKE2S_PERSONAL_BYTES,
			HACL_HASH_BLAKE2S_KEY_BYTES, HACL_HASH_BLAKE2S_OUT_BYTES},
	} {
		d := _PyType_GetDict(ts, c.t).value()
		if blake2_ADD_INT(ts, d, "SALT_SIZE", c.salt) < 0 ||
			blake2_ADD_INT(ts, d, "PERSON_SIZE", c.person) < 0 ||
			blake2_ADD_INT(ts, d, "MAX_KEY_SIZE", c.maxKey) < 0 ||
			blake2_ADD_INT(ts, d, "MAX_DIGEST_SIZE", c.maxDigest) < 0 {
			return -1
		}
	}
	return 0
}

// blake2_exec fills in the _blake2 module. orochi: C makes the heap types
// from their specs; here the types are static (see the header).
func blake2_exec(ts *ThreadState, m Value) int {
	// orochi: the state that C allocates with the module (m_size).
	PyModule_SetState(m, &Blake2State{})
	st := blake2_get_state(m)

	// This is called at module initialization-time, and so appears to be as
	// good a place as any to probe the CPU flags.
	detect_cpu_features(&st.flags)

	if blake2_ADD_INT_CONST(ts, m, "_GIL_MINSIZE", HASHLIB_GIL_MINSIZE) < 0 {
		return -1
	}

	st.blake2b_type = &PyBlake2_BLAKE2bType // PyType_FromModuleAndSpec(m, &blake2b_type_spec, NULL)

	if st.blake2b_type == nil {
		return -1
	}
	/* BLAKE2b */
	if PyModule_AddType(ts, m, st.blake2b_type) < 0 {
		return -1
	}

	// orochi: the tp_dict entries SALT_SIZE, PERSON_SIZE, MAX_KEY_SIZE and
	// MAX_DIGEST_SIZE are in the dict already (blake2_init_type_dicts).

	if blake2_ADD_INT_CONST(ts, m, "BLAKE2B_SALT_SIZE", HACL_HASH_BLAKE2B_SALT_BYTES) < 0 {
		return -1
	}
	if blake2_ADD_INT_CONST(ts, m, "BLAKE2B_PERSON_SIZE", HACL_HASH_BLAKE2B_PERSONAL_BYTES) < 0 {
		return -1
	}
	if blake2_ADD_INT_CONST(ts, m, "BLAKE2B_MAX_KEY_SIZE", HACL_HASH_BLAKE2B_KEY_BYTES) < 0 {
		return -1
	}
	if blake2_ADD_INT_CONST(ts, m, "BLAKE2B_MAX_DIGEST_SIZE", HACL_HASH_BLAKE2B_OUT_BYTES) < 0 {
		return -1
	}

	/* BLAKE2s */
	st.blake2s_type = &PyBlake2_BLAKE2sType // PyType_FromModuleAndSpec(m, &blake2s_type_spec, NULL)

	if nil == st.blake2s_type {
		return -1
	}

	if PyModule_AddType(ts, m, st.blake2s_type) < 0 {
		return -1
	}

	// orochi: the tp_dict entries SALT_SIZE, PERSON_SIZE, MAX_KEY_SIZE and
	// MAX_DIGEST_SIZE are in the dict already (blake2_init_type_dicts).

	if blake2_ADD_INT_CONST(ts, m, "BLAKE2S_SALT_SIZE", HACL_HASH_BLAKE2S_SALT_BYTES) < 0 {
		return -1
	}
	if blake2_ADD_INT_CONST(ts, m, "BLAKE2S_PERSON_SIZE", HACL_HASH_BLAKE2S_PERSONAL_BYTES) < 0 {
		return -1
	}
	if blake2_ADD_INT_CONST(ts, m, "BLAKE2S_MAX_KEY_SIZE", HACL_HASH_BLAKE2S_KEY_BYTES) < 0 {
		return -1
	}
	if blake2_ADD_INT_CONST(ts, m, "BLAKE2S_MAX_DIGEST_SIZE", HACL_HASH_BLAKE2S_OUT_BYTES) < 0 {
		return -1
	}

	return 0
}

// blake2_module is the definition of the _blake2 module.
var blake2_module = PyModuleDef{
	MName:    "_blake2",
	MDoc:     blake2mod__doc__,
	MMethods: blake2mod_functions,
	MExec:    blake2_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__blake2 makes the _blake2 module.
func PyInit__blake2(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &blake2_module)
}

// IMPLEMENTATION OF METHODS

// The HACL* API does not offer an agile API that can deal with either Blake2S
// or Blake2B -- the reason is that the underlying states are optimized (uint32s
// for S, uint64s for B). Therefore, we use a tagged union in this module to
// correctly dispatch. Note that the previous incarnation of this code
// transformed the Blake2b implementation into the Blake2s one using a script,
// so this is an improvement.
//
// The 128 and 256 versions are only available if i) we were able to compile
// them, and ii) if the CPU we run on also happens to have the right instruction
// set.

// blake2_impl is the implementation that a Blake2Object hashes with.
type blake2_impl int

const (
	Blake2s blake2_impl = iota
	Blake2b
	Blake2s_128
	Blake2b_256
)

// is_blake2b reports whether impl is a BLAKE2b.
func is_blake2b(impl blake2_impl) bool {
	return impl == Blake2b || impl == Blake2b_256
}

// is_blake2s reports whether impl is a BLAKE2s.
func is_blake2s(impl blake2_impl) bool {
	return !is_blake2b(impl)
}

// type_to_impl is the implementation that the objects of type hash with.
func type_to_impl(type_ *TypeObject) blake2_impl {
	if type_.TpName == PyBlake2_BLAKE2bType.TpName { // !strcmp(type->tp_name, blake2b_type_spec.name)
		return Blake2b
	} else if type_.TpName == PyBlake2_BLAKE2sType.TpName { // !strcmp(type->tp_name, blake2s_type_spec.name)
		return Blake2s
	} else {
		panic("unreachable") // Py_UNREACHABLE()
	}
}

// Blake2Object is a _blake2.blake2b or _blake2.blake2s object.
type Blake2Object struct {
	Object
	// union (orochi: see the header)
	blake2s_state *Hacl_Hash_Blake2s_state_t
	blake2b_state *Hacl_Hash_Blake2b_state_t
	impl          blake2_impl
	hashlib_mutex // bool use_mutex; PyMutex mutex;
}

// _Blake2Object_CAST is the Blake2Object that op is.
func _Blake2Object_CAST(op Value) *Blake2Object { return cast[Blake2Object](op.O) }

/* --- Modules/clinic/blake2module.c.h ----------------------------------- */

const py_blake2b_new__doc__ = "blake2b(data=b'', *, digest_size=_blake2.blake2b.MAX_DIGEST_SIZE,\n" +
	"        key=b'', salt=b'', person=b'', fanout=1, depth=1, leaf_size=0,\n" +
	"        node_offset=0, node_depth=0, inner_size=0, last_node=False,\n" +
	"        usedforsecurity=True, string=None)\n" +
	"--\n" +
	"\n" +
	"Return a new BLAKE2b hash object."

var py_blake2b_new__parser = _PyArg_Parser{
	keywords: []string{"data", "digest_size", "key", "salt", "person", "fanout", "depth", "leaf_size", "node_offset", "node_depth", "inner_size", "last_node", "usedforsecurity", "string"},
	fname:    "blake2b",
}

// py_blake2b_new is the tp_new of _blake2.blake2b: the parsing of its
// arguments that Argument Clinic generates.
func py_blake2b_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [14]Value
	var fastargs []Value
	nargs := len(args.ObItem) // PyTuple_GET_SIZE(args)
	noptargs := nargs - 0
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	data_obj := NULL
	digest_size := HACL_HASH_BLAKE2B_OUT_BYTES
	key := Py_buffer{Buf: []byte(""), Obj: NULL, Len: 0}
	salt := Py_buffer{Buf: []byte(""), Obj: NULL, Len: 0}
	person := Py_buffer{Buf: []byte(""), Obj: NULL, Len: 0}
	fanout := 1
	depth := 1
	var leaf_size uint64 = 0
	var node_offset uint64 = 0
	node_depth := 0
	inner_size := 0
	last_node := 0
	usedforsecurity := 1
	string := NULL

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &py_blake2b_new__parser,
		0 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[0].IsNULL() {
		data_obj = fastargs[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !fastargs[1].IsNULL() {
		digest_size = PyLong_AsInt(ts, fastargs[1])
		if digest_size == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[2].IsNULL() {
		if PyObject_GetBuffer(ts, fastargs[2], &key, PyBUF_SIMPLE) != 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[3].IsNULL() {
		if PyObject_GetBuffer(ts, fastargs[3], &salt, PyBUF_SIMPLE) != 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[4].IsNULL() {
		if PyObject_GetBuffer(ts, fastargs[4], &person, PyBUF_SIMPLE) != 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[5].IsNULL() {
		fanout = PyLong_AsInt(ts, fastargs[5])
		if fanout == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[6].IsNULL() {
		depth = PyLong_AsInt(ts, fastargs[6])
		if depth == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[7].IsNULL() {
		if _PyLong_UnsignedLong_Converter(ts, fastargs[7], &leaf_size) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[8].IsNULL() {
		if _PyLong_UnsignedLongLong_Converter(ts, fastargs[8], &node_offset) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[9].IsNULL() {
		node_depth = PyLong_AsInt(ts, fastargs[9])
		if node_depth == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[10].IsNULL() {
		inner_size = PyLong_AsInt(ts, fastargs[10])
		if inner_size == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[11].IsNULL() {
		last_node = PyObject_IsTrue(ts, fastargs[11])
		if last_node < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[12].IsNULL() {
		usedforsecurity = PyObject_IsTrue(ts, fastargs[12])
		if usedforsecurity < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	string = fastargs[13]
skip_optional_kwonly:
	return_value = py_blake2b_new_impl(ts, type_, data_obj, digest_size, &key, &salt, &person, fanout, depth, leaf_size, node_offset, node_depth, inner_size, last_node, usedforsecurity, string)

exit:
	/* Cleanup for key */
	if !key.Obj.IsNULL() {
		PyBuffer_Release(ts, &key)
	}
	/* Cleanup for salt */
	if !salt.Obj.IsNULL() {
		PyBuffer_Release(ts, &salt)
	}
	/* Cleanup for person */
	if !person.Obj.IsNULL() {
		PyBuffer_Release(ts, &person)
	}

	return return_value
}

const py_blake2s_new__doc__ = "blake2s(data=b'', *, digest_size=_blake2.blake2s.MAX_DIGEST_SIZE,\n" +
	"        key=b'', salt=b'', person=b'', fanout=1, depth=1, leaf_size=0,\n" +
	"        node_offset=0, node_depth=0, inner_size=0, last_node=False,\n" +
	"        usedforsecurity=True, string=None)\n" +
	"--\n" +
	"\n" +
	"Return a new BLAKE2s hash object."

var py_blake2s_new__parser = _PyArg_Parser{
	keywords: []string{"data", "digest_size", "key", "salt", "person", "fanout", "depth", "leaf_size", "node_offset", "node_depth", "inner_size", "last_node", "usedforsecurity", "string"},
	fname:    "blake2s",
}

// py_blake2s_new is the tp_new of _blake2.blake2s: the parsing of its
// arguments that Argument Clinic generates.
func py_blake2s_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [14]Value
	var fastargs []Value
	nargs := len(args.ObItem) // PyTuple_GET_SIZE(args)
	noptargs := nargs - 0
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	data_obj := NULL
	digest_size := HACL_HASH_BLAKE2S_OUT_BYTES
	key := Py_buffer{Buf: []byte(""), Obj: NULL, Len: 0}
	salt := Py_buffer{Buf: []byte(""), Obj: NULL, Len: 0}
	person := Py_buffer{Buf: []byte(""), Obj: NULL, Len: 0}
	fanout := 1
	depth := 1
	var leaf_size uint64 = 0
	var node_offset uint64 = 0
	node_depth := 0
	inner_size := 0
	last_node := 0
	usedforsecurity := 1
	string := NULL

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &py_blake2s_new__parser,
		0 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[0].IsNULL() {
		data_obj = fastargs[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !fastargs[1].IsNULL() {
		digest_size = PyLong_AsInt(ts, fastargs[1])
		if digest_size == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[2].IsNULL() {
		if PyObject_GetBuffer(ts, fastargs[2], &key, PyBUF_SIMPLE) != 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[3].IsNULL() {
		if PyObject_GetBuffer(ts, fastargs[3], &salt, PyBUF_SIMPLE) != 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[4].IsNULL() {
		if PyObject_GetBuffer(ts, fastargs[4], &person, PyBUF_SIMPLE) != 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[5].IsNULL() {
		fanout = PyLong_AsInt(ts, fastargs[5])
		if fanout == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[6].IsNULL() {
		depth = PyLong_AsInt(ts, fastargs[6])
		if depth == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[7].IsNULL() {
		if _PyLong_UnsignedLong_Converter(ts, fastargs[7], &leaf_size) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[8].IsNULL() {
		if _PyLong_UnsignedLongLong_Converter(ts, fastargs[8], &node_offset) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[9].IsNULL() {
		node_depth = PyLong_AsInt(ts, fastargs[9])
		if node_depth == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[10].IsNULL() {
		inner_size = PyLong_AsInt(ts, fastargs[10])
		if inner_size == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[11].IsNULL() {
		last_node = PyObject_IsTrue(ts, fastargs[11])
		if last_node < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[12].IsNULL() {
		usedforsecurity = PyObject_IsTrue(ts, fastargs[12])
		if usedforsecurity < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	string = fastargs[13]
skip_optional_kwonly:
	return_value = py_blake2s_new_impl(ts, type_, data_obj, digest_size, &key, &salt, &person, fanout, depth, leaf_size, node_offset, node_depth, inner_size, last_node, usedforsecurity, string)

exit:
	/* Cleanup for key */
	if !key.Obj.IsNULL() {
		PyBuffer_Release(ts, &key)
	}
	/* Cleanup for salt */
	if !salt.Obj.IsNULL() {
		PyBuffer_Release(ts, &salt)
	}
	/* Cleanup for person */
	if !person.Obj.IsNULL() {
		PyBuffer_Release(ts, &person)
	}

	return return_value
}

const _blake2_blake2b_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the hash object."

// _blake2_blake2b_copy is the parsing of copy()'s arguments that Argument
// Clinic generates.
func _blake2_blake2b_copy(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if builtinNargs(args, kwnames) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "copy() takes no arguments")
		return NULL
	}
	return _blake2_blake2b_copy_impl(ts, _Blake2Object_CAST(self), cls)
}

const _blake2_blake2b_update__doc__ = "update($self, data, /)\n" +
	"--\n" +
	"\n" +
	"Update this hash object's state with the provided bytes-like object."

// _blake2_blake2b_update is update(data).
func _blake2_blake2b_update(ts *ThreadState, self, data Value) Value {
	return_value := NULL

	return_value = _blake2_blake2b_update_impl(ts, _Blake2Object_CAST(self), data)

	return return_value
}

const _blake2_blake2b_digest__doc__ = "digest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a bytes object."

// _blake2_blake2b_digest is digest().
func _blake2_blake2b_digest(ts *ThreadState, self Value) Value {
	return _blake2_blake2b_digest_impl(ts, _Blake2Object_CAST(self))
}

const _blake2_blake2b_hexdigest__doc__ = "hexdigest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a string of hexadecimal digits."

// _blake2_blake2b_hexdigest is hexdigest().
func _blake2_blake2b_hexdigest(ts *ThreadState, self Value) Value {
	return _blake2_blake2b_hexdigest_impl(ts, _Blake2Object_CAST(self))
}

/* --- Modules/blake2module.c -------------------------------------------- */

/*[clinic input]
module _blake2
class _blake2.blake2b "Blake2Object *" "&PyBlake2_BLAKE2bType"
class _blake2.blake2s "Blake2Object *" "&PyBlake2_BLAKE2sType"
[clinic start generated code]*/

// new_Blake2Object returns a new object of the type, without a hash state.
func new_Blake2Object(type_ *TypeObject) *Blake2Object {
	self := &Blake2Object{Object: Object{ObType: type_}} // PyObject_GC_New(Blake2Object, type)
	if self == nil {
		return nil
	}
	HASHLIB_INIT_MUTEX(&self.hashlib_mutex)

	return self
}

/* HACL* takes a uint32_t for the length of its parameter, but Py_ssize_t can be
 * 64 bits so we loop in <4gig chunks when needed. */

// blake2_HACL_UPDATE_LOOP is the macro HACL_UPDATE_LOOP(UPDATE_FUNC, STATE,
// BUF, LEN): it hashes the first bytes of *BUF while more than UINT32_MAX
// of them are left, advancing *BUF and *LEN past them.
func blake2_HACL_UPDATE_LOOP[S any](UPDATE_FUNC func(*S, []byte, uint32) Hacl_Streaming_Types_error_code, STATE *S, BUF *[]byte, LEN *int) {
	// #if PY_SSIZE_T_MAX > UINT32_MAX
	for uint64(*LEN) > hashlib_UINT32_MAX {
		_ = UPDATE_FUNC(STATE, *BUF, uint32(hashlib_UINT32_MAX))
		*LEN -= int(hashlib_UINT32_MAX)
		*BUF = (*BUF)[hashlib_UINT32_MAX:]
	}
	// #endif
}

/*
 * Note: we explicitly ignore the error code on the basis that it would take
 * more than 1 billion years to overflow the maximum admissible length for
 * blake2b/2s (2^64 - 1).
 */

// blake2_HACL_UPDATE is the macro HACL_UPDATE(UPDATE_FUNC, STATE, BUF,
// LEN): it hashes the LEN bytes of BUF.
func blake2_HACL_UPDATE[S any](UPDATE_FUNC func(*S, []byte, uint32) Hacl_Streaming_Types_error_code, STATE *S, BUF []byte, LEN int) {
	blake2_HACL_UPDATE_LOOP(UPDATE_FUNC, STATE, &BUF, &LEN)
	/* cast to uint32_t is now safe */
	_ = UPDATE_FUNC(STATE, BUF, uint32(LEN))
}

// blake2_update hashes the len bytes of buf (C's update; orochi: see the
// header).
func blake2_update(self *Blake2Object, buf []byte, len int) {
	switch self.impl {
	// blake2b_256_state and blake2s_128_state must be if'd since
	// otherwise this results in an unresolved symbol at link-time.
	case Blake2b:
		blake2_HACL_UPDATE(Hacl_Hash_Blake2b_update, self.blake2b_state, buf, len)
		return
	case Blake2s:
		blake2_HACL_UPDATE(Hacl_Hash_Blake2s_update, self.blake2s_state, buf, len)
		return
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
}

// blake2_cond is the conditional expression
// is_blake2b(impl) ? b : s of C.
func blake2_cond[T any](impl blake2_impl, b, s T) T {
	if is_blake2b(impl) {
		return b
	}
	return s
}

// blake2_cond_size is MAX_OUT_BYTES and its siblings of C, the maximum
// of the algorithm of self.
func blake2_cond_size(self *Blake2Object, b, s int) int {
	return blake2_cond(self.impl, b, s)
}

// py_blake2_validate_params checks the parameters of a new object. It
// returns 0, or -1 with an exception set.
func py_blake2_validate_params(ts *ThreadState, self *Blake2Object, digest_size int,
	key, salt, person *Py_buffer, fanout, depth int, leaf_size uint64,
	node_offset uint64, node_depth, inner_size int) int {
	max_out_bytes := blake2_cond_size(self, HACL_HASH_BLAKE2B_OUT_BYTES, HACL_HASH_BLAKE2S_OUT_BYTES)
	implname := blake2_cond(self.impl, "blake2b", "blake2s")

	/* Validate digest size. */
	if digest_size <= 0 || uint(digest_size) > uint(max_out_bytes) {
		PyErr_Format(ts, PyExc_ValueError,
			"digest_size for %s must be between 1 and %d bytes, got %d",
			implname, max_out_bytes, digest_size)
		return -1
	}

	check_length := func(name string, value int, max int) bool {
		if uint(value) > uint(max) {
			PyErr_Format(ts, PyExc_ValueError,
				"maximum %s length is %zu bytes, got %zd",
				name, max, value)
			return false
		}
		return true
	}
	/* Validate key parameter. */
	if !key.Obj.IsNULL() && key.Len != 0 {
		if !check_length("key", key.Len, blake2_cond_size(self, HACL_HASH_BLAKE2B_KEY_BYTES, HACL_HASH_BLAKE2S_KEY_BYTES)) {
			return -1
		}
	}
	/* Validate salt parameter. */
	if !salt.Obj.IsNULL() && salt.Len != 0 {
		if !check_length("salt", salt.Len, blake2_cond_size(self, HACL_HASH_BLAKE2B_SALT_BYTES, HACL_HASH_BLAKE2S_SALT_BYTES)) {
			return -1
		}
	}
	/* Validate personalization parameter. */
	if !person.Obj.IsNULL() && person.Len != 0 {
		if !check_length("person", person.Len, blake2_cond_size(self, HACL_HASH_BLAKE2B_PERSONAL_BYTES, HACL_HASH_BLAKE2S_PERSONAL_BYTES)) {
			return -1
		}
	}
	check_tree := func(name string, value, min, max int) bool {
		if value < min || uint(value) > uint(max) {
			PyErr_Format(ts, PyExc_ValueError,
				"'%s' must be between %zu and %zu", name, min, max)
			return false
		}
		return true
	}
	/* Validate tree parameters. */
	if !check_tree("fanout", fanout, 0, 255) ||
		!check_tree("depth", depth, 1, 255) ||
		!check_tree("node_depth", node_depth, 0, 255) ||
		!check_tree("inner_size", inner_size, 0, max_out_bytes) {
		return -1
	}
	if leaf_size > 0xFFFFFFFF {
		/* maximum: 2**32 - 1 */
		PyErr_SetString(ts, PyExc_OverflowError, "'leaf_size' is too large")
		return -1
	}
	if is_blake2s(self.impl) && node_offset > 0xFFFFFFFFFFFF {
		/* maximum: 2**48 - 1 */
		PyErr_SetString(ts, PyExc_OverflowError, "'node_offset' is too large")
		return -1
	}
	return 0
}

// py_blake2_new makes a _blake2.blake2b or _blake2.blake2s object
// with the parameters, which hashes data if it is not NULL.
func py_blake2_new(ts *ThreadState, type_ *TypeObject, data Value, digest_size int,
	key, salt, person *Py_buffer, fanout, depth int, leaf_size uint64,
	node_offset uint64, node_depth, inner_size, last_node, usedforsecurity int) Value {
	var self *Blake2Object = nil
	var buf Py_buffer
	// orochi: salt_, personal_ and params are declared here, as Go's goto
	// cannot jump over declarations.
	var salt_ [HACL_HASH_BLAKE2B_SALT_BYTES]byte
	var personal_ [HACL_HASH_BLAKE2B_PERSONAL_BYTES]byte
	var params Hacl_Hash_Blake2b_blake2_params

	self = new_Blake2Object(type_)
	if self == nil {
		goto error
	}

	self.impl = type_to_impl(type_)
	// Ensure that the states are NULL-initialized in case of an error.
	// See: py_blake2_clear() for more details.
	switch self.impl {
	case Blake2b:
		self.blake2b_state = nil
	case Blake2s:
		self.blake2s_state = nil
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
	// Using Blake2b because we statically know that these are greater than the
	// Blake2s sizes -- this avoids a VLA.
	// (orochi: salt_ and personal_, declared above.)

	// Unlike the state types, the parameters share a single (client-friendly)
	// structure.
	if py_blake2_validate_params(ts, self, digest_size, key, salt, person,
		fanout, depth, leaf_size, node_offset, node_depth, inner_size) < 0 {
		goto error
	}

	if !salt.Obj.IsNULL() {
		copy(salt_[:], salt.Buf[:salt.Len])
	}
	if !person.Obj.IsNULL() {
		copy(personal_[:], person.Buf[:person.Len])
	}

	params = Hacl_Hash_Blake2b_blake2_params{
		digest_length: uint8(digest_size),
		key_length:    uint8(key.Len),
		fanout:        uint8(fanout),
		depth:         uint8(depth),
		leaf_length:   uint32(leaf_size),
		node_offset:   node_offset,
		node_depth:    uint8(node_depth),
		inner_length:  uint8(inner_size),
		salt:          salt_[:],
		personal:      personal_[:],
	}

	switch self.impl {
	case Blake2b:
		self.blake2b_state = Hacl_Hash_Blake2b_malloc_with_params_and_key(&params, last_node != 0, key.Buf)
		if self.blake2b_state == nil {
			_ = PyErr_NoMemory(ts)
			goto error
		}
	case Blake2s:
		self.blake2s_state = Hacl_Hash_Blake2s_malloc_with_params_and_key(&params, last_node != 0, key.Buf)
		if self.blake2s_state == nil {
			_ = PyErr_NoMemory(ts)
			goto error
		}
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}

	/* Process initial data if any. */
	if !data.IsNULL() {
		if GET_BUFFER_VIEW_OR_ERROR(ts, data, &buf) < 0 { // GET_BUFFER_VIEW_OR_ERROR(data, &buf, goto error)
			goto error
		}

		if buf.Len >= HASHLIB_GIL_MINSIZE {
			_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
			blake2_update(self, buf.Buf, buf.Len)
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		} else {
			blake2_update(self, buf.Buf, buf.Len)
		}
		PyBuffer_Release(ts, &buf)
	}

	return valueOf(self)
error:
	return NULL
}

/*[clinic input]
@classmethod
_blake2.blake2b.__new__ as py_blake2b_new
    data as data_obj: object(c_default="NULL") = b''
    *
    digest_size: int(c_default="HACL_HASH_BLAKE2B_OUT_BYTES") = _blake2.blake2b.MAX_DIGEST_SIZE
    key: Py_buffer = b''
    salt: Py_buffer = b''
    person: Py_buffer = b''
    fanout: int = 1
    depth: int = 1
    leaf_size: unsigned_long = 0
    node_offset: unsigned_long_long = 0
    node_depth: int = 0
    inner_size: int = 0
    last_node: bool = False
    usedforsecurity: bool = True
    string: object(c_default="NULL") = None

Return a new BLAKE2b hash object.
[clinic start generated code]*/

func py_blake2b_new_impl(ts *ThreadState, type_ *TypeObject, data_obj Value, digest_size int,
	key, salt, person *Py_buffer, fanout, depth int, leaf_size uint64,
	node_offset uint64, node_depth, inner_size, last_node, usedforsecurity int,
	string Value) Value {
	var data Value
	if _Py_hashlib_data_argument(ts, &data, data_obj, string) < 0 {
		return NULL
	}
	return py_blake2_new(ts, type_, data, digest_size, key, salt, person, fanout, depth, leaf_size, node_offset, node_depth, inner_size, last_node, usedforsecurity)
}

/*[clinic input]
@classmethod
_blake2.blake2s.__new__ as py_blake2s_new
    data as data_obj: object(c_default="NULL") = b''
    *
    digest_size: int(c_default="HACL_HASH_BLAKE2S_OUT_BYTES") = _blake2.blake2s.MAX_DIGEST_SIZE
    key: Py_buffer = b''
    salt: Py_buffer = b''
    person: Py_buffer = b''
    fanout: int = 1
    depth: int = 1
    leaf_size: unsigned_long = 0
    node_offset: unsigned_long_long = 0
    node_depth: int = 0
    inner_size: int = 0
    last_node: bool = False
    usedforsecurity: bool = True
    string: object(c_default="NULL") = None

Return a new BLAKE2s hash object.
[clinic start generated code]*/

func py_blake2s_new_impl(ts *ThreadState, type_ *TypeObject, data_obj Value, digest_size int,
	key, salt, person *Py_buffer, fanout, depth int, leaf_size uint64,
	node_offset uint64, node_depth, inner_size, last_node, usedforsecurity int,
	string Value) Value {
	var data Value
	if _Py_hashlib_data_argument(ts, &data, data_obj, string) < 0 {
		return NULL
	}
	return py_blake2_new(ts, type_, data, digest_size, key, salt, person, fanout, depth, leaf_size, node_offset, node_depth, inner_size, last_node, usedforsecurity)
}

// blake2_blake2b_copy_unlocked copies the hash state of self to cpy. It
// returns 0, or -1 with an exception set.
func blake2_blake2b_copy_unlocked(ts *ThreadState, self, cpy *Blake2Object) int {
	// Ensure that the implementation type is consistent with the HACL* state.
	cpy.impl = self.impl

	switch self.impl {
	case Blake2b:
		cpy.blake2b_state = Hacl_Hash_Blake2b_copy(self.blake2b_state)
		if cpy.blake2b_state == nil {
			goto error
		}
	case Blake2s:
		cpy.blake2s_state = Hacl_Hash_Blake2s_copy(self.blake2s_state)
		if cpy.blake2s_state == nil {
			goto error
		}
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
	return 0

error:
	_ = PyErr_NoMemory(ts)
	return -1
}

/*[clinic input]
_blake2.blake2b.copy

    cls: defining_class

Return a copy of the hash object.
[clinic start generated code]*/

func _blake2_blake2b_copy_impl(ts *ThreadState, self *Blake2Object, cls *TypeObject) Value {
	var rc int
	var cpy *Blake2Object

	if cpy = new_Blake2Object(cls); cpy == nil {
		return NULL
	}

	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	rc = blake2_blake2b_copy_unlocked(ts, self, cpy)
	LEAVE_HASHLIB(&self.hashlib_mutex)
	if rc < 0 {
		return NULL
	}
	return valueOf(cpy)
}

/*[clinic input]
_blake2.blake2b.update

    data: object
    /

Update this hash object's state with the provided bytes-like object.
[clinic start generated code]*/

func _blake2_blake2b_update_impl(ts *ThreadState, self *Blake2Object, data Value) Value {
	var buf Py_buffer

	if GET_BUFFER_VIEW_OR_ERROR(ts, data, &buf) < 0 { // GET_BUFFER_VIEW_OR_ERROUT(data, &buf)
		return NULL
	}

	if !self.use_mutex && buf.Len >= HASHLIB_GIL_MINSIZE {
		self.use_mutex = true
	}
	if self.use_mutex {
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		// orochi: no thread state is attached here (C: no current one).
		PyMutex_LockFlags(ts, &self.mutex, _PY_LOCK_DETACHED)
		blake2_update(self, buf.Buf, buf.Len)
		PyMutex_Unlock(&self.mutex)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	} else {
		blake2_update(self, buf.Buf, buf.Len)
	}

	PyBuffer_Release(ts, &buf)

	return Py_None
}

/*[clinic input]
_blake2.blake2b.digest

Return the digest value as a bytes object.
[clinic start generated code]*/

func _blake2_blake2b_digest_impl(ts *ThreadState, self *Blake2Object) Value {
	var digest [HACL_HASH_BLAKE2B_OUT_BYTES]byte

	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	digest_length := uint8(0)
	switch self.impl {
	case Blake2b:
		digest_length = Hacl_Hash_Blake2b_digest(self.blake2b_state, digest[:])
	case Blake2s:
		digest_length = Hacl_Hash_Blake2s_digest(self.blake2s_state, digest[:])
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
	LEAVE_HASHLIB(&self.hashlib_mutex)
	return PyBytes_FromStringAndSize(string(digest[:digest_length]))
}

/*[clinic input]
_blake2.blake2b.hexdigest

Return the digest value as a string of hexadecimal digits.
[clinic start generated code]*/

func _blake2_blake2b_hexdigest_impl(ts *ThreadState, self *Blake2Object) Value {
	var digest [HACL_HASH_BLAKE2B_OUT_BYTES]byte

	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	digest_length := uint8(0)
	switch self.impl {
	case Blake2b:
		digest_length = Hacl_Hash_Blake2b_digest(self.blake2b_state, digest[:])
	case Blake2s:
		digest_length = Hacl_Hash_Blake2s_digest(self.blake2s_state, digest[:])
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
	LEAVE_HASHLIB(&self.hashlib_mutex)
	return _Py_strhex(ts, digest[:digest_length])
}

// py_blake2b_methods are the methods of _blake2.blake2b and
// _blake2.blake2s.
var py_blake2b_methods = []PyMethodDef{
	{MlName: "copy", MlMeth: methMethod(_blake2_blake2b_copy), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _blake2_blake2b_copy__doc__},
	{MlName: "digest", MlMeth: methNoargs(_blake2_blake2b_digest), MlFlags: METH_NOARGS,
		MlDoc: _blake2_blake2b_digest__doc__},
	{MlName: "hexdigest", MlMeth: methNoargs(_blake2_blake2b_hexdigest), MlFlags: METH_NOARGS,
		MlDoc: _blake2_blake2b_hexdigest__doc__},
	{MlName: "update", MlMeth: methO(_blake2_blake2b_update), MlFlags: METH_O,
		MlDoc: _blake2_blake2b_update__doc__},
}

// py_blake2b_get_name is the getter of name.
func py_blake2b_get_name(ts *ThreadState, op Value, closure any) Value {
	self := _Blake2Object_CAST(op)
	return PyUnicode_FromString(blake2_cond(self.impl, "blake2b", "blake2s"))
}

// py_blake2b_get_block_size is the getter of block_size.
func py_blake2b_get_block_size(ts *ThreadState, op Value, closure any) Value {
	self := _Blake2Object_CAST(op)
	return PyLong_FromLong(blake2_cond[int64](self.impl, HACL_HASH_BLAKE2B_BLOCK_BYTES, HACL_HASH_BLAKE2S_BLOCK_BYTES))
}

// py_blake2b_get_digest_size is the getter of digest_size.
func py_blake2b_get_digest_size(ts *ThreadState, op Value, closure any) Value {
	self := _Blake2Object_CAST(op)
	switch self.impl {
	case Blake2b:
		return PyLong_FromLong(int64(Hacl_Hash_Blake2b_info(self.blake2b_state).digest_length))
	case Blake2s:
		return PyLong_FromLong(int64(Hacl_Hash_Blake2s_info(self.blake2s_state).digest_length))
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
}

// py_blake2b_getsetters are the getters of _blake2.blake2b and
// _blake2.blake2s.
var py_blake2b_getsetters = []PyGetSetDef{
	{Name: "name", Get: py_blake2b_get_name},
	{Name: "block_size", Get: py_blake2b_get_block_size},
	{Name: "digest_size", Get: py_blake2b_get_digest_size},
}

// orochi: py_blake2_clear, py_blake2_dealloc and py_blake2_traverse
// disappear (see the header).

// PyBlake2_BLAKE2bType and PyBlake2_BLAKE2sType are _blake2.blake2b and
// _blake2.blake2s (CPython's blake2b_type_slots and blake2b_type_spec,
// blake2s_type_slots and blake2s_type_spec; orochi: static types, see the
// header).
var (
	PyBlake2_BLAKE2bType TypeObject
	PyBlake2_BLAKE2sType TypeObject
)

func init() {
	// blake2b_type_spec, with blake2b_type_slots.
	PyBlake2_BLAKE2bType = TypeObject{
		TpName:      "_blake2.blake2b",
		specSlots:   true,
		TpBasicsize: 40, // sizeof(Blake2Object)
		TpDoc:       py_blake2b_new__doc__,
		TpMethods:   py_blake2b_methods,
		TpGetset:    py_blake2b_getsetters,
		TpNew:       py_blake2b_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE |
			Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[Blake2Object](0),
	}

	// blake2s_type_spec, with blake2s_type_slots.
	PyBlake2_BLAKE2sType = TypeObject{
		TpName:      "_blake2.blake2s",
		specSlots:   true,
		TpBasicsize: 40, // sizeof(Blake2Object)
		TpDoc:       py_blake2s_new__doc__,
		TpMethods:   py_blake2b_methods,
		TpGetset:    py_blake2b_getsetters,
		// only the constructor differs, so that it can receive a clinic-generated
		// default digest length suitable for blake2s
		TpNew: py_blake2s_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE |
			Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[Blake2Object](0),
	}

	registerStaticType(&PyBlake2_BLAKE2bType)
	registerStaticType(&PyBlake2_BLAKE2sType)
	registerStaticTypeInit(blake2_init_type_dicts)

	PyImport_AppendInittab("_blake2", PyInit__blake2)
}
