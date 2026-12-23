package vm

import "testing"

// TestImportOfPresentName: `from . import name` of a name that is there, and
// everything that a program can change about it.
func TestImportOfPresentName(t *testing.T) {
	checkSameAsCPython(t, `
import importlib._bootstrap as boot, os, sys, tempfile, types, warnings
warnings.simplefilter("always")
warnings.showwarning = lambda m, c, *a: print("WARNING", c.__name__, m)
d = tempfile.mkdtemp(); sys.path.insert(0, d); sys.dont_write_bytecode = True
os.makedirs(d + "/pkg/sub")
def write(name, text):
    with open(d + "/" + name, "w") as f: f.write(text)
write("pkg/__init__.py", "here = 'here'\n")
write("pkg/other.py", "print('import of other')\n")
write("pkg/third.py", "print('import of third')\n")
write("pkg/lazy.py", "print('import of lazy')\n")
write("pkg/sub/__init__.py", "")
write("pkg/mod.py", '''
def here():
    from . import here
    return here
def other():
    from . import other
    return other.__name__
def both():
    from pkg import here, third
    return here, third.__name__
def up():
    from .. import here
    return here
def missing():
    from . import missing
def star():
    names = {k: globals()[k] for k in ("__name__", "__package__", "__spec__")}
    exec("from . import *", names); return sorted(k for k in names if k[0] != "_")
def deep():
    from .sub import inner
    return inner
''')
write("pkg/sub/mod2.py", '''
def here():
    from .. import here
    return here
def sub():
    from . import x
    return x
''')
import pkg.mod as m, pkg.sub.mod2 as m2, pkg
def run(f):
    try: print(f.__name__, f())
    except Exception as e: print(f.__name__, type(e).__name__, str(e).replace(d, "DIR"))
for i in range(2):
    for f in m.here, m.other, m.both, m.up, m.missing, m.star, m2.here, m2.sub, m.deep: run(f)
pkg.sub.inner = 1; pkg.sub.x = 2; run(m.deep); run(m2.sub)
del pkg.other; run(m.other); del sys.modules["pkg.other"]; run(m.other)

# the spec and the package of the importing module
spec = m.__spec__
m.__package__ = "pkg.sub"; run(m.here); m.__package__ = "pkg"; run(m.here)
m.__package__ = None; run(m.here); m.__package__ = 3; run(m.here); m.__package__ = "pk"; run(m.here); m.__package__ = "pkg"
class S(str): pass
m.__package__ = S("pkg"); run(m.here); m.__package__ = "pkg"
spec.submodule_search_locations = []; run(m.here); spec.name = "pkg"; run(m.here)
spec.submodule_search_locations = None; run(m.here); spec.name = "pkg.mod"; run(m.here)
spec.name = "pkg.x.mod"; run(m.here); spec.name = "xpkg.mod"; run(m.here); spec.name = "pkgx.mod"; run(m.here); spec.name = "mod"; run(m.here); spec.name = 5; run(m.here)
del spec.name; run(m.here); spec.name = "pkg.mod"; run(m.here)
m.__spec__ = types.SimpleNamespace(parent="pkg"); run(m.here); m.__spec__ = types.SimpleNamespace(parent="no"); run(m.here)
class Spec(boot.ModuleSpec):
    @property
    def parent(self): print("parent of a subclass"); return "pkg"
m.__spec__ = Spec("pkg.mod", None); run(m.here); m.__spec__ = spec

# replaced functions
parent = boot.ModuleSpec.parent
boot.ModuleSpec.parent = property(lambda self: print("new parent") or "pkg"); run(m.here); boot.ModuleSpec.parent = parent; run(m.here)
handle = boot._handle_fromlist
def new(module, fromlist, import_): print("handle", module.__name__, fromlist); return handle(module, fromlist, import_)
boot._handle_fromlist = new; run(m.here); boot._handle_fromlist = handle; run(m.here)

# modules that are no plain modules
class Mod(types.ModuleType):
    def __getattribute__(self, name):
        if name[0] != "_": print("get", name)
        return super().__getattribute__(name)
pkg.__class__ = Mod; run(m.here); pkg.__class__ = types.ModuleType
sys.modules["pkg"] = types.SimpleNamespace(__path__=[], here="namespace"); run(m.here); sys.modules["pkg"] = pkg
print(__import__("pkg", fromlist=["here"]).here, __import__("pkg", fromlist=("here", "third")).__name__)
for bad in (1,), ("here", 1), (b"here",):
    try: __import__("pkg", fromlist=bad)
    except TypeError as e: print(e)
pkg.__dict__["*"] = 1; pkg.__all__ = ["here", "lazy"]; print(__import__("pkg", fromlist=("*",)).lazy.__name__)

# the calls that a profile function sees
calls = []
sys.setprofile(lambda f, e, a: calls.append(f.f_code.co_name) if e == "call" else None); m.here(); sys.setprofile(None)
print(calls)
import shutil; shutil.rmtree(d)
print("end")
`)
}
