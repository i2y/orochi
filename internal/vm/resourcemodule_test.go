//go:build darwin || linux

package vm

import (
	"testing"
)

// resourcePrelude defines check, which prints what a call returns or the
// exception it raises.
const resourcePrelude = `
import resource
def check(f, *args):
    try:
        r = f(*args)
    except Exception as e:
        print(type(e).__name__, e)
    else:
        print('ok', repr(r))
`

// TestResourceModule compares the resource module's names, constants and
// documentation with CPython's.
func TestResourceModule(t *testing.T) {
	checkSameAsCPython(t, resourcePrelude+`
names = [k for k in vars(resource) if not k.startswith('__')]
print(names)
for k in names:
    v = getattr(resource, k)
    if isinstance(v, int):
        print(k, v)
    elif isinstance(v, type):
        print(k, v.__name__, v.__module__)
    else:
        print(k, type(v).__name__, repr(v.__doc__), v.__text_signature__)
print(repr(resource.__doc__), resource.__name__)
print(repr(resource.struct_rusage.__doc__))
print(resource.struct_rusage.n_fields, resource.struct_rusage.n_sequence_fields,
      resource.struct_rusage.n_unnamed_fields)
`)
}

// TestResourceGetrusage checks getrusage: the struct sequence it returns
// and the errors of its argument.
func TestResourceGetrusage(t *testing.T) {
	checkSameAsCPython(t, resourcePrelude+`
r = resource.getrusage(resource.RUSAGE_SELF)
print(type(r).__name__, type(r).__module__, len(r))
print(isinstance(r.ru_utime, float), isinstance(r.ru_stime, float))
print(r.ru_utime >= 0, r.ru_stime >= 0, r.ru_maxrss > 0, r.ru_minflt > 0)
print(r[0] == r.ru_utime, r[2] == r.ru_maxrss, r[-1] == r.ru_nivcsw)
print([x == 0 for x in r[3:6]])
print(r.ru_utime + 1 > r.ru_utime)
t = tuple(r)
print(len(t), t[2] == r.ru_maxrss)
s = repr(r)
print(s.startswith('resource.struct_rusage(ru_utime='), s.endswith(')'))
print('ru_maxrss' in s, 'ru_nivcsw' in s)
a, b, *rest = r
print(a >= 0, len(rest))
print(r.count(0) >= 0, r.index(r.ru_maxrss))
c = resource.getrusage(resource.RUSAGE_CHILDREN)
print(len(c), c.ru_utime >= 0)
check(resource.getrusage, 2)
check(resource.getrusage, -2)
check(resource.getrusage, 'x')
check(resource.getrusage, None)
check(resource.getrusage, 1.5)
check(resource.getrusage)
check(resource.getrusage, 0, 1)
class I:
    def __index__(self): return 0
print(type(resource.getrusage(I())).__name__)
`)
}

// TestResourceGetrlimit checks getrlimit: the limits it returns, their
// types, RLIM_INFINITY and the errors of its argument.
func TestResourceGetrlimit(t *testing.T) {
	checkSameAsCPython(t, resourcePrelude+`
soft, hard = resource.getrlimit(resource.RLIMIT_NOFILE)
print(isinstance(soft, int), isinstance(hard, int), 0 < soft <= hard)
print(hard == resource.RLIM_INFINITY or hard < 2**64)
print(resource.RLIM_INFINITY)
print(resource.getrlimit(resource.RLIMIT_CPU)[0] >= 0)
print(resource.getrlimit(resource.RLIMIT_STACK) == resource.getrlimit(resource.RLIMIT_STACK))
for res in [resource.RLIMIT_AS, resource.RLIMIT_CORE, resource.RLIMIT_DATA,
            resource.RLIMIT_FSIZE, resource.RLIMIT_MEMLOCK, resource.RLIMIT_NPROC,
            resource.RLIMIT_RSS, resource.RLIMIT_STACK]:
    s, h = resource.getrlimit(res)
    print(res, isinstance(s, int), isinstance(h, int), s >= 0 or s == resource.RLIM_INFINITY)
check(resource.getrlimit, -1)
check(resource.getrlimit, 1024)
check(resource.getrlimit, 'x')
check(resource.getrlimit, None)
check(resource.getrlimit, 1.5)
check(resource.getrlimit)
check(resource.getrlimit, 0, 1)
class I:
    def __index__(self): return resource.RLIMIT_NOFILE
print(resource.getrlimit(I())[0] > 0)
`)
}

// TestResourceSetrlimit checks setrlimit: lowering a soft limit and
// raising it back, and the errors of its arguments.
func TestResourceSetrlimit(t *testing.T) {
	checkSameAsCPython(t, resourcePrelude+`
# orochi runs this program in the process of its tests, which the
# limits it sets here must not break: they lower the soft limit by one
# and raise it back, and never touch the hard one.
soft, hard = resource.getrlimit(resource.RLIMIT_NOFILE)
print(resource.setrlimit(resource.RLIMIT_NOFILE, (soft, hard)))
print(resource.getrlimit(resource.RLIMIT_NOFILE) == (soft, hard))
print(resource.setrlimit(resource.RLIMIT_NOFILE, (soft - 1, hard)))
print(resource.getrlimit(resource.RLIMIT_NOFILE) == (soft - 1, hard))
print(resource.setrlimit(resource.RLIMIT_NOFILE, (soft, hard)))
print(resource.getrlimit(resource.RLIMIT_NOFILE) == (soft, hard))
check(resource.setrlimit, resource.RLIMIT_NOFILE, (-1, -1))
check(resource.setrlimit, resource.RLIMIT_NOFILE, (-2, -2))
check(resource.setrlimit, resource.RLIMIT_NOFILE, (2**64, 2**64))
check(resource.setrlimit, resource.RLIMIT_NOFILE, (1, 2, 3))
check(resource.setrlimit, resource.RLIMIT_NOFILE, (1,))
check(resource.setrlimit, resource.RLIMIT_NOFILE, 5)
check(resource.setrlimit, resource.RLIMIT_NOFILE, ('x', 1))
check(resource.setrlimit, resource.RLIMIT_NOFILE, (1.5, 1))
check(resource.setrlimit, resource.RLIMIT_NOFILE, [soft, hard])
check(resource.setrlimit, -1, (0, 0))
check(resource.setrlimit, 1024, (0, 0))
check(resource.setrlimit, 'x', (0, 0))
check(resource.setrlimit, resource.RLIMIT_NOFILE)
print(resource.getrlimit(resource.RLIMIT_NOFILE) == (soft, hard))
class I:
    def __index__(self): return soft
print(resource.setrlimit(resource.RLIMIT_NOFILE, (I(), hard)))
`)
}

// TestResourceGetpagesize checks getpagesize.
func TestResourceGetpagesize(t *testing.T) {
	checkSameAsCPython(t, resourcePrelude+`
print(resource.getpagesize())
print(isinstance(resource.getpagesize(), int))
print(resource.getpagesize() > 0 and resource.getpagesize() & (resource.getpagesize() - 1) == 0)
check(resource.getpagesize, 1)
`)
}

// TestResourceInittab checks that the resource module is a built-in
// module.
func TestResourceInittab(t *testing.T) {
	for _, e := range PyImport_Inittab {
		if e.name == "resource" && e.initfunc != nil {
			return
		}
	}
	t.Error("resource is not in PyImport_Inittab")
}

// TestResourceAudit checks the audit events of setrlimit and prlimit, which
// a hook sees before the call and can deny.
func TestResourceAudit(t *testing.T) {
	checkSameAsCPython(t, resourcePrelude+`
import sys
soft, hard = resource.getrlimit(resource.RLIMIT_NOFILE)
def hook(ev, args):
    if ev.startswith('resource.'):
        print(ev, [a == (soft, hard) or a for a in args])
sys.addaudithook(hook)
check(resource.setrlimit, resource.RLIMIT_NOFILE, (soft, hard))
check(resource.setrlimit, resource.RLIM_NLIMITS, (soft, hard))
check(resource.setrlimit, resource.RLIMIT_NOFILE, 'x')
if hasattr(resource, 'prlimit'):
    resource.prlimit(0, resource.RLIMIT_NOFILE)
    resource.prlimit(0, resource.RLIMIT_NOFILE, (soft, hard))
    check(resource.prlimit, 0, resource.RLIM_NLIMITS)
def deny(ev, args):
    if ev.startswith('resource.'):
        raise RuntimeError('denied')
sys.addaudithook(deny)
check(resource.setrlimit, resource.RLIMIT_NOFILE, (soft, hard))
if hasattr(resource, 'prlimit'):
    check(resource.prlimit, 0, resource.RLIMIT_NOFILE)
`)
}
