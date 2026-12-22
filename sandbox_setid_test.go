//go:build darwin || linux

package orochi

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSandboxSetID checks that the code of a sandbox cannot give a file
// S_ISUID or S_ISGID, nor a directory S_ISUID, and that the other modes work.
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
	tree := filepath.Join(ro, "tree")
	if err := os.MkdirAll(filepath.Join(tree, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "sub", "file"), nil, 0o640); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{filepath.Join(tree, "sub"), tree} {
		// The group of the user, which the system asks for the bit.
		if err := os.Chown(dir, -1, os.Getgid()); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o750|os.ModeSetgid); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chown(rw, -1, os.Getgid()); err != nil { // darwin gives new files the group of the directory
		t.Fatal(err)
	}
	for name, target := range map[string]string{"dirlink": "new", "filelink": "f"} {
		if err := os.Symlink(target, filepath.Join(rw, name)); err != nil {
			t.Fatal(err)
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
t('mkdir uid', os.mkdir, new, 0o755 | stat.S_ISUID)
t('makedirs uid', os.makedirs, new, 0o755 | stat.S_ISUID)
print(os.path.exists(new))
# The other bits, and the type of the file, which st_mode has.
t('chmod st_mode', os.chmod, path, os.stat(RO + '/plain').st_mode)
print(mode(path))
t('mkdir gid', os.mkdir, new, 0o700 | stat.S_ISGID)
t('sticky', os.chmod, new, 0o1700)
print(mode(new))
# A directory, by its name, by a link to it and by a descriptor.
os.mkdir(RW + '/sub')
dirfd = os.open(new, os.O_RDONLY)
for name, bit in ('uid', stat.S_ISUID), ('gid', stat.S_ISGID), ('both', stat.S_ISUID | stat.S_ISGID):
    for label, f in (
        ('path', lambda m: os.chmod(new, m)), ('dots', lambda m: os.chmod(RW + '/sub/../new/.', m)),
        ('nofollow', lambda m: os.chmod(new, m, follow_symlinks=False)), ('link', lambda m: os.chmod(RW + '/dirlink', m)),
        ('fd', lambda m: os.chmod(dirfd, m)), ('fchmod', lambda m: os.fchmod(dirfd, m)),
    ):
        os.chmod(new, 0o700)
        t('dir ' + label + ' ' + name, f, 0o750 | bit)
        print(mode(new))
t('dir link nofollow gid', os.chmod, RW + '/dirlink', 0o2750, follow_symlinks=False)
t('file link gid', os.chmod, RW + '/filelink', 0o2750)
t('dir ro gid', os.chmod, RO + '/tree', 0o2750)
t('dir ro fd gid', lambda: os.fchmod(os.open(RO + '/tree', os.O_RDONLY), 0o2750))
print(mode(RO + '/tree'))
# A tree of directories with S_ISGID, as groups share them.
t('copytree', lambda: shutil.copytree(RO + '/tree', RW + '/tree') and None)
print(mode(RW + '/tree'), mode(RW + '/tree/sub'), mode(RW + '/tree/sub/file'))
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
	dirs := ""
	for _, bits := range []string{"uid", "gid", "both"} {
		for _, label := range []string{"path", "dots", "nofollow", "link", "fd", "fchmod"} {
			if bits == "gid" {
				dirs += "dir " + label + " gid: ok None\n0o2750\n"
			} else {
				dirs += "dir " + label + " " + bits + ": PermissionError 1\n0o700\n"
			}
		}
	}
	rest := `chmod -1: PermissionError 1
0o640
open uid: PermissionError 1
open gid: PermissionError 1
mkdir uid: PermissionError 1
makedirs uid: PermissionError 1
False
chmod st_mode: ok None
0o750
mkdir gid: ok None
sticky: ok None
0o1700
` + dirs + `dir link nofollow gid: PermissionError 1
file link gid: PermissionError 1
dir ro gid: PermissionError 13
dir ro fd gid: PermissionError 13
0o2750
copytree: ok None
0o2750 0o2750 0o640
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
