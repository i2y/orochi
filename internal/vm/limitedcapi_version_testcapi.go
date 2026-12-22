//go:build testcapi

// Translates Modules/_testlimitedcapi/version.c of CPython 3.15.3.
//
// orochi: Py_PACK_FULL_VERSION and Py_PACK_VERSION, which nothing else here uses,
// are translated here. C compares their macros with their functions; there is
// one of each here.

package vm

func Py_PACK_FULL_VERSION(x, y, z, level, serial int) uint32 {
	return uint32(x&0xff)<<24 |
		uint32(y&0xff)<<16 |
		uint32(z&0xff)<<8 |
		uint32(level&0xf)<<4 |
		uint32(serial&0xf)<<0
}

func Py_PACK_VERSION(x, y int) uint32 { return Py_PACK_FULL_VERSION(x, y, 0, 0, 0) }

func testlimitedcapi_pack_full_version(ts *ThreadState, module Value, args *TupleObject) Value {
	var major, minor, micro, level, serial int
	if !PyArg_ParseTuple(ts, args, "iiiii:pack_full_version", &major, &minor, &micro, &level, &serial) {
		return NULL
	}
	return PyLong_FromUnsignedLong(uint64(Py_PACK_FULL_VERSION(major, minor, micro, level, serial)))
}

func testlimitedcapi_pack_version(ts *ThreadState, module Value, args *TupleObject) Value {
	var major, minor int
	if !PyArg_ParseTuple(ts, args, "ii:pack_version", &major, &minor) {
		return NULL
	}
	return PyLong_FromUnsignedLong(uint64(Py_PACK_VERSION(major, minor)))
}

var testlimitedcapi_version_methods = []PyMethodDef{
	{MlName: "pack_full_version", MlMeth: methVarargs(testlimitedcapi_pack_full_version), MlFlags: METH_VARARGS},
	{MlName: "pack_version", MlMeth: methVarargs(testlimitedcapi_pack_version), MlFlags: METH_VARARGS},
}

func init() { testlimitedcapi_module.add(testlimitedcapi_version_methods, nil) }
