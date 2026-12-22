//go:build darwin || linux

package vm

import "testing"

// TestSysconfigdataAndZoneInfo compares the implementation multiarch
// values, the sysconfig variables zoneinfo depends on, TZPATH resolution
// and several Asia/Tokyo conversions with CPython.
func TestSysconfigdataAndZoneInfo(t *testing.T) {
	checkSameAsCPython(t, `import datetime
import importlib
import os
import sys
import sysconfig
import zoneinfo

print('implementation', repr(sys.abiflags), sys.platform, repr(sys.implementation._multiarch))
name = '_sysconfigdata_' + sys.abiflags + '_' + sys.platform + '_' + sys.implementation._multiarch
mod = importlib.import_module(name)
print('data-module', name, isinstance(mod.build_time_vars, dict), len(mod.build_time_vars) > 0)
for key in ('ABIFLAGS', 'MULTIARCH', 'MACHDEP', 'TZPATH', 'VERSION'):
    print('var', key, repr(sysconfig.get_config_var(key)))
for key in ('prefix', 'exec_prefix', 'srcdir', 'LIBDIR', 'PLATLIBDIR', 'SOABI'):
    value = sysconfig.get_config_var(key)
    print('var-shape', key, type(value).__name__, bool(value))
print('tzpath', zoneinfo.TZPATH)
print('reset', zoneinfo.reset_tzpath())
zoneinfo.reset_tzpath(['/usr/share/zoneinfo'])
print('tzpath2', zoneinfo.TZPATH)
zoneinfo.reset_tzpath()
z = zoneinfo.ZoneInfo('Asia/Tokyo')
for stamp in ('1970-01-01T00:00:00+00:00', '1988-06-15T12:34:56+00:00', '2024-02-29T23:30:00+00:00', '2038-01-19T03:14:07+00:00'):
    dt = datetime.datetime.fromisoformat(stamp).astimezone(z)
    print('tokyo', dt.isoformat(), dt.tzname(), dt.utcoffset(), dt.dst())
try:
    zoneinfo.ZoneInfo('no-such-zone/orochi-test')
except Exception as e:
    print('no-zone', type(e).__name__, str(e))
`)
}

// TestSysconfigdataOptions compares the variables of configure's options
// and checks whose behavior orochi has.
func TestSysconfigdataOptions(t *testing.T) {
	checkSameAsCPython(t, `import sysconfig
for key in ('PY_BUILTIN_HASHLIB_HASHES', 'PY_COERCE_C_LOCALE', 'PY_SSL_DEFAULT_CIPHERS', 'Py_HASH_ALGORITHM',
            'WITH_DOC_STRINGS', 'Py_GIL_DISABLED', 'Py_DEBUG', 'HAVE_GETENTROPY', 'HAVE_GETRANDOM',
            'HAVE_GETRANDOM_SYSCALL'):
    print(key, repr(sysconfig.get_config_var(key)))
`)
}

// TestSysconfigdataCompiler checks the C compiler variables that build
// tools read before they build an extension: setuptools' customize_compiler
// joins them as strings, and on macOS _osx_support's takes the first word of
// CC and CXX.
func TestSysconfigdataCompiler(t *testing.T) {
	checkSameAsCPython(t, `import sys
import sysconfig

for key in ('CC', 'CXX', 'CFLAGS', 'CCSHARED', 'LDSHARED', 'LDCXXSHARED', 'BLDSHARED', 'AR', 'ARFLAGS', 'SHLIB_SUFFIX'):
    value = sysconfig.get_config_var(key)
    print('var-shape', key, type(value).__name__, key in ('CFLAGS', 'CCSHARED') or bool(value.split()))
if sys.platform == 'darwin':
    import _osx_support
    config = _osx_support.customize_compiler(dict(sysconfig.get_config_vars()))
    print('customized', bool(config['CC'].split()), bool(config['CXX'].split()))
`)
}

// TestStandardLibraryImports covers the imports this work makes possible,
// including urllib.request's unconditional import of _scproxy on macOS.
func TestStandardLibraryImports(t *testing.T) {
	checkSameAsCPython(t, `import asyncio
import mmap
import subprocess
import urllib.request
import zoneinfo
print('imports', asyncio.__name__, mmap.__name__, subprocess.__name__, urllib.request.__name__, zoneinfo.__name__)
`)
}

func TestSysconfigModuleSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import _sysconfig, sysconfig
print(_sysconfig.__doc__, [n for n in dir(_sysconfig) if n not in ('__file__', '__loader__', '__spec__')])
f = _sysconfig.config_vars
print(f.__doc__, f.__text_signature__, f.__module__, f())
print(f() is f(), all(sysconfig.get_config_var(k) == v for k, v in f().items()))
try:
    f(1)
except TypeError as e:
    print(e)
`)
}
