//go:build darwin

// The _scproxy module (Modules/_scproxy.c of CPython 3.15.3), macOS's
// SystemConfiguration proxy lookup for urllib. The kSCPropNetProxies*
// constants are variables that the framework exports.
//
// orochi: the frameworks are loaded at the first look-up (scproxyFrameworks),
// not with the program. A linker would have to know them: the C compiler links
// a program that uses cgo, and Go tells it the frameworks that its standard
// library uses, but not SystemConfiguration, and CoreFoundation only when the
// program has crypto/x509.
//
// orochi: a CFTypeRef is a uintptr, never an unsafe.Pointer (go vet's
// unsafeptr); only the memory copied out of a CFString becomes Go memory.
// PyMem_Malloc cannot fail in Go, so cfstring_to_pystring has no
// MemoryError path.

package vm

import (
	"sync"
	"unsafe"
)

// CFStringEncoding and CFNumberType constants of CoreFoundation, and the flag of
// <dlfcn.h> that binds a function when it is first called.
const (
	kCFStringEncodingUTF8 = 0x08000100
	kCFNumberSInt32Type   = 3
	rtldLazy              = 0x1
)

// The frameworks. macOS has no files there, but dyld knows the paths.
const (
	scproxyCoreFoundation      = "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"
	scproxySystemConfiguration = "/System/Library/Frameworks/SystemConfiguration.framework/Versions/A/SystemConfiguration"
)

// The functions of libSystem that load a library (scproxy_darwin.s).

var scproxy_dlopen_trampoline_addr uintptr

//go:cgo_import_dynamic scproxy_libc_dlopen dlopen "/usr/lib/libSystem.B.dylib"

var scproxy_dlsym_trampoline_addr uintptr

//go:cgo_import_dynamic scproxy_libc_dlsym dlsym "/usr/lib/libSystem.B.dylib"

// scproxyLib has the addresses of the functions that the module calls, and the
// constants.
type scproxyLib struct {
	cfRelease, cfNumberGetValue, cfStringGetCStringPtr, cfStringGetLength,
	cfStringGetCString, cfArrayGetCount, cfArrayGetValueAtIndex,
	cfDictionaryGetValue, scDynamicStoreCopyProxies uintptr

	excludeSimpleHostnames, exceptionsList uintptr
	http, https, ftp, gopher, socks        scproxyKeys
}

// scproxyKeys are the constants for one kind of proxy.
type scproxyKeys struct {
	enable, proxy, port uintptr
}

// scproxyFrameworks loads the frameworks at its first call, and returns nil if
// they lack anything. The loading can read files: call it without the GIL.
var scproxyFrameworks = sync.OnceValue(func() *scproxyLib {
	return scproxyLoad(scproxyCoreFoundation, scproxySystemConfiguration)
})

func scproxyLoad(coreFoundation, systemConfiguration string) *scproxyLib {
	cf, sc := scproxy_dlopen(coreFoundation), scproxy_dlopen(systemConfiguration)
	if cf == 0 || sc == 0 {
		return nil
	}
	l := new(scproxyLib)
	for _, f := range []struct {
		library uintptr
		name    string
		addr    *uintptr
	}{
		{cf, "CFRelease", &l.cfRelease},
		{cf, "CFNumberGetValue", &l.cfNumberGetValue},
		{cf, "CFStringGetCStringPtr", &l.cfStringGetCStringPtr},
		{cf, "CFStringGetLength", &l.cfStringGetLength},
		{cf, "CFStringGetCString", &l.cfStringGetCString},
		{cf, "CFArrayGetCount", &l.cfArrayGetCount},
		{cf, "CFArrayGetValueAtIndex", &l.cfArrayGetValueAtIndex},
		{cf, "CFDictionaryGetValue", &l.cfDictionaryGetValue},
		{sc, "SCDynamicStoreCopyProxies", &l.scDynamicStoreCopyProxies},
	} {
		if *f.addr = scproxy_dlsym(f.library, f.name); *f.addr == 0 {
			return nil
		}
	}
	for _, c := range []struct {
		name  string
		value *uintptr
	}{
		{"kSCPropNetProxiesExcludeSimpleHostnames", &l.excludeSimpleHostnames},
		{"kSCPropNetProxiesExceptionsList", &l.exceptionsList},
		{"kSCPropNetProxiesHTTPEnable", &l.http.enable},
		{"kSCPropNetProxiesHTTPProxy", &l.http.proxy},
		{"kSCPropNetProxiesHTTPPort", &l.http.port},
		{"kSCPropNetProxiesHTTPSEnable", &l.https.enable},
		{"kSCPropNetProxiesHTTPSProxy", &l.https.proxy},
		{"kSCPropNetProxiesHTTPSPort", &l.https.port},
		{"kSCPropNetProxiesFTPEnable", &l.ftp.enable},
		{"kSCPropNetProxiesFTPProxy", &l.ftp.proxy},
		{"kSCPropNetProxiesFTPPort", &l.ftp.port},
		{"kSCPropNetProxiesGopherEnable", &l.gopher.enable},
		{"kSCPropNetProxiesGopherProxy", &l.gopher.proxy},
		{"kSCPropNetProxiesGopherPort", &l.gopher.port},
		{"kSCPropNetProxiesSOCKSEnable", &l.socks.enable},
		{"kSCPropNetProxiesSOCKSProxy", &l.socks.proxy},
		{"kSCPropNetProxiesSOCKSPort", &l.socks.port},
	} {
		// The variable has the CFStringRef.
		addr := scproxy_dlsym(sc, c.name)
		if addr == 0 {
			return nil
		}
		socket_memcpy(unsafe.Pointer(c.value), addr, unsafe.Sizeof(*c.value))
		if *c.value == 0 {
			return nil
		}
	}
	return l
}

// scproxy_dlopen returns a handle of the library at path, or 0.
func scproxy_dlopen(path string) uintptr {
	cpath := append([]byte(path), 0)
	r1, _, _ := posix_syscallPtr(scproxy_dlopen_trampoline_addr, uintptr(unsafe.Pointer(&cpath[0])), rtldLazy, 0)
	return r1
}

// scproxy_dlsym returns the address of name in library, or 0.
func scproxy_dlsym(library uintptr, name string) uintptr {
	cname := append([]byte(name), 0)
	r1, _, _ := posix_syscallPtr(scproxy_dlsym_trampoline_addr, library, uintptr(unsafe.Pointer(&cname[0])), 0)
	return r1
}

func (l *scproxyLib) release(cf uintptr) {
	if cf != 0 {
		posix_syscall(l.cfRelease, cf, 0, 0)
	}
}

func (l *scproxyLib) numberGetValue(num uintptr, theType int, valuePtr unsafe.Pointer) {
	posix_syscall(l.cfNumberGetValue, num, uintptr(theType), uintptr(valuePtr))
}

func (l *scproxyLib) stringGetCStringPtr(ref uintptr, encoding uint32) uintptr {
	r1, _, _ := posix_syscallPtr(l.cfStringGetCStringPtr, ref, uintptr(encoding), 0)
	return r1
}

func (l *scproxyLib) stringGetLength(ref uintptr) int {
	r1, _, _ := posix_syscall(l.cfStringGetLength, ref, 0, 0)
	return int(r1)
}

func (l *scproxyLib) stringGetCString(ref uintptr, buffer unsafe.Pointer, bufferSize int, encoding uint32) bool {
	r1, _, _ := posix_syscall6(l.cfStringGetCString, ref, uintptr(buffer), uintptr(bufferSize), uintptr(encoding), 0, 0)
	return r1 != 0
}

func (l *scproxyLib) arrayGetCount(array uintptr) int {
	r1, _, _ := posix_syscall(l.cfArrayGetCount, array, 0, 0)
	return int(r1)
}

func (l *scproxyLib) arrayGetValueAtIndex(array uintptr, index int) uintptr {
	r1, _, _ := posix_syscallPtr(l.cfArrayGetValueAtIndex, array, uintptr(index), 0)
	return r1
}

func (l *scproxyLib) dictionaryGetValue(dict, key uintptr) uintptr {
	r1, _, _ := posix_syscallPtr(l.cfDictionaryGetValue, dict, key, 0)
	return r1
}

// scproxyCopyProxies is SCDynamicStoreCopyProxies(NULL) without the GIL. It
// returns 0, as for a system without settings, when there is no framework.
func scproxyCopyProxies(ts *ThreadState) (*scproxyLib, uintptr) {
	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	var proxyDict uintptr
	l := scproxyFrameworks()
	if l != nil {
		proxyDict, _, _ = posix_syscallPtr(l.scDynamicStoreCopyProxies, 0, 0, 0)
	}
	PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	return l, proxyDict
}

// scproxy_cstring copies the C string at ptr. orochi: it is read through
// libc strlen and memcpy with socketmodule_darwin.go's trampolines; a
// pointer into CoreFoundation never becomes an unsafe.Pointer.
func scproxy_cstring(ptr uintptr) string {
	return socket_cstring(ptr)
}

// cfnum_to_int32 is _scproxy.c's cfnum_to_int32.
func cfnum_to_int32(l *scproxyLib, num uintptr) int32 {
	var result int32
	l.numberGetValue(num, kCFNumberSInt32Type, unsafe.Pointer(&result))
	return result
}

// cfstring_to_pystring is _scproxy.c's cfstring_to_pystring.
func cfstring_to_pystring(ts *ThreadState, l *scproxyLib, ref uintptr) Value {
	if s := l.stringGetCStringPtr(ref, kCFStringEncodingUTF8); s != 0 {
		return PyUnicode_DecodeUTF8(ts, scproxy_cstring(s), cstring{})
	}

	length := l.stringGetLength(ref)
	size := length * 4
	if size == 0 {
		// C's PyMem_Malloc(0) and CFStringGetCString(..., 0) cannot make
		// even the empty string's NUL, so this is C's failure path.
		return NULL
	}
	buf := make([]byte, size)
	if !l.stringGetCString(ref, unsafe.Pointer(&buf[0]), size, kCFStringEncodingUTF8) {
		return NULL
	}
	return PyUnicode_DecodeUTF8(ts, cstringAt(buf), cstring{})
}

// get_proxy_settings is _scproxy.c's get_proxy_settings.
func get_proxy_settings(ts *ThreadState, module Value) Value {
	l, proxyDict := scproxyCopyProxies(ts)
	if proxyDict == 0 {
		return Py_None
	}

	result := PyDict_New()

	var v Value
	if aNum := l.dictionaryGetValue(proxyDict, l.excludeSimpleHostnames); aNum == 0 {
		v = PyBool_FromLong(false)
	} else {
		v = PyBool_FromLong(cfnum_to_int32(l, aNum) != 0)
	}

	if PyDict_SetItemString(ts, result, "exclude_simple", v) == -1 {
		goto error
	}

	if anArray := l.dictionaryGetValue(proxyDict, l.exceptionsList); anArray != 0 {
		length := l.arrayGetCount(anArray)
		tuple := PyTuple_New(length)
		v = tuple.value()
		if PyDict_SetItemString(ts, result, "exceptions", v) == -1 {
			goto error
		}

		for i := 0; i < length; i++ {
			aString := l.arrayGetValueAtIndex(anArray, i)
			if aString == 0 {
				tuple.ObItem[i] = Py_None // PyTuple_SetItem(v, i, Py_NewRef(Py_None))
			} else {
				t := cfstring_to_pystring(ts, l, aString)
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

	l.release(proxyDict)
	return result

error:
	l.release(proxyDict)
	return NULL
}

// set_proxy is _scproxy.c's set_proxy.
func set_proxy(ts *ThreadState, l *scproxyLib, proxies Value, proto string, proxyDict uintptr,
	keys scproxyKeys) int {

	aNum := l.dictionaryGetValue(proxyDict, keys.enable)
	if aNum != 0 && cfnum_to_int32(l, aNum) != 0 {
		hostString := l.dictionaryGetValue(proxyDict, keys.proxy)
		aNum = l.dictionaryGetValue(proxyDict, keys.port)

		if hostString != 0 {
			h := cfstring_to_pystring(ts, l, hostString)
			if !h.IsNULL() {
				var v Value
				if aNum != 0 {
					port := cfnum_to_int32(l, aNum)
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
	l, proxyDict := scproxyCopyProxies(ts)
	if proxyDict == 0 {
		return PyDict_New()
	}

	result := PyDict_New()

	if set_proxy(ts, l, result, "http", proxyDict, l.http) == -1 {
		goto error
	}
	if set_proxy(ts, l, result, "https", proxyDict, l.https) == -1 {
		goto error
	}
	if set_proxy(ts, l, result, "ftp", proxyDict, l.ftp) == -1 {
		goto error
	}
	if set_proxy(ts, l, result, "gopher", proxyDict, l.gopher) == -1 {
		goto error
	}
	if set_proxy(ts, l, result, "socks", proxyDict, l.socks) == -1 {
		goto error
	}

	l.release(proxyDict)
	return result

error:
	l.release(proxyDict)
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
