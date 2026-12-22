//go:build testcapi

// Translates Modules/_testcapi/mem.c of CPython 3.15.3: its constants.
//
// orochi: Go allocates the memory, so the functions, which test C's
// allocators, are left out: those of the hooks of an allocator
// (test_pymem_setallocators, test_pymem_setrawallocators,
// test_pyobject_setallocators, set_nomemory, remove_mem_hooks,
// call_with_nomemory), the debug hooks (pymem_api_misuse,
// pymem_buffer_overflow, pymem_malloc_without_gil,
// pyobject_malloc_without_gil), the allocators themselves (test_pymem_alloc0,
// test_pyobject_new), tracemalloc's hooks (tracemalloc_track,
// tracemalloc_untrack, tracemalloc_track_race) and the reference tracer
// (test_bytes_resize_tracer). WITH_PYMALLOC and WITH_MIMALLOC are False.
//
// Modules/_testcapi/pyatomic.c, which tests C's atomic operations
// (pyatomic.h), has no Go file: test_atomic_add_*,
// test_atomic_compare_exchange_*, test_atomic_exchange_*,
// test_atomic_load_store_*, test_atomic_and_or_*, test_atomic_fences,
// test_atomic_release_acquire and test_atomic_load_store_int_release_acquire
// are left out.

package vm

func testcapi_init_mem(ts *ThreadState, mod Value) int {
	if PyModule_AddObjectRef(ts, mod, "WITH_PYMALLOC", Py_False) < 0 {
		return -1
	}
	return PyModule_AddObjectRef(ts, mod, "WITH_MIMALLOC", Py_False)
}

func init() {
	testcapi_module.add(nil, testcapi_init_mem)
}
