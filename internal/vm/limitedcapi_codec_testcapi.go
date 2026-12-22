//go:build testcapi

// Translates Modules/_testlimitedcapi/codec.c of CPython 3.15.3.

package vm

func testlimitedcapi_codec_namereplace_errors(ts *ThreadState, module, exc Value) Value {
	return PyCodec_NameReplaceErrors(ts, exc)
}

var testlimitedcapi_codec_methods = []PyMethodDef{
	{MlName: "codec_namereplace_errors", MlMeth: methO(testlimitedcapi_codec_namereplace_errors), MlFlags: METH_O},
}

func init() { testlimitedcapi_module.add(testlimitedcapi_codec_methods, nil) }
