//go:build darwin

package vm

import "testing"

// TestDbmModule compares the _dbm module with CPython's.
func TestDbmModule(t *testing.T) {
	checkSameAsCPython(t, `
import _dbm, os, sys, tempfile, gc, weakref, shutil
cwd = os.getcwd()
root = tempfile.mkdtemp()
os.chdir(root)
def call(f, *args, **kwargs):
    shown = args
    args = tuple(memoryview(b"a") if a is memoryview else a for a in args)
    try:
        r = f(*args, **kwargs)
    except Exception as e:
        print(f.__name__, shown, kwargs, "->", type(e), e, getattr(e, "errno", None), getattr(e, "filename", None), type(e.__context__))
    else:
        print(f.__name__, shown, kwargs, "->", r if type(r) is not T else T)
        return r
print(sorted(n for n in vars(_dbm) if n != "__file__"), _dbm.library, _dbm.__doc__, _dbm.error, _dbm.error.__mro__)
print(_dbm.open.__doc__, _dbm.open.__text_signature__)
_dbm.open("a", "n").close()
d = _dbm.open("a", "c")
T = type(d)
print(T, T.__basicsize__, T.__flags__ & (1 << 7 | 1 << 8 | 1 << 10 | 1 << 14), T.__doc__, T.__text_signature__, sorted(vars(T)))
for n in "close", "keys", "get", "setdefault", "clear", "__enter__", "__exit__":
    print(n, getattr(T, n).__doc__, getattr(T, n).__text_signature__)
call(T)
print(bool(d), len(d), d.keys())
for args in ((), (1,), ("a", "x"), ("a", 1), ("a", "r\0"), ("a", "r", "x"), ("a", "r", 1, 2), ("missing",), ("missing", "w"),
        ("no/dir", "c"), ("nul\0", "c"), ("\udcff", "r"), (b"a", "r"), ("a", "\ud800"), ("a", "r", 1 << 40), (None,)):
    call(_dbm.open, *args)

def set(k, v): d[k] = v
def get(k): return d[k]
def delete(k): del d[k]
def has(k): return k in d
for k, v in ("a", "1"), (b"b", b"2"), ("é", "ü"), ("", "empty"), ("e", ""), (b"\0\1", b"\0x\0"), ("big", "v" * 70000), ("k" * 5000, "x"):
    set(k, v)
    print(get(k)[:10], len(get(k)), k in d)
for bad in 1, None, bytearray(b"a"), memoryview, "\ud800", [], 1.5:
    call(get, bad); call(set, bad, "x"); call(set, "a", bad); call(delete, bad); call(has, bad); call(d.get, bad); call(d.setdefault, bad); call(d.setdefault, "new", bad)
call(get, "missing"); call(delete, "missing"); call(has, "missing"); call(d.get, "missing"); call(d.get, "missing", 5); call(d.get, "a", 5)
call(d.setdefault, "s1"); call(d.setdefault, "s2", "é"); call(d.setdefault, "s2", "b"); call(d.setdefault, b"s3", b"c")
for f in d.get, d.setdefault, d.keys, d.clear, d.close:
    for args, kw in ((), {}), ((1, 2, 3), {}), (("a",), {"default": 1}), ((), {"x": 1}):
        if args or kw or f in (d.get, d.setdefault): call(f, *args, **kw)
print(len(d), len(d), bool(d), len(d.keys()), sorted(k[:5] for k in d.keys()))
delete("big")
print(len(d), d.keys() == d.keys())
call(lambda: iter(d))
d.close(); d.close()
for f in lambda: len(d), lambda: bool(d), d.keys, d.clear, lambda: d.get("a"), lambda: d.setdefault("a"), lambda: d["a"], lambda: set("a", "b"), lambda: delete("a"), lambda: "a" in d, d.__enter__:
    call(f)

# read only
r = _dbm.open("a")
print(r["a"], len(r))
d = r
call(set, "a", "2"); call(delete, "a"); call(r.setdefault, "zz"); call(r.clear); print(r["a"])
r.close()
os.chmod("a.db", 0)
call(_dbm.open, "a")
os.chmod("a.db", 0o600)
with open("bad.db", "wb") as f: f.write(b"not a database" * 100)
call(_dbm.open, "bad"); call(_dbm.open, "bad", "c")
with _dbm.open("m", "c", 0o640) as d:
    for i in range(3000): d[str(i)] = str(i) * 3
    print(len(d))
print(oct(os.stat("m.db").st_mode))
with _dbm.open("m", "w") as d:
    print(len(d), d["2999"], sum(map(int, d.keys())))
    for i in range(0, 3000, 2): del d[str(i)]
    print(len(d), bool(d))
    d.clear()
    print(len(d), bool(d), d.keys())

# a database that nothing closed is written when its object goes
d = _dbm.open("gone", "n"); d["k"] = "v"
del d; gc.collect()
with _dbm.open("gone") as d: print(d["k"])
import dbm.ndbm, shelve
print(dbm.whichdb("gone"), dbm.ndbm.open is _dbm.open, dbm.ndbm.error)
with shelve.Shelf(dbm.ndbm.open("sh", "c")) as s: s["x"] = [1, {2}]
with shelve.Shelf(dbm.ndbm.open("sh", "r")) as s: print(dict(s))
os.chdir(cwd)
shutil.rmtree(root)
`)
}

// TestDbmAtExit checks that the end of the interpreter writes a database
// that is still open.
func TestDbmAtExit(t *testing.T) {
	checkSameAsCPython(t, `
import _interpreters, _dbm, os, shutil, tempfile
root = tempfile.mkdtemp()
i = _interpreters.create()
_interpreters.exec(i, f"""if 1:
    import _dbm
    d = _dbm.open({root + "/x"!r}, "n")
    class C:
        def __del__(self, d=d): d["late"] = "1"
    c = C()
    d["k"] = "v"
""")
_interpreters.destroy(i)
with _dbm.open(root + "/x") as d: print(sorted(d.keys()))
shutil.rmtree(root)
`)
}
