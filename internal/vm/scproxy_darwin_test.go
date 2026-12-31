//go:build darwin

package vm

import (
	"fmt"
	"runtime"
	"sync"
	"testing"
	"unsafe"
)

// TestSCProxyDifferential compares the SystemConfiguration proxy lookup
// and urllib.request's import-time use of the module with CPython on the
// same machine, so both see the same system proxy configuration.
func TestSCProxyDifferential(t *testing.T) {
	checkSameAsCPython(t, `import _scproxy
print('settings', repr(_scproxy._get_proxy_settings()))
print('proxies', repr(_scproxy._get_proxies()))
import urllib.request
print('urllib', urllib.request.getproxies() == _scproxy._get_proxies())
`)
}

// setSCProxyFrameworks makes load the loader of the frameworks, at the next
// look-up of a proxy.
func setSCProxyFrameworks(t *testing.T, load func() *scproxyLib) {
	old := scproxyFrameworks
	t.Cleanup(func() { scproxyFrameworks = old })
	scproxyFrameworks = sync.OnceValue(load)
}

// TestSCProxyThreads makes the first look-ups in many threads at once: one of
// them loads the frameworks, and the others wait for it without the GIL.
func TestSCProxyThreads(t *testing.T) {
	loads := 0
	setSCProxyFrameworks(t, func() *scproxyLib {
		loads++
		return scproxyLoad(scproxyCoreFoundation, scproxySystemConfiguration)
	})
	out, errOut, status := runOrochi(`import _scproxy, threading
start = threading.Barrier(16)
answers = []
def ask(i):
    start.wait()
    answers.append(_scproxy._get_proxies() if i % 2 else _scproxy._get_proxy_settings())
threads = [threading.Thread(target=ask, args=(i,)) for i in range(16)]
for t in threads:
    t.start()
for t in threads:
    t.join()
wanted = [_scproxy._get_proxies(), _scproxy._get_proxy_settings()]
print(len(answers), all(a in wanted for a in answers))
`)
	if out != "16 True\n" || errOut != "" || status != 0 || loads != 1 {
		t.Errorf("status %d, %d loads\n%s%s", status, loads, out, errOut)
	}
}

// TestSCProxyWithoutFrameworks looks up the proxies when the frameworks, or a
// name in them, are not there: as if the system had no settings.
func TestSCProxyWithoutFrameworks(t *testing.T) {
	const missing = "/no/such/framework"
	for _, paths := range [][2]string{
		{missing, scproxySystemConfiguration},
		{scproxyCoreFoundation, missing},
		{"/usr/lib/libSystem.B.dylib", scproxySystemConfiguration},
		{scproxyCoreFoundation, scproxyCoreFoundation},
	} {
		if scproxyLoad(paths[0], paths[1]) != nil {
			t.Errorf("%q: loaded", paths)
		}
	}
	setSCProxyFrameworks(t, func() *scproxyLib { return scproxyLoad(scproxyCoreFoundation, missing) })
	out, errOut, status := runOrochi(`import _scproxy, urllib.request
print(_scproxy._get_proxies(), _scproxy._get_proxy_settings())
print(urllib.request.getproxies_macosx_sysconf())
`)
	if out != "{} None\n{}\n" || errOut != "" || status != 0 {
		t.Errorf("status %d\n%s%s", status, out, errOut)
	}
}

// TestSCProxyKeys reads the texts of the constants, and gives set_proxy settings
// with a proxy of each kind: those of the system of a test have none.
func TestSCProxyKeys(t *testing.T) {
	ts := newInitializedThreadState(t)
	l := scproxyFrameworks()
	if l == nil {
		t.Fatal("no frameworks")
	}
	text := func(ref uintptr) string {
		v := cfstring_to_pystring(ts, l, ref)
		if v.IsNULL() {
			t.Fatal("a constant is no text")
		}
		return PyUnicode_AsUTF8(asStr(v))
	}
	if a, b := text(l.excludeSimpleHostnames), text(l.exceptionsList); a != "ExcludeSimpleHostnames" || b != "ExceptionsList" {
		t.Errorf("%q, %q", a, b)
	}

	cf := scproxy_dlopen(scproxyCoreFoundation)
	call := func(name string, args ...uintptr) uintptr {
		f := scproxy_dlsym(cf, name)
		if f == 0 {
			t.Fatal("no ", name)
		}
		var a [6]uintptr
		copy(a[:], args)
		r, _, _ := posix_syscall6(f, a[0], a[1], a[2], a[3], a[4], a[5])
		return r
	}
	var pin runtime.Pinner
	defer pin.Unpin()
	// Without callbacks, which are the last two arguments, the dictionary
	// compares and keeps the addresses.
	settings := call("CFDictionaryCreateMutable", 0, 0, 0, 0)
	defer l.release(settings)
	set := func(key, value uintptr) {
		t.Cleanup(func() { l.release(value) })
		call("CFDictionarySetValue", settings, key, value)
	}
	number := func(n int32) uintptr {
		pin.Pin(&n)
		return call("CFNumberCreate", 0, kCFNumberSInt32Type, uintptr(unsafe.Pointer(&n)))
	}
	kinds := []struct {
		name, proto string
		keys        scproxyKeys
	}{
		{"HTTP", "http", l.http}, {"HTTPS", "https", l.https}, {"FTP", "ftp", l.ftp}, {"Gopher", "gopher", l.gopher}, {"SOCKS", "socks", l.socks},
	}
	for i, k := range kinds {
		if a, b, c := text(k.keys.enable), text(k.keys.proxy), text(k.keys.port); a != k.name+"Enable" || b != k.name+"Proxy" || c != k.name+"Port" {
			t.Errorf("%s: %q, %q, %q", k.name, a, b, c)
		}
		host := append([]byte(k.proto+".b\u00fccher.test"), 0)
		pin.Pin(&host[0])
		set(k.keys.enable, number(1))
		set(k.keys.proxy, call("CFStringCreateWithCString", 0, uintptr(unsafe.Pointer(&host[0])), kCFStringEncodingUTF8))
		if k.name != "SOCKS" {
			set(k.keys.port, number(int32(8000+i)))
		}
	}
	for i, k := range kinds {
		proxies := PyDict_New()
		if set_proxy(ts, l, proxies, k.proto, settings, k.keys) != 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		want := fmt.Sprintf("{'%s': 'http://%s.b\u00fccher.test:%d'}", k.proto, k.proto, 8000+i)
		if k.name == "SOCKS" {
			want = "{'socks': 'http://socks.b\u00fccher.test'}"
		}
		if got := PyUnicode_AsUTF8(asStr(PyObject_Repr(ts, proxies))); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
}
