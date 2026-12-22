# Prints the public surface of the modules written in C, one fact per line:
# every name of every module, and every attribute of every type that is
# reachable from them, with the type, value, docstring and signature of each.
# Two interpreters with the same surface print the same lines.
import sys
import types
import inspect

MODULES = """
_abc _ast _asyncio _bisect _blake2 _bz2 _codecs _codecs_cn _codecs_hk
_codecs_iso2022 _codecs_jp _codecs_kr _codecs_tw _collections _contextvars
_csv _ctypes _curses _curses_panel _datetime _dbm _decimal _elementtree
_functools _hashlib _heapq _hmac _imp _interpchannels _interpqueues
_interpreters _io _json _locale _lsprof _lzma _math_integer _md5
_multibytecodec _multiprocessing _opcode _operator _pickle _posixshmem
_posixsubprocess _queue _random _remote_debugging _scproxy _sha1 _sha2 _sha3
_signal _socket _sqlite3 _sre _ssl _stat _statistics _string _struct
_suggestions _symtable _sysconfig _thread _tokenize _tracemalloc _types
_typing _uuid _warnings _weakref _zoneinfo _zstd array atexit binascii
builtins cmath errno faulthandler fcntl gc grp itertools marshal math mmap
posix pwd pyexpat readline resource select sys syslog termios time
unicodedata zlib
""".split()

out = []
def emit(path, key, value):
    out.append(f"{path} | {key} = {value}")

SCALARS = (int, float, complex, str, bytes, bool, type(None))
FUNCS = (types.BuiltinFunctionType, types.MethodDescriptorType,
         types.WrapperDescriptorType, types.MethodWrapperType,
         types.ClassMethodDescriptorType)
DESCRS = (types.GetSetDescriptorType, types.MemberDescriptorType)

def tname(t):
    m = type.__getattribute__(t, "__module__") if t is not type else "builtins"
    if not isinstance(m, str):
        m = "?"
    return t.__qualname__ if m == "builtins" else f"{m}.{t.__qualname__}"

seen = set()
queue = []
def add(t):
    if t not in seen:
        seen.add(t)
        queue.append(t)

def value(v, depth=0):
    """The repr of a constant, or None when v is not one."""
    if type(v) in SCALARS:
        return repr(v)
    if isinstance(v, SCALARS):
        return f"{tname(type(v))}({v!r})"
    if depth < 3 and type(v) in (tuple, list, frozenset, set):
        items = [value(x, depth + 1) or f"<{tname(type(x))}>" for x in v]
        if type(v) in (frozenset, set):
            items.sort()
        return f"{type(v).__name__}({', '.join(items)})"
    if isinstance(v, type):
        return f"<class {tname(v)}>"
    return None

def attr(o, name):
    try:
        v = getattr(o, name)
    except Exception as e:
        return f"!{type(e).__name__}: {e}"
    return value(v) or f"<{tname(type(v))}>"

def signature(o):
    try:
        return str(inspect.signature(o))
    except Exception as e:
        return f"!{type(e).__name__}"

def describe(path, v):
    """One entry of a module's or type's namespace."""
    t = type(v)
    emit(path, "type", tname(t))
    add(t)
    if isinstance(v, type):
        emit(path, "class", tname(v))
        add(v)
        return
    if isinstance(v, (staticmethod, classmethod)):
        describe(path + ".__func__", v.__func__)
        return
    s = value(v)
    if s is not None:
        emit(path, "value", s)
        return
    if isinstance(v, FUNCS):
        for a in ("__name__", "__qualname__", "__doc__", "__text_signature__"):
            emit(path, a, attr(v, a))
        if isinstance(v, types.BuiltinFunctionType):
            emit(path, "__module__", attr(v, "__module__"))
            emit(path, "__self__", tname(type(v.__self__)))
        if hasattr(v, "__objclass__"):
            emit(path, "__objclass__", tname(v.__objclass__))
        emit(path, "signature", signature(v))
    elif isinstance(v, DESCRS):
        for a in ("__name__", "__qualname__", "__doc__"):
            emit(path, a, attr(v, a))
        emit(path, "__objclass__", tname(v.__objclass__))
    elif isinstance(v, (dict, types.MappingProxyType)):
        emit(path, "keys", sorted(map(repr, v))[:500] if path not in SKIP_KEYS else "")

SKIP_KEYS = {"posix.environ"}
SKIP_NAMES = {
    # What the run gives, not the build.
    "sys": {"argv", "orig_argv", "path", "executable", "_base_executable",
            "modules", "path_importer_cache", "last_exc", "last_value",
            "prefix", "exec_prefix", "base_prefix", "base_exec_prefix",
            "_stdlib_dir", "dont_write_bytecode"},
}

def module(name):
    try:
        m = __import__(name)
    except ImportError as e:
        emit(name, "import", f"{type(e).__name__}: {e}")
        return
    add(type(m))
    for k in sorted(vars(m)):
        if k in SKIP_NAMES.get(name, ()):
            emit(f"{name}.{k}", "type", tname(type(vars(m)[k])))
            continue
        v = vars(m)[k]
        if k == "__builtins__":
            continue
        if k in ("__loader__", "__spec__", "__file__"):
            continue
        describe(f"{name}.{k}", v)
    emit(name, "dir", "same" if sorted(vars(m)) == sorted(dir(m)) else dir(m))

names = {}
def klass(t):
    # Two types may have one name: the second is "name #2".
    n = names[tname(t)] = names.get(tname(t), 0) + 1
    path = "type " + tname(t) + (f" #{n}" if n > 1 else "")
    for a in ("__name__", "__qualname__", "__doc__", "__text_signature__",
              "__basicsize__", "__itemsize__", "__dictoffset__",
              "__weakrefoffset__", "__match_args__", "__abstractmethods__",
              "n_fields", "n_sequence_fields", "n_unnamed_fields"):
        if a.startswith("n_") and not hasattr(t, a):
            continue
        if a == "__match_args__" and not hasattr(t, a):
            continue
        if a == "__abstractmethods__" and "__abstractmethods__" not in vars(t):
            continue
        emit(path, a, attr(t, a))
    emit(path, "metaclass", tname(type(t)))
    emit(path, "__flags__", " ".join(str(b) for b in range(32) if t.__flags__ >> b & 1))
    emit(path, "__bases__", value(t.__bases__))
    emit(path, "__mro__", value(t.__mro__))
    emit(path, "signature", signature(t))
    for b in t.__mro__:
        add(b)
    add(type(t))
    for k, v in sorted(vars(t).items(), key=lambda kv: str(kv[0])):
        if k in ("__doc__",):
            continue
        if k == "__abc_impl" or k == "_abc_impl":
            emit(f"{path}.{k}", "type", tname(type(v)))
            add(type(v))
            continue
        describe(f"{path}.{k}", v)

SETUP = """
import _asyncio _bz2 _codecs _collections _contextvars _csv _datetime _decimal
import _elementtree _functools _hashlib _io _lzma _operator _pickle _random
import _socket _sqlite3 _ssl _string _struct _symtable _thread _tokenize
import _weakref array ast asyncio codecs collections functools grp io itertools
import mmap os pwd pyexpat re resource select signal sys time types unicodedata
import zlib _lsprof _zoneinfo _interpqueues _interpreters _queue
"""

def f(x):
    def g():
        return x
    return g
def gen():
    yield
async def coro():
    pass
async def agen():
    yield
class C:
    __slots__ = ("a", "__weakref__")
    def __getitem__(self, i): return i
    def m(self): pass
class W: pass
type T[X, *Y, **Z] = int
def failure():
    try:
        1 / 0
    except ZeroDivisionError as e:
        return e
c = C()
w = W()
od = __import__("collections").OrderedDict(a=1)
loop = types.SimpleNamespace(get_debug=lambda: False,
                             call_soon=lambda *a, **k: None)
def future():
    import _asyncio
    return _asyncio.Future(loop=loop)

# Expressions whose values have the types that no module names.
INSTANCES = """
gen()
coro()
coro().__await__()
agen()
agen().__anext__()
agen().asend(None)
agen().aclose()
aiter(agen())
anext(agen(), None)
f
f(1).__closure__[0]
f.__code__
f.__code__.co_lines()
f.__code__.co_positions()
f.__code__.co_branches()
sys._getframe()
f.__get__(1)
(lambda: sys._getframe().f_locals)()
failure().__traceback__
iter([1])
reversed([1])
iter((1,))
iter("a")
iter("\u3042")
iter(b"a")
iter(bytearray(b"a"))
iter({1})
iter({})
reversed({})
{}.keys()
{}.values()
{}.items()
iter({}.values())
iter({}.items())
reversed({}.values())
reversed({}.items())
iter(range(1))
iter(range(1 << 70))
iter(memoryview(b"a"))
od.keys()
od.values()
od.items()
iter(od)
iter(collections.deque())
reversed(collections.deque())
iter(int, 1)
iter(c)
C.a
C.__init__
c.__init__
[].append
dict.__dict__["fromkeys"]
int.__add__
type.__dict__["__mro__"]
type.__dict__
list[int]
iter(list[int])
int | str
Ellipsis
NotImplemented
types.SimpleNamespace()
T
T.__type_params__[0]
T.__type_params__[1]
T.__type_params__[2]
T.__type_params__[2].args
T.__type_params__[2].kwargs
T.evaluate_value
T.__type_params__[0].__default__
t"a{1}b"
t"a{1}b".interpolations[0]
iter(t"a{1}b")
_string.formatter_parser("{a}")
_string.formatter_field_name_split("a.b")[1]
_weakref.ref(w)
_weakref.proxy(w)
_weakref.proxy(f)
functools.partial(f)
functools.cmp_to_key(f)
functools.cmp_to_key(f)(1)
functools.lru_cache(f)
re.compile("a")
re.match("a", "a")
re.compile("a").scanner("a")
re.finditer("a", "a")
__import__("re")._compile_template(re.compile("a"), "a")
_struct.Struct("b").iter_unpack(b"a")
_contextvars.ContextVar("v").set(1)
_contextvars.ContextVar("v").set(1).old_value
_contextvars.copy_context()
iter(_contextvars.copy_context())
_contextvars.copy_context().values()
_contextvars.copy_context().items()
_operator.itemgetter(1)
_thread.allocate_lock()
_thread.RLock()
_thread._local()
_thread.start_joinable_thread(lambda: None)
iter(array.array("b"))
itertools.groupby([1])
next(itertools.groupby([1]))[1]
itertools.tee([1])[0]
select.kqueue()
select.kevent(0)
select.poll()
time.gmtime(0)
os.stat("/")
os.statvfs("/")
os.times()
os.uname()
os.scandir("/")
next(os.scandir("/"))
pwd.getpwuid(0)
grp.getgrgid(0)
resource.getrusage(0)
time.get_clock_info("time")
unicodedata.ucd_3_2_0
unicodedata.iter_graphemes("ab")
next(unicodedata.iter_graphemes("ab"))
_codecs.charmap_build("".join(map(chr, range(256))))
codecs.getincrementalencoder("euc_jp")()
codecs.getincrementaldecoder("euc_jp")()
codecs.getreader("euc_jp")(io.BytesIO())
codecs.getwriter("euc_jp")(io.BytesIO())
__import__("_codecs_jp").getcodec("euc_jp")
zlib.compressobj()
zlib.decompressobj()
_bz2.BZ2Compressor()
_lzma.LZMACompressor()
_pickle.Pickler(io.BytesIO()).memo
_pickle.Unpickler(io.BytesIO()).memo
_elementtree.Element("a").iter()
_elementtree.XMLParser()
pyexpat.ParserCreate()
_hashlib.new("sha256")
_hashlib.new("shake_128")
_hashlib.hmac_new(b"k", digestmod="sha256")
__import__("_md5").md5()
__import__("_sha1").sha1()
__import__("_sha2").sha224()
__import__("_sha2").sha512()
__import__("_sha3").sha3_256()
__import__("_sha3").shake_128()
__import__("_blake2").blake2b()
__import__("_blake2").blake2s()
_ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT)
_ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT)._wrap_bio(_ssl.MemoryBIO(), _ssl.MemoryBIO(), False)
_sqlite3.connect(":memory:")
_sqlite3.connect(":memory:").execute("select 1")
_sqlite3.connect(":memory:")("select 1")
_csv.reader([])
_csv.writer(io.StringIO())
_tokenize.TokenizerIter(iter(["a"]).__next__, extra_tokens=True)
_symtable.symtable("a", "a", "exec")
_decimal.getcontext().flags
_decimal.localcontext()
_datetime.date(1, 1, 1).isocalendar()
future()
iter(future())
io.BytesIO().getbuffer()
sys.flags
sys.float_info
sys.hash_info
sys.int_info
sys.thread_info
sys.version_info
sys.implementation
sys.get_asyncgen_hooks()
sys.monitoring
sys.monitoring.events
sys.monitoring.MISSING
sys.lazy_modules
_thread._ExceptHookArgs((ValueError, None, None, None))
compile("1", "a", "eval", 0x400)
""".strip().splitlines()

def instances():
    for line in SETUP.split():
        if line != "import":
            try:
                globals()[line] = __import__(line)
            except ImportError:
                pass
    for source in INSTANCES:
        try:
            v = eval(source)
        except Exception as e:
            emit("instance " + source, "error", f"{type(e).__name__}: {e}")
            continue
        emit("instance " + source, "type", tname(type(v)))
        add(type(v))

def main():
    warn = __import__("warnings")
    warn.simplefilter("ignore")
    for name in MODULES:
        module(name)
    instances()
    for name in ("flags", "float_info", "hash_info", "int_info", "thread_info"):
        s = getattr(sys, name)
        emit(f"sys.{name}", "fields", {k: getattr(s, k) for k in sorted(dir(s)) if k[0] != "_"
                                        and k != "dont_write_bytecode"
                                        and not callable(getattr(s, k))})
    emit("sys.implementation", "fields", dict(sorted(vars(sys.implementation).items())))
    while queue:
        todo = sorted(queue, key=lambda t: (tname(t), t.__basicsize__))
        queue.clear()
        for t in todo:
            if t.__module__ in ("__main__",):
                continue
            klass(t)
    out.sort()
    sys.stdout.reconfigure(encoding="utf-8", errors="backslashreplace")
    sys.stdout.write("\n".join(l.replace("\n", "\\n") for l in out) + "\n")

main()
