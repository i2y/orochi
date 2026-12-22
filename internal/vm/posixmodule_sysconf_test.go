//go:build darwin || linux

package vm

import "testing"

// TestSysconfDifferential compares the sysconf table and the deterministic
// lookup behavior needed by asyncio (SC_IOV_MAX) with CPython's.
func TestSysconfDifferential(t *testing.T) {
	checkSameAsCPython(t, `import os

def show(label, fn):
    try:
        r = fn()
    except BaseException as e:
        print(label, type(e).__name__, getattr(e, 'errno', None), str(e))
    else:
        print(label, '->', r)

names = sorted(os.sysconf_names)
print('table', len(names), names[:8], names[-8:])
for name in ('SC_IOV_MAX', 'SC_ARG_MAX', 'SC_PAGESIZE', 'SC_NPROCESSORS_ONLN'):
    print('value', name, os.sysconf(name), os.sysconf(os.sysconf_names[name]))
# SC_OPEN_MAX depends on the process's rlimit. Go's runtime adjusts that
# rlimit in the in-process harness and restores it in the external CPython
# child, so compare only that both lookups agree and are positive.
print('open-max', os.sysconf('SC_OPEN_MAX') > 0, os.sysconf('SC_OPEN_MAX') == os.sysconf(os.sysconf_names['SC_OPEN_MAX']))
print('missing-key', 'SC_OROCHI_MISSING' in os.sysconf_names)
show('unknown-name', lambda: os.sysconf('SC_OROCHI_MISSING'))
show('unknown-number', lambda: os.sysconf(999999))
show('bad-type', lambda: os.sysconf(1.5))
print('done')
`)
}

// TestPosixSysconfAll compares sysconf with CPython's for each name, but not
// the values that change with time and the limits of open files, which Go
// raises in its process.
func TestPosixSysconfAll(t *testing.T) {
	checkSameAsCPython(t, `
import os
for name, number in os.sysconf_names.items():
    print(name, number)
    if name not in ('SC_AVPHYS_PAGES', 'SC_OPEN_MAX', 'SC_STREAM_MAX'):
        try:
            print(os.sysconf(name), os.sysconf(number))
        except OSError as e:
            print(e)
`)
}
