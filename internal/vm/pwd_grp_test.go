//go:build darwin || linux

// Differential tests of the pwd and grp modules against CPython 3.15.3.

package vm

import "testing"

// TestPwdGrpDifferential exercises the lookups, the errors and the
// iteration of the password and group databases.
func TestPwdGrpDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import pwd, grp, os
me = pwd.getpwuid(os.getuid())
print('pw', type(me).__name__, repr(me))
print('fields', me.pw_name, me.pw_uid, me.pw_gid, repr(me.pw_dir), repr(me.pw_shell), repr(me.pw_gecos), repr(me.pw_passwd))
print('nameme', repr(pwd.getpwnam(me.pw_name)))
try:
    pwd.getpwuid(-1)
except KeyError as e:
    print('uid-1', repr(e))
try:
    pwd.getpwuid(2**40)
except Exception as e:
    print('uidbig', type(e).__name__, repr(e))
try:
    pwd.getpwnam('nosuchuser_xxqw')
except KeyError as e:
    print('namenone', repr(e))
try:
    pwd.getpwnam(42)
except Exception as e:
    print('nameint', type(e).__name__, str(e))
try:
    pwd.getpwuid('0')
except Exception as e:
    print('uidstr', type(e).__name__, str(e))
try:
    pwd.getpwnam('a\x00b')
except Exception as e:
    print('null', type(e).__name__, str(e))
wall = pwd.getpwall()
print('wall', len(wall), repr(wall[0])[:80])
g = grp.getgrgid(me.pw_gid)
print('gr', type(g).__name__, repr(g))
print('gfields', g.gr_name, g.gr_gid, repr(g.gr_passwd), sorted(g.gr_mem))
print('grnam', repr(grp.getgrnam(g.gr_name)))
try:
    grp.getgrgid(-1)
except KeyError as e:
    print('gid-1', repr(e))
try:
    grp.getgrnam('nosuchgroup_xxqw')
except KeyError as e:
    print('grnamenone', repr(e))
gall = grp.getgrall()
print('gall', len(gall), repr(gall[0])[:80])
print('kw', repr(grp.getgrgid(id=me.pw_gid).gr_name))
try:
    grp.getgrnam(name=42)
except Exception as e:
    print('kwname', type(e).__name__, str(e))
# structseq behaviors: indexing, slicing, attribute errors, constructor
print('idx', me[0], me[2], me[-1], len(me), tuple(me)[:2])
print('slice', me[1:3])
try:
    me.nosuchattr
except AttributeError as e:
    print('noattr', type(e).__name__, str(e))
try:
    me[7]
except IndexError as e:
    print('idx7', type(e).__name__, str(e))
print('ctor', repr(pwd.struct_passwd(('n', 'p', 1, 2, 'g', 'd', 's'))))
for args in (('n', 'p', 1, 2, 'g', 'd', 's'), {'pw_shell': 'x'}), (('n', 'p', 1, 2, 'g', 'd'), {'pw_shell': 'x'}), (('n', 'p'), {'pw_shell': 'x'}):
    try:
        print('ctorkw', repr(pwd.struct_passwd(*args)))
    except TypeError as e:
        print('ctorkw', type(e).__name__, e)
print('grctor', repr(grp.struct_group(('n', 'p', 1, ['a', 'b']))))
try:
    pwd.getpwuid()
except TypeError as e:
    print('noargs', type(e).__name__, str(e))
try:
    pwd.getpwuid(1, 2)
except TypeError as e:
    print('twoargs', type(e).__name__, str(e))
print('doc', pwd.__doc__[:30], grp.__doc__[:20])
print('types', type(pwd.struct_passwd).__name__, pwd.struct_passwd.__name__, grp.struct_group.__name__)
# tuple interop
print('eq', me == tuple(me), tuple(me) == tuple(pwd.getpwnam(me.pw_name)))
print('hashable', hash(tuple(me)) == hash(tuple(me)))
`)
}
