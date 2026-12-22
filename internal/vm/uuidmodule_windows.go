// The windows part of uuidmodule.go: rpcrt4's UuidCreateSequential, and the
// configuration of _uuidmodule.c on Windows.

package vm

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const uuid_has_generate_time_safe = 0

// The values of RPC_STATUS (<rpcnterr.h>) that UuidCreateSequential returns
// with a UUID.
const (
	RPC_S_OK              = 0
	RPC_S_UUID_NO_ADDRESS = 1739
	RPC_S_UUID_LOCAL_ONLY = 1824
)

var procUuidCreateSequential = windows.NewLazySystemDLL("rpcrt4.dll").NewProc("UuidCreateSequential")

// UuidCreateSequential returns a sequential UUID and its RPC_STATUS.
func UuidCreateSequential() (uuid [16]byte, res uint32) {
	r, _, _ := procUuidCreateSequential.Call(uintptr(unsafe.Pointer(&uuid)))
	return uuid, uint32(r)
}

func uuid_has_stable_node() int64 {
	if _, res := UuidCreateSequential(); res == RPC_S_OK {
		return 1
	}
	return 0
}

func py_UuidCreate(ts *ThreadState, _ Value) Value {
	_save := PyEval_SaveThread(ts)
	uuid, res := UuidCreateSequential()
	PyEval_RestoreThread(_save)

	switch res {
	case RPC_S_OK, RPC_S_UUID_LOCAL_ONLY, RPC_S_UUID_NO_ADDRESS:
		/*
			All success codes, but the latter two indicate that the UUID is random
			rather than based on the MAC address. If the OS can't figure this out,
			neither can we, so we'll take it anyway.
		*/
		return PyBytes_FromString(string(uuid[:]))
	}
	// orochi: PyErr_SetFromWindowsErr, without the winerror attribute.
	PyErr_SetString(ts, PyExc_OSError, syscall.Errno(res).Error())
	return NULL
}

var uuid_methods = []PyMethodDef{
	{MlName: "UuidCreate", MlMeth: methNoargs(py_UuidCreate), MlFlags: METH_NOARGS},
}
