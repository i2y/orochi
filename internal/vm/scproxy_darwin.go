//go:build darwin

// The _scproxy module (Modules/_scproxy.c of CPython 3.15.3), macOS's
// SystemConfiguration proxy lookup for urllib. The framework functions
// are called through the trampolines of scproxy_darwin.s as
// posixmodule_darwin.go calls libSystem; the kSCPropNetProxies* constants
// are the framework's exported variables, which the assembly reads as
// cmd/link/testdata/dynimportvar reads mach_task_self_.
//
// orochi: a CFTypeRef is a uintptr, never an unsafe.Pointer (go vet's
// unsafeptr); only the memory copied out of a CFString becomes Go memory.
// PyMem_Malloc cannot fail in Go, so cfstring_to_pystring has no
// MemoryError path.

package vm

import "unsafe"

// CFStringEncoding and CFNumberType constants of CoreFoundation.
const (
	kCFStringEncodingUTF8 = 0x08000100
	kCFNumberSInt32Type   = 3
)

// The CoreFoundation functions called through trampolines
// (scproxy_darwin.s).

var scproxy_CFRelease_trampoline_addr uintptr

//go:cgo_import_dynamic scproxy_cf_CFRelease CFRelease "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var scproxy_CFNumberGetValue_trampoline_addr uintptr

//go:cgo_import_dynamic scproxy_cf_CFNumberGetValue CFNumberGetValue "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var scproxy_CFStringGetCStringPtr_trampoline_addr uintptr

//go:cgo_import_dynamic scproxy_cf_CFStringGetCStringPtr CFStringGetCStringPtr "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var scproxy_CFStringGetLength_trampoline_addr uintptr

//go:cgo_import_dynamic scproxy_cf_CFStringGetLength CFStringGetLength "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var scproxy_CFStringGetCString_trampoline_addr uintptr

//go:cgo_import_dynamic scproxy_cf_CFStringGetCString CFStringGetCString "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var scproxy_CFArrayGetCount_trampoline_addr uintptr

//go:cgo_import_dynamic scproxy_cf_CFArrayGetCount CFArrayGetCount "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var scproxy_CFArrayGetValueAtIndex_trampoline_addr uintptr

//go:cgo_import_dynamic scproxy_cf_CFArrayGetValueAtIndex CFArrayGetValueAtIndex "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var scproxy_CFDictionaryGetValue_trampoline_addr uintptr

//go:cgo_import_dynamic scproxy_cf_CFDictionaryGetValue CFDictionaryGetValue "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var scproxy_SCDynamicStoreCopyProxies_trampoline_addr uintptr

//go:cgo_import_dynamic scproxy_sc_SCDynamicStoreCopyProxies SCDynamicStoreCopyProxies "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"

// The SystemConfiguration data constants. cgo_import_dynamic imports the
// variables; the functions of scproxy_darwin_arm64.s and
// scproxy_darwin_amd64.s read them and return the CFStringRef values.

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesExcludeSimpleHostnames kSCPropNetProxiesExcludeSimpleHostnames "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesExcludeSimpleHostnames() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesExceptionsList kSCPropNetProxiesExceptionsList "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesExceptionsList() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesHTTPEnable kSCPropNetProxiesHTTPEnable "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesHTTPEnable() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesHTTPProxy kSCPropNetProxiesHTTPProxy "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesHTTPProxy() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesHTTPPort kSCPropNetProxiesHTTPPort "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesHTTPPort() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesHTTPSEnable kSCPropNetProxiesHTTPSEnable "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesHTTPSEnable() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesHTTPSProxy kSCPropNetProxiesHTTPSProxy "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesHTTPSProxy() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesHTTPSPort kSCPropNetProxiesHTTPSPort "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesHTTPSPort() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesFTPEnable kSCPropNetProxiesFTPEnable "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesFTPEnable() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesFTPProxy kSCPropNetProxiesFTPProxy "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesFTPProxy() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesFTPPort kSCPropNetProxiesFTPPort "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesFTPPort() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesGopherEnable kSCPropNetProxiesGopherEnable "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesGopherEnable() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesGopherProxy kSCPropNetProxiesGopherProxy "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesGopherProxy() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesGopherPort kSCPropNetProxiesGopherPort "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesGopherPort() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesSOCKSEnable kSCPropNetProxiesSOCKSEnable "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesSOCKSEnable() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesSOCKSProxy kSCPropNetProxiesSOCKSProxy "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesSOCKSProxy() uintptr

//go:cgo_import_dynamic scproxy_sc_kSCPropNetProxiesSOCKSPort kSCPropNetProxiesSOCKSPort "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
func scproxy_kSCPropNetProxiesSOCKSPort() uintptr

func cfRelease(cf uintptr) {
	if cf != 0 {
		posix_syscall(scproxy_CFRelease_trampoline_addr, cf, 0, 0)
	}
}

func cfNumberGetValue(num uintptr, theType int, valuePtr unsafe.Pointer) {
	posix_syscall(scproxy_CFNumberGetValue_trampoline_addr, num, uintptr(theType), uintptr(valuePtr))
}

func cfStringGetCStringPtr(ref uintptr, encoding uint32) uintptr {
	r1, _, _ := posix_syscallPtr(scproxy_CFStringGetCStringPtr_trampoline_addr, ref, uintptr(encoding), 0)
	return r1
}

func cfStringGetLength(ref uintptr) int {
	r1, _, _ := posix_syscall(scproxy_CFStringGetLength_trampoline_addr, ref, 0, 0)
	return int(r1)
}

func cfStringGetCString(ref uintptr, buffer unsafe.Pointer, bufferSize int, encoding uint32) bool {
	r1, _, _ := posix_syscall6(scproxy_CFStringGetCString_trampoline_addr, ref, uintptr(buffer), uintptr(bufferSize), uintptr(encoding), 0, 0)
	return r1 != 0
}

func cfArrayGetCount(array uintptr) int {
	r1, _, _ := posix_syscall(scproxy_CFArrayGetCount_trampoline_addr, array, 0, 0)
	return int(r1)
}

func cfArrayGetValueAtIndex(array uintptr, index int) uintptr {
	r1, _, _ := posix_syscallPtr(scproxy_CFArrayGetValueAtIndex_trampoline_addr, array, uintptr(index), 0)
	return r1
}

func cfDictionaryGetValue(dict, key uintptr) uintptr {
	r1, _, _ := posix_syscallPtr(scproxy_CFDictionaryGetValue_trampoline_addr, dict, key, 0)
	return r1
}

func scDynamicStoreCopyProxies(store uintptr) uintptr {
	r1, _, _ := posix_syscallPtr(scproxy_SCDynamicStoreCopyProxies_trampoline_addr, store, 0, 0)
	return r1
}

// scproxy_cstring copies the C string at ptr. orochi: it is read through
// libc strlen and memcpy with socketmodule_darwin.go's trampolines; a
// pointer into CoreFoundation never becomes an unsafe.Pointer.
func scproxy_cstring(ptr uintptr) string {
	return socket_cstring(ptr)
}

// cfnum_to_int32 is _scproxy.c's cfnum_to_int32.
func cfnum_to_int32(num uintptr) int32 {
	var result int32
	cfNumberGetValue(num, kCFNumberSInt32Type, unsafe.Pointer(&result))
	return result
}

// cfstring_to_pystring is _scproxy.c's cfstring_to_pystring.
func cfstring_to_pystring(ts *ThreadState, ref uintptr) Value {
	if s := cfStringGetCStringPtr(ref, kCFStringEncodingUTF8); s != 0 {
		return PyUnicode_DecodeUTF8(ts, scproxy_cstring(s), cstring{})
	}

	length := cfStringGetLength(ref)
	size := length * 4
	if size == 0 {
		// C's PyMem_Malloc(0) and CFStringGetCString(..., 0) cannot make
		// even the empty string's NUL, so this is C's failure path.
		return NULL
	}
	buf := make([]byte, size)
	if !cfStringGetCString(ref, unsafe.Pointer(&buf[0]), size, kCFStringEncodingUTF8) {
		return NULL
	}
	return PyUnicode_DecodeUTF8(ts, cstringAt(buf), cstring{})
}

// get_proxy_settings is _scproxy.c's get_proxy_settings.
func get_proxy_settings(ts *ThreadState, module Value) Value {
	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	proxyDict := scDynamicStoreCopyProxies(0)
	PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

	if proxyDict == 0 {
		return Py_None
	}

	result := PyDict_New()

	var v Value
	if aNum := cfDictionaryGetValue(proxyDict, scproxy_kSCPropNetProxiesExcludeSimpleHostnames()); aNum == 0 {
		v = PyBool_FromLong(false)
	} else {
		v = PyBool_FromLong(cfnum_to_int32(aNum) != 0)
	}

	if PyDict_SetItemString(ts, result, "exclude_simple", v) == -1 {
		goto error
	}

	if anArray := cfDictionaryGetValue(proxyDict, scproxy_kSCPropNetProxiesExceptionsList()); anArray != 0 {
		length := cfArrayGetCount(anArray)
		tuple := PyTuple_New(length)
		v = tuple.value()
		if PyDict_SetItemString(ts, result, "exceptions", v) == -1 {
			goto error
		}

		for i := 0; i < length; i++ {
			aString := cfArrayGetValueAtIndex(anArray, i)
			if aString == 0 {
				tuple.ObItem[i] = Py_None // PyTuple_SetItem(v, i, Py_NewRef(Py_None))
			} else {
				t := cfstring_to_pystring(ts, aString)
				if t.IsNULL() {
					if PyErr_Occurred(ts) != nil {
						goto error
					}
					tuple.ObItem[i] = Py_None
				} else {
					tuple.ObItem[i] = t
				}
			}
		}
	}

	cfRelease(proxyDict)
	return result

error:
	cfRelease(proxyDict)
	return NULL
}

// set_proxy is _scproxy.c's set_proxy.
func set_proxy(ts *ThreadState, proxies Value, proto string, proxyDict uintptr,
	enabledKey, hostKey, portKey uintptr) int {

	aNum := cfDictionaryGetValue(proxyDict, enabledKey)
	if aNum != 0 && cfnum_to_int32(aNum) != 0 {
		hostString := cfDictionaryGetValue(proxyDict, hostKey)
		aNum = cfDictionaryGetValue(proxyDict, portKey)

		if hostString != 0 {
			h := cfstring_to_pystring(ts, hostString)
			if !h.IsNULL() {
				var v Value
				if aNum != 0 {
					port := cfnum_to_int32(aNum)
					v = PyUnicode_FromFormat(ts, "http://%U:%ld", h, int64(port))
				} else {
					v = PyUnicode_FromFormat(ts, "http://%U", h)
				}
				if v.IsNULL() {
					return -1
				}
				return PyDict_SetItemString(ts, proxies, proto, v)
			}
			if PyErr_Occurred(ts) != nil {
				return -1
			}
		}
	}
	return 0
}

// get_proxies is _scproxy.c's get_proxies.
func get_proxies(ts *ThreadState, module Value) Value {
	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	proxyDict := scDynamicStoreCopyProxies(0)
	PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

	if proxyDict == 0 {
		return PyDict_New()
	}

	result := PyDict_New()

	if set_proxy(ts, result, "http", proxyDict,
		scproxy_kSCPropNetProxiesHTTPEnable(),
		scproxy_kSCPropNetProxiesHTTPProxy(),
		scproxy_kSCPropNetProxiesHTTPPort()) == -1 {
		goto error
	}
	if set_proxy(ts, result, "https", proxyDict,
		scproxy_kSCPropNetProxiesHTTPSEnable(),
		scproxy_kSCPropNetProxiesHTTPSProxy(),
		scproxy_kSCPropNetProxiesHTTPSPort()) == -1 {
		goto error
	}
	if set_proxy(ts, result, "ftp", proxyDict,
		scproxy_kSCPropNetProxiesFTPEnable(),
		scproxy_kSCPropNetProxiesFTPProxy(),
		scproxy_kSCPropNetProxiesFTPPort()) == -1 {
		goto error
	}
	if set_proxy(ts, result, "gopher", proxyDict,
		scproxy_kSCPropNetProxiesGopherEnable(),
		scproxy_kSCPropNetProxiesGopherProxy(),
		scproxy_kSCPropNetProxiesGopherPort()) == -1 {
		goto error
	}
	if set_proxy(ts, result, "socks", proxyDict,
		scproxy_kSCPropNetProxiesSOCKSEnable(),
		scproxy_kSCPropNetProxiesSOCKSProxy(),
		scproxy_kSCPropNetProxiesSOCKSPort()) == -1 {
		goto error
	}

	cfRelease(proxyDict)
	return result

error:
	cfRelease(proxyDict)
	return NULL
}

var scproxy_methods = []PyMethodDef{
	{MlName: "_get_proxy_settings", MlMeth: methNoargs(get_proxy_settings), MlFlags: METH_NOARGS},
	{MlName: "_get_proxies", MlMeth: methNoargs(get_proxies), MlFlags: METH_NOARGS},
}

// _scproxy_module is the definition of the _scproxy module.
var _scproxy_module = PyModuleDef{
	MName:    "_scproxy",
	MMethods: scproxy_methods,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__scproxy makes the _scproxy module.
func PyInit__scproxy(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_scproxy_module)
}

func init() {
	PyImport_AppendInittab("_scproxy", PyInit__scproxy)
}
