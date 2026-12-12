//go:build darwin || linux

package vm

import "testing"

// TestPosixSetIDsDifferential covers the validation and no-op forms of
// the user/group setters whose presence gates subprocess's user, group
// and extra_groups support. It does not pass a valid setgroups list:
// whether that succeeds depends on privileges, and in the in-process
// harness it would mutate the test process itself.
func TestPosixSetIDsDifferential(t *testing.T) {
	checkSameAsCPython(t, `import os

def show(label, fn):
    try:
        r = fn()
    except BaseException as e:
        print(label, type(e).__name__, getattr(e, 'errno', None), str(e))
    else:
        print(label, '->', r)

print('present', hasattr(os, 'setreuid'), hasattr(os, 'setregid'), hasattr(os, 'setgroups'))
show('reuid-same', lambda: os.setreuid(os.getuid(), os.getuid()))
show('regid-same', lambda: os.setregid(os.getgid(), os.getgid()))
show('setreuid-type', lambda: os.setreuid('x', 1))
show('setregid-type', lambda: os.setregid(1, 'x'))
show('setgroups-type', lambda: os.setgroups(1))
show('setgroups-str', lambda: os.setgroups('x'))
show('setgroups-badtype', lambda: os.setgroups(['x']))
show('setgroups-negative', lambda: os.setgroups([-1]))
print('ids-after', os.getuid(), os.geteuid(), os.getgid(), os.getegid())
`)
}
