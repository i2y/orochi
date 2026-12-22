//go:build testcapi

// Modules/_testcapi/code.c of CPython 3.15.3 has one function,
// test_code_extra, which tests the extra data that a debugger or a JIT
// compiler keeps with a code object (PyUnstable_Eval_RequestCodeExtraIndex,
// PyUnstable_Code_GetExtra, PyUnstable_Code_SetExtra).
//
// orochi: a code object has no extra data (co_extra): it is left out.

package vm
