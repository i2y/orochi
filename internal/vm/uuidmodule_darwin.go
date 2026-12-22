// The darwin part of uuidmodule.go: libSystem's uuid_generate_time, called
// through the trampoline of uuidmodule_darwin.s, and the configuration of
// _uuidmodule.c on macOS, which has no uuid_generate_time_safe.

package vm

import (
	"runtime"
	"time"
	"unsafe"
)

const uuid_has_generate_time_safe = 0

func uuid_has_stable_node() int64 { return 0 }

var uuid_generate_time_trampoline_addr uintptr

//go:cgo_import_dynamic uuid_libc_uuid_generate_time uuid_generate_time "/usr/lib/libSystem.B.dylib"

func py_uuid_generate_time_safe(ts *ThreadState, _ Value) Value {
	var uuid [16]byte
	if ts.interp.sandbox != nil {
		uuid = ts.interp.runtime.uuid.generate_time(time.Now(), uuid_random_node)
	} else {
		posix_syscall(uuid_generate_time_trampoline_addr, uintptr(unsafe.Pointer(&uuid)), 0, 0)
		runtime.KeepAlive(&uuid)
	}
	return PyTuple_Pack(PyBytes_FromString(string(uuid[:])), Py_None)
}

var uuid_methods = []PyMethodDef{
	{MlName: "generate_time_safe", MlMeth: methNoargs(py_uuid_generate_time_safe), MlFlags: METH_NOARGS},
}
