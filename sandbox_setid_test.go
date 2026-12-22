//go:build darwin || linux

package orochi

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSandboxSetID checks that the code of a sandbox cannot give a file or a
// directory S_ISUID or S_ISGID, and that the other modes work.
func TestSandboxSetID(t *testing.T) {
	ro, rw := t.TempDir(), t.TempDir()
	for name, mode := range map[string]os.FileMode{"plain": 0o750, "setuid": 0o750 | os.ModeSetuid} {
		path := filepath.Join(ro, name)
		if err := os.WriteFile(path, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		if st, err := os.Stat(path); err != nil || st.Mode() != mode {
			t.Skipf("the mode of %s is %v (%v), want %v", name, st.Mode(), err, mode)
		}
	}
	got := runSandboxed(t, Sandbox{Read: []string{ro}, Write: []string{rw}}, nil, map[string]string{"RO": ro, "RW": rw}, `
import shutil, stat
path, new = RW + '/f', RW + '/new'
open(path, 'w').close()
def mode(p):
    return oct(os.stat(p).st_mode & 0o7777)
def attempt(label, f, *args, **kwargs):
    "t for each of the two bits, with the modes that are left"
    for name, bit in ('uid', stat.S_ISUID), ('gid', stat.S_ISGID):
        t(label + ' ' + name, f, *args, 0o755 | bit, **kwargs)
os.chmod(path, 0o640)
fd = os.open(path, os.O_RDWR)
attempt('chmod', os.chmod, path)
attempt('chmod nofollow', lambda p, m: os.chmod(p, m, follow_symlinks=False), path)
attempt('chmod fd', os.chmod, fd)
attempt('fchmod', os.fchmod, fd)
if hasattr(os, 'lchmod'):
    attempt('chmod nofollow', os.lchmod, path)
t('chmod -1', os.chmod, path, -1)
print(mode(path))
attempt('open', os.open, new, os.O_RDWR | os.O_CREAT)
attempt('mkdir', os.mkdir, new)
attempt('makedirs', os.makedirs, new)
print(os.path.exists(new))
# The other bits, and the type of the file, which st_mode has.
t('chmod st_mode', os.chmod, path, os.stat(RO + '/plain').st_mode)
print(mode(path))
os.mkdir(new, 0o700)
t('sticky', os.chmod, new, 0o1700)
print(mode(new))
# Copies with the mode: shutil's, and those of fcopyfile on macOS.
for f in shutil.copymode, shutil.copystat, shutil.copy, shutil.copy2:
    os.chmod(path, 0o600)
    t(f.__name__, lambda: f(RO + '/plain', path) and None)
    print(mode(path))
    os.chmod(path, 0o600)
    t(f.__name__ + ' uid', f, RO + '/setuid', path)
    print(mode(path))
t('copyfile uid', lambda: shutil.copyfile(RO + '/setuid', path) and open(path).read())
import posix
if hasattr(posix, '_fcopyfile'):
    plain, setuid = (os.open(RO + p, os.O_RDONLY) for p in ('/plain', '/setuid'))
    def refused(f, *args):
        try:
            f(*args)
        except PermissionError as e:
            return e.errno
    assert refused(posix._fcopyfile, setuid, fd, posix._COPYFILE_STAT) == 1
    assert refused(posix._fcopyfile, setuid, fd, posix._COPYFILE_STAT | posix._COPYFILE_DATA) == 1
    assert mode(path) == '0o600', mode(path)
    posix._fcopyfile(setuid, fd, posix._COPYFILE_DATA)
    assert mode(path) == '0o600', mode(path)
    posix._fcopyfile(plain, fd, posix._COPYFILE_STAT)
    assert mode(path) == '0o750', mode(path)
`)
	const want = `chmod uid: PermissionError 1
chmod gid: PermissionError 1
chmod nofollow uid: PermissionError 1
chmod nofollow gid: PermissionError 1
chmod fd uid: PermissionError 1
chmod fd gid: PermissionError 1
fchmod uid: PermissionError 1
fchmod gid: PermissionError 1
`
	const lchmod = `chmod nofollow uid: PermissionError 1
chmod nofollow gid: PermissionError 1
`
	const rest = `chmod -1: PermissionError 1
0o640
open uid: PermissionError 1
open gid: PermissionError 1
mkdir uid: PermissionError 1
mkdir gid: PermissionError 1
makedirs uid: PermissionError 1
makedirs gid: PermissionError 1
False
chmod st_mode: ok None
0o750
sticky: ok None
0o1700
copymode: ok None
0o750
copymode uid: PermissionError 1
0o600
copystat: ok None
0o750
copystat uid: PermissionError 1
0o600
copy: ok None
0o750
copy uid: PermissionError 1
0o600
copy2: ok None
0o750
copy2 uid: PermissionError 1
0o600
copyfile uid: ok 'setuid'
`
	if got != want+rest && got != want+lchmod+rest {
		t.Errorf("got\n%s", got)
	}
}
