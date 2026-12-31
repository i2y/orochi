# orochi design

orochi is a Python 3.15 interpreter written in pure Go, for embedding in Go
programs. It follows the design of [Ekuma](https://github.com/hajimehoshi/ekuma), a pure-Go
JavaScript engine, where the two languages allow it, and CPython 3.15.3 everywhere the
language's behavior is concerned. The eight heads of the orochi stand for parallel execution on
many cores and goroutines: one thread runs the Python code of an interpreter at a time (a GIL),
and interpreters, each with its own GIL, run in parallel on goroutines.

## Goals

- **CPython 3.15 semantics.** The language, the built-in types and the error messages behave as
  CPython 3.15.3's do. Where they differ, the difference is recorded with its reason in this
  document. The pure-Python standard library runs unmodified.
- **Pure Go.** No cgo. Assembly only where Go has no other way: to call the system's library on
  macOS, to handle signals, to read the floating-point flags and the size of a goroutine's
  stack. The README names the supported targets.
- **Cheap interpreters.** The goal is that creating an interpreter costs microseconds and tens of
  KiB, that calls between Go and Python cost nanoseconds, and that many interpreters run on many
  goroutines. This is met in part: interpreters run in parallel, eight of them doing seven times
  the work of one (docs/benchmarks.md), but starting one takes about 13 ms (docs/go-api.md). A host function called from a Python loop costs
  48 ns and `Thread.Call` of a Python function 37 ns (2026-12-14).
- **Bounded execution.** The goal is that a context.Context cancels running code and that
  per-interpreter budgets bound memory, instructions and stack depth. The first is met: the
  `ctx` of `Interpreter.Run` interrupts the Python code of the Run (internal/vm/cancel.go).
  Instructions are bounded by the step budget of each Run (`Options.MaxSteps`,
  internal/vm/steps.go): its backward jumps, frame entries and the items of the iterators that
  can run without end are counted, the same in every run of a program, and past the budget the
  Run is cancelled as by its `ctx`. Memory is bounded for the process, not for each interpreter:
  past the limit of `SetMemoryLimit`, Python code raises `MemoryError` (internal/vm/memlimit.go).
  There is no budget of stack depth. The recursion limit bounds the depth of Python calls, and a
  count of nested calls in Go with a look at the size of the goroutine's stack bounds the rest
  (`RecursionError`). What follows a list that a program can make as long as it likes (a chain of
  `yield from`, of classes, of queues that hold a queue) is a loop.
- **Speed of the CPython interpreter or better** on ordinary code, without a JIT.

Non-goals: CPython's C API and C extension modules; running the bytecode of CPython
(`co_code` is made from orochi's instructions for the tools that read it,
`internal/vm/codeunits.go`); refcount-timed finalization (as on PyPy).

## Pipeline

```
source bytes
  -> internal/tokenizer   Go translation of Parser/lexer and Parser/tokenizer
  -> internal/parser      parser generated from Grammar/python.gram by tools/pegen_go,
                          over a Go translation of Parser/pegen.c, action_helpers.c,
                          pegen_errors.c and string_parser.c
  -> internal/ast         node types generated from Parser/Python.asdl by tools/asdlgen
  -> internal/symtable    Go translation of Python/symtable.c
  -> internal/compiler    AST -> orochi's register bytecode
  -> internal/vm          the interpreter loop, frames, generators, exceptions
```

`ast.dump()` of the AST that internal/parser produces is compared with CPython's for every
file of CPython's `Lib/` (see Testing), so the parser is checked against the real one.

## Translating CPython

CPython has no specification apart from its documentation and its C code, so the behavior
that programs can observe is translated from the C code of CPython 3.15.3
(`third_party/cpython-src`, fetched by `tools/fetch-cpython.sh`; never committed).

- A translated Go file starts with a comment naming the C file(s) it translates and the
  CPython version.
- Functions keep their C names (Go accepts `_PyPegen_seq_flatten`), and their structure and
  order, so the Go can be read next to the C. Struct fields become exported Go fields
  named by CamelCasing the C name (`multi_line_start` -> `MultiLineStart`).
- Pointers into a buffer become int offsets into a Go slice; a NULL pointer becomes -1.
- Reference counting, arenas and memory-error paths disappear. Everything else stays,
  including error paths that set an exception.
- Where the Go code has to differ, a `// orochi:` comment says how and why.
- A borrowed reference that C keeps in a structure becomes a `weak.Pointer`, so that the
  structure does not keep its objects alive. An example is the per-thread list of asyncio
  tasks, which a task leaves when it is deallocated. The entries of collected objects are
  pruned when the structure is read.
- In the packages below `internal/vm`, which have no object model, an exception is a
  `*pyerr.Exception` (type name and arguments) and a warning goes through a
  `pyerr.WarnExplicitFunc`.
- The C libraries CPython vendors translate the same way, one Go package per library, with
  the library's license file: zlib is `internal/zlib` under `internal/vm/zlibmodule.go`, and
  expat 2.11.0 (`Modules/expat`: xmlparse.c, xmltok*.c, xmlrole.c) is `internal/expat` under
  `internal/vm/pyexpatmodule.go` (`pyexpat`). The tokenizer's byte-type tables, the prolog
  role machine, the error codes, messages and positions and the amplification protection are
  bit-for-bit expat's; the open-addressed hash tables of named entities become Go maps, and
  allocation failures and the hash salt disappear (Go allocations do not fail, and the maps
  are not salted). bzip2 1.0.8 (`third_party/bzip2`) is `internal/bzip2` under
  `internal/vm/bz2module.go` (`_bz2`). The block sorts, Huffman coding, bit-level
  resumable state machine, randomised blocks, CRCs and BZ_* return codes are bit-for-bit
  bzip2's. Decompression's fast Huffman table is only a lookahead: entries outside the
  exact canonical-decoder result fall back to the bit-by-bit path, and input bytes
  advance exactly as GET_BITS would advance them; output runs use bulk writes and a
  slicing-by-8 CRC without changing suspension or corrupt-input behavior. The large arrays
  of a finished stream (a decompressor's tt, a compressor's arr1, arr2 and ftab) are recycled
  through a per-block-size `sync.Pool` (`internal/bzip2/pool.go`); C's are malloc'd and not
  cleared either, and nothing reads them before writing, which `TestPooledArraysDirty` and
  `TestPooledTTCorruptStreams` check with filled arrays. libmpdec
  2.5.1 (`Modules/_decimal/libmpdec`) is `internal/mpdec`
  under `internal/vm` (`_decimal`). The coefficient is libmpdec's: little-endian
  words of 19 decimal digits (radix 10**19) with a one-word fast path, schoolbook and
  Karatsuba multiplication, Knuth division, and the number-theoretic transform
  (three 64-bit primes and the CRT, with Montgomery multiplication in place of
  `mulmod`) above 1500 words. Division of large coefficients is Burnikel-Ziegler
  rather than libmpdec's Newton reciprocal (integer division is unique, so the
  quotients are identical). `fourstep.c`, `sixstep.c` and `transpose.c` (cache
  blocking of the transform) are not translated. The arithmetic state machine,
  rounding, flags and special-value rules are bit-for-bit libmpdec's.
  An operation that may take longer than about a millisecond (the functions
  `Long...` of `work.go` tell from the digits, the exponents and the precision)
  runs with a `mpdec.Work`: the loops over the words ask it for the size of their
  next piece, and it calls a check about once in a millisecond, for `_decimal`
  `PyErr_CheckSignals`. A check that raised unwinds the operation with a panic that
  `mpdec.Interruptible` recovers, before its status reaches the context. The check
  may give the GIL up and run Python code, so the operation works on a copy of its
  context, and no lock of the package is held while it runs. Short operations have
  the nil `Work`.
  Sums, products, quantization and the text of numbers of one word whose result is one
  word too are computed on a `mpdec.Word`, whose four fields stay in registers
  (`word.go`); whatever rounds a sum or a product, or reaches a limit of the context,
  goes through the functions translated from `mpdecimal.c`.

  The functions of the C library that the `math`, `cmath` and float code call
  come from CORE-MATH (commit df4d068, `third_party/core-math-src`), whose
  correctly rounded functions are `internal/coremath` under `internal/vm/libm.go`;
  `internal/numpy` calls them too. libm.go keeps what macOS's libm returns for
  special values (NaN payloads and signs) and its `hypot`. The translation writes
  every product as `float64(x*y)`, so that Go does not fuse some of them into
  multiply-adds (CORE-MATH is correct with all of them fused or none), and the value
  of every constant expression, as Go folds them exactly; `TestProductsRound` and
  `TestLiteralsMatchC` check both. The C's floating-point exception flags are
  `internal/numpy/fpstatus`'s. The default tests of `internal/coremath` check samples
  of CORE-MATH's hard cases and random arguments against `math/big`; with
  `-coremath.full`, every hard case and every float32.

  liblzma 5.8.5 (`third_party/xz/src/liblzma`) is `internal/lzma` under
  `internal/vm/lzmamodule.go` (`_lzma`). It covers the xz, alone and raw
  containers, concatenated streams, indexes, stream padding, memory-limited
  decoding, LZMA1/LZMA2, delta and every BCJ filter including ARM64 and RISC-V;
  the integrity checks use Go's crc32, crc64 and sha256 packages. The lzip
  decoder is translated because CPython's FORMAT_AUTO reaches it through
  `lzma_auto_decoder`. The threaded coders, file-info and microlzma APIs are
  outside CPython's module and are not translated. Its layout is:

  - C's `next_in`/`avail_in` and `next_out`/`avail_out` pairs are the unconsumed
    input and free output slices of `lzma.Stream`; positions in the dictionary,
    window, hash chains and binary trees are uint32 indices rather than unsafe
    pointers. The VM copies only the unconsumed input tail that CPython's
    input_buffer copies, so compressor and decompressor input is not copied in
    the common case.
  - The LZMA decoder has both modes of lzma_decode: the resumable loop
    (`lzma_decoder.go`) and the non-resumable fast loop (`lzma_decoder_fast.go`)
    that decodes whole symbols with the range coder in locals while 21 bytes of
    input are left, as the C code does without HAVE_SMALL. The bit trees take
    their bits without a branch. Decoding the sources of the standard library
    is 1.2 times CPython's time, where the resumable loop alone took 2.0.
  - The range coder, state machine, probability prices, optimum parsers, hash
    chains and binary-tree match finders follow liblzma's operation order so
    compressed output is byte-identical, not merely round-trip compatible.
  - `lzma_memcmplen` compares eight bytes at a time through a byte-only unsafe
    load; it is small enough to inline at the binary-tree call sites. No unsafe
    view is made of Go memory that can contain pointers.
  - liblzma zeroes a new hash table but deliberately does not initialise the
    binary-tree `son` array or the dictionary/window bytes: the logical fill
    length, not the contents of untouched memory, decides what is valid, so
    stale bytes never reach the output. orochi recycles those exact-size arrays
    when a stream ends (compressor flush, decompressor EOF, `Stream.End`) and
    clears a reused hash, as liblzma's memzero does. The cache holds the arrays
    through `weak.Pointer`: it keeps nothing alive, so an array nobody took is
    reclaimed by the next collection like any garbage (a cache that held them
    strongly would raise the heap size the collector aims for, six times the
    live heap at a GOGC of 500, and `gc.collect()` needs no hook). It is
    process-wide rather than a `sync.Pool`, which keeps one copy per P: with
    goroutines moving between Ps a preset-9 encoder's hundreds of megabytes
    would multiply rather than be reused. It matters mostly for speed (a
    preset-6 `lzma.compress` of a small input is 10 times faster, because Go
    would clear 90 MB for every stream) and for loops of compressions, whose
    peak RSS it cuts from 4.4 GB to 0.2 GB at preset 9.
  - The decompressor's input buffer follows C: `lzs.In` is a suffix view of
    `inputBuffer`, new data is appended in place, and the buffer is moved or
    grown only when `decompress()` in C moves or reallocates it, so calls with
    `b""` (the `max_length` loop) copy nothing.
  - Filter specs are read by `PyArg_ParseTupleAndKeywords` with the spec as
    the keywords dict, as in C: a dict subclass is read as the dict it is, with
    no `__getitem__`, `keys` or `__missing__`. Only the `id` and `preset`
    lookups go through the mapping protocol.

  zstd 1.6.0 is `internal/zstd` under `internal/vm/zstdmodule*.go` (`_zstd`). It
  covers lib/common, lib/compress with the worker threads, lib/decompress and
  lib/dictBuilder; its doc.go says what is left out. Its layout is:

  - The compressed bytes and the trained dictionaries are the C library's, not
    merely ones that decompress: the match finders, the parsers, the block
    splitter and the entropy coders follow the order of the C. The tests compare
    them with a CPython that links the same version of zstd.
  - The package names what C names (`HUF_buildCTable_wksp`, `CompressStream2`), and a
    C function that returns a size or an error code in one size_t returns the
    two apart.
  - Every int key of the `options` dict reaches the library, as in CPython, so
    the experimental parameters of zstd.h work through their numbers. With
    `ZSTD_c_stableInBuffer` a small first `compress()` never returns in C;
    orochi's loop checks for signals, cancellation and the step budget.
  - The tables and buffers of a compressor go back to a cache at the end of each
    frame, and the next frame of any compressor takes them. As in
    `internal/lzma`, the cache holds them through weak pointers, so it keeps
    nothing alive. A decompressor gives its context back at the end of its
    frame, after which only `unused_data` is left to read, or when the
    collector finds it unreachable (`runtime.AddCleanup`), where C's deallocator
    frees it. The digested dictionaries of a `ZstdDict` are shared by the
    contexts that use them and are left to the collector.
  - The tables, windows and buffers come from `internal/bigarray`, which asks
    the memory limit first. When it refuses, the library returns
    `ZSTD_error_memory_allocation`, as C does when `malloc` fails.

## Values and objects

This section follows Ekuma's approach where Go and Python allow it.

- A value is two words, `{N uint64, O *Object}` with an uncomparable marker, as in Ekuma:
  an int that fits in int64 and a float are held in N with O pointing to a per-kind sentinel
  object; None, True and False are sentinels; everything else is a heap object. No Go
  interface boxing on hot paths, so ints and floats never allocate.
- Every object has a type. A type holds Go function slots for its operations (as CPython's
  `tp_*`/`nb_*`/`sq_*`/`mp_*`), filled with Go functions for built-in types and with wrappers
  that call the dunder methods for classes that define them; assigning a dunder to a class
  updates the slots of the class and its subclasses, as `update_slot` does.
- The number, sequence, mapping, async and buffer slots of a type are in a struct of their own,
  `TypeSlots` (`typeslots_share.go`), 424 of the 896 bytes that a class would have with them. Most
  classes fill the same of these slots as their base, so they point to the struct of the base, and
  all types that fill none point to one empty struct. A struct that several types point to is never
  written again: `OwnSlots`, through which every write goes, first gives the type a copy of its own.
  So an assignment to a base reaches a subclass only through the walk of `update_slot`, and an
  assignment to a subclass never reaches its base. The structs of the static types are package
  data, and shared for good once the static types are ready, so interpreters that run at the same
  time only read them. The description of how instances are laid out (`layout`) is shared too: a
  class that adds no `__slots__`, dict or weak references to its base has that of its base
  (`classLayout`). The fields of `TypeObject` that calls, attribute look-ups and operators read come
  first, in its first 128 bytes.
- Fast paths for exact built-in types (Ekuma's "quiet" layer): an operation on an exact `int`,
  `float`, `str`, `list`, `dict`, ... runs Go code directly and never calls Python code; any
  other operand takes the full protocol (`__add__`/`__radd__` with the subclass rule,
  descriptors, `__getattr__`, ...). Both operands are exact built-in types, which is what
  makes the paths invisible: a right operand of a proper subtype (`"%s" % S("x")`, where `S`
  is a `str` subclass that defines `__rmod__`) has its slot tried first by `binary_op1`, and
  `do_richcompare` does the same, so only `%` of an exact `str` accepts a right operand of
  another type, and not of a `str` subclass. Constructing the call of `__init__` follows
  `CALL_ALLOC_AND_ENTER_INIT`: the object is allocated by `PyType_GenericAlloc`, which is
  every type's `tp_alloc` here (`TypeObject` has none), so the `tp_alloc` check of
  `get_init_for_simple_managed_python_class` always holds.
- Operations that take any bytes-like object (concatenation, `find` and its relatives,
  `join`, `bytearray.extend`, `bytes()`, `struct.unpack_from`) read an exact `bytes` or
  `bytearray` directly instead of exporting a `Py_buffer`. A subclass of either takes the
  buffer protocol, because it may define `__buffer__` (PEP 688), whose buffer replaces the
  object's own bytes. A bytearray's buffer has the capacity of Go's size class, which later
  resizes reuse while at least half of it stays in use; below half, which is CPython's
  major downsize, the bytearray gets a fresh buffer, so the old memory goes as with C's
  `realloc`.
- The structs of the frequent objects fill one of Go's size classes, and `TestObjectSizes`
  holds their sizes. A field that holds an object or nothing is a pointer to its struct, or a
  `valueRef` (`valueref.go`), of one word: a `Value` in a field has a second word that only an
  int or a float needs. A `valueRef` to one of these points to a small box, so it suits fields
  that a program can set to a number but rarely does, such as `__doc__` of a function, the
  result of a future or the text of an XML element. Fields that few objects of a type have are
  in a struct of their own, made when the first of them is set (`functionRare`,
  `frameExtras`): a function has 112 bytes, a frame object 176 and its variables, a future 144,
  an element 64.
- Errors inside the runtime follow CPython's convention, which keeps translations line by
  line: a function returns the zero Value (or -1) and the exception is stored in the
  thread state that every runtime function takes as its first argument.

### The types of the C modules

CPython makes most types of its extension modules from specs (`PyType_FromModuleAndSpec`): heap
types, one per module object. orochi has two forms of them.

- A type whose spec has `Py_TPFLAGS_IMMUTABLETYPE` is a static `TypeObject` with `specSlots` set.
  The interpreters share it, as they share `int`, and no module state leads from a type to its
  module. Python code sees the heap type that it stands for (`_PyType_IsHeapType`): `__flags__`
  has `Py_TPFLAGS_HEAPTYPE` and not `_Py_TPFLAGS_STATIC_BUILTIN`, the dict has `__module__` and a
  slot wrapper for each slot that the spec sets, `__annotations__` and `__annotate__` work, and
  `sys.getsizeof`, `sys.getrefcount` and `gc.is_tracked` answer as for a heap type. So the fields of
  such a `TypeObject` are the slots of the C spec and no more: a slot that the spec does not set
  must not be set here either, or its wrapper appears in the dict.
- A type whose attributes Python code can set (`ast.AST`, `_json.make_scanner`, `select.kqueue`,
  `_csv.Error`, `_abc._abc_data`), or that has a managed dict (`_asyncio.Future`, `typing.TypeVar`), is
  made with `PyType_FromModuleAndSpec` (`typefromspec.go`), one per interpreter.

`TestSurface` (`internal/vm/surface_test.go`) compares every name, docstring, signature, flag, size
and constant of the C modules and their types with CPython's. The differences that stay are listed
there in groups, each with its reason.

### Type version tags and inline caches

- Types carry version tags, invalidated when the type or a class in its MRO is modified, which
  the inline caches key on. Types with `Py_TPFLAGS_IMMUTABLETYPE` (the static types, which the
  interpreters share, and the immutable heap types) take their tags from one process-wide
  counter, so no two types that an interpreter can see have the same tag. `_PyType_Lookup` has
  CPython's type attribute cache: 4096 entries per interpreter, keyed by version tag and name,
  missing names included. In an embedded interpreter that has started it has 512 entries, 16 KB,
  until the lookups between two collections displace 1024 of them. Where C borrows the cached
  value, orochi's entry holds it, and the sweep before each collection empties the cache, so it
  never keeps a value alive through a collection. Module, globals and builtins caches instead use the identity of the dict keys
  object, the address of a present key's entry, or dict mutation versions, so replacing or
  removing a name invalidates exactly the state they depend on. A dict's version changes with
  every insertion, deletion and clear, and with every replacement of its keys object
  (`dictresize` too), because the builtin caches keep a pointer into the entries of the keys
  object and check only the versions.
- Instance attributes live in slots described by shapes (hidden classes, Ekuma's `Shape`;
  CPython's key-sharing dicts), with an inline cache for each load and store. A
  real dict replaces the shape storage when code asks for `__dict__` as a mapping that it can
  change. The caches are a side array of each code object, so neither the bytecode encoding nor
  marshal depends on them. Only the operations of `opCaches` have one, at the index
  `Instr.Cache`, those that run most first: a program of thousands of functions runs as fast as
  its instructions and caches fit into the data cache of the processor. Instructions past the
  first 65,535 share one entry that nothing fills (`cacheNever`). What `FOR_ITER` and `GET_ITER`
  remember is one byte, which is in the place of the index. A code object gets the array when a
  frame first runs it (`codeReady`, with the specialization below), so code that never runs has
  none.
  Attribute sites cache one monomorphic entry and a small polymorphic set, with backoff for
  megamorphic sites, and a site whose plan fails backs off exponentially before it plans again
  (CPython's `adaptive_counter_backoff` after a failed specialization).
- Shape storage holds at most 30 attributes of an instance (`SHARED_KEYS_MAX_SIZE`, the limit
  of CPython's shared keys); the next new attribute gives the instance a real dict, so an
  instance with many attributes finds them by hash rather than through a long shape chain.
  Attributes in such a real dict (after `__dict__` access, `copy.deepcopy`, unpickling, or
  past the limit) are cached by their index among the dict's entries, as CPython's
  `LOAD_ATTR_WITH_HINT` and `STORE_ATTR_WITH_HINT` do: each hit checks the type version and
  that the entry at the index still holds the name. A load uses the hint when the class has
  no data descriptor of the name, and a store only when the class has no attribute of it.
  A method or a class attribute that is not a descriptor, loaded from such an instance whose
  dict has no entry of the name, is cached as for an instance in shape storage (CPython's
  `LOAD_ATTR_METHOD_WITH_VALUES` and `LOAD_ATTR_NONDESCRIPTOR_WITH_VALUES`, which still apply
  once CPython has materialized the dict): each hit checks the type version and probes the
  instance's dict for the name, and a key of the name misses. `evalFast` makes the probe for
  a method in a dict of str keys of up to 128 slots and leaves any key of the name's hash to
  the slow loop.
- Loads from a class object (`C.attr`, `C.method`), from a module, of `__slots__` members and
  of a Python property, stores to `__slots__` members, and `o[i]` with a Python `__getitem__`
  are cached as CPython's `LOAD_ATTR_CLASS`, `LOAD_ATTR_CLASS_WITH_METACLASS_CHECK`,
  `LOAD_ATTR_MODULE`, `LOAD_ATTR_SLOT`, `STORE_ATTR_SLOT`, `LOAD_ATTR_PROPERTY` and
  `BINARY_OP_SUBSCR_GETITEM` are, with the same guards and classification
  (`classifyDescriptor` is `classify_descriptor`): the class version, plus the metaclass
  version when the metaclass is mutable (or, in orochi, a heap type, as the cache borrows the
  metaclass), and a metaclass attribute of the name that is a data descriptor gives no cache. An unset slot misses, so `member_get`'s error is raised by the
  full protocol. A property and a `__getitem__` push the frame of the function directly, as
  a simple Python call does (`coSimpleCall`: no generator, cell, free variable, `*args`,
  `**kwargs` or keyword-only parameter, and exactly the one or two positional parameters), and
  a function whose `__code__` was replaced misses. The site of a property takes the form
  `OpLoadAttrProperty`, which shares the case of `OpCallNative` and its one
  call: `enterProperty` checks the class version and the code and pushes the frame, and `evalFast`
  goes on in it, so the function runs without a round trip through the driver (1.46
  times faster in cycles for one that returns at once). What a call needs besides (another
  thread or a signal that waits, the last frame before RecursionError, a full chunk) leaves to
  the driver with nothing done, which makes the same push. A class attribute
  whose value has a mutable type (an enum member) is cached too, which CPython does not do:
  `type_getattro` calls the value's `__get__`, and that can appear without any change of the
  class that holds the value, so the cache also guards the value's exact type and that type's
  version. These caches hold one entry (a second type replaces it, with backoff); those of a
  property and a `__getitem__` hold the function and its code, which the type's version does
  not guard (`property.__init__` can replace a getter in place, an assignment of `__code__` the
  code), and are dropped by the frame sweep, so gc.collect() frees what they would otherwise
  keep alive.
- The attribute caches that a type version guards (instance, class, descriptor, method, slot
  and dict-hint loads and stores, class-object loads, their polymorphic entries, and the
  `__init__` of a constructor call) borrow what they point to, as CPython's do: the type, the
  value found in its MRO and the value's type are addresses (`cacheRef`) that Go's collector
  does not trace, compared with the object at hand and made pointers again only once the
  guard holds. The guard proves them alive: the type is the one of the object at hand, version
  tags are never reused, and while a type keeps its version the dicts of its MRO keep the
  value (a change of a base's dict resets the versions of its subclasses). Every change of
  the dict of a heap type, by any path (`gc.get_referents`, a `__classdict__` cell, Go code),
  resets the versions first (`typeDictOwner`, `typeDictWrite`), where CPython resets them
  only for changes through the type; the store fast paths leave such a dict to `insertdict`.
  An interpreter's dict of a static type instead keeps every value it dropped, as all the
  interpreters share the type's version: its caches may return an old value after such a
  change, as CPython's do, but never freed memory. So a class that
  nothing else refers to dies at gc.collect() even after its attributes were read through a
  cache. Shapes stay strong references, as they refer to no class. The other caches (names,
  module attributes, calls) hold their objects in a side record (`cacheKeep`). `STORE_NAME`
  keeps a cache only in module-level code, where the locals are the globals, as `LOAD_NAME`
  does (CPython caches neither): a class body runs once, and a cache of its namespace would
  keep the class alive through `__classdictcell__`.
  Every attribute load cache is guarded by the version of the type that its plan was made for
  (`plan.version`), as CPython's specialization records it, not by the version the type has
  once the full protocol has run: a property's getter can replace or delete the property, and
  the cache must not then describe the new class by the old plan.
  A site that meets more types than its cache has entries, or that waits before it plans again,
  looks in a second level: one table for each interpreter (`attrTable`), found by the version
  of the type, the shape and the name, with the same kinds and guards. It is made after 1000
  such uses with 128 entries (13 KiB) and grows to 2048 when a program fills them again and
  again. It holds the names and the shapes, and borrows the rest. Instances of a class with
  a `__getattr__` in Python and the default `__getattribute__` have caches for what is there
  without running code (instance, slot, method and plain class attributes); a property or
  another descriptor of such a class is left to the full protocol, since its AttributeError
  calls `__getattr__`. The versions guard both names, which are looked up in the MRO.
  An attribute of an instance is cached also when the class has a value of a mutable type
  behind it (the default of a state, a `functools.cached_property`), and so is that value:
  orochi assumes that its type gets no `__get__` and no `__set__` later, marks the type
  (`assumePlainValue`), and drops the versions of all mutable classes when it does get one.
  After 50 such changes an interpreter assumes nothing more.

### Identity

An int or float held in the value has no object of its own, so `is` compares
the values, as PyPy does: `float('nan') is float('nan')` is True, and so are the identity
shortcuts of containers (`[float('nan')] == [float('nan')]`), where CPython compares two
objects.

### Strings

`str` follows PEP 393: one, two or four bytes per code point, chosen by the largest code
point, with an ASCII flag. Algorithms (CPython's stringlib) are Go generics over the three
widths. An ASCII string's data is a Go string, shared with Go code without copying.

`s += x` appends in place when it can, as CPython's `PyUnicode_Append` does when the left
operand's reference count is 1 (`internal/vm/unicode_concat.go`). orochi has no reference
counts, so it uses Ekuma's scheme, which needs none: a concatenation result can share a
buffer with spare capacity, and a record in the buffer holds its high-water mark, the number
of bytes that some str views. `a + b` writes b into the spare capacity after a, and returns a
new str that views the longer prefix, when a ends exactly at the high-water mark (no other str
has claimed those bytes) and the PEP 393 kind of the result is a's (a narrower b is widened as
it is written); otherwise it allocates a new buffer. Strings stay immutable: only bytes past
the length of every str that views the buffer are written, so the bytes of a str never
change, and hashes, `sys.getsizeof` (computed from length and kind, never from capacity),
interning, subclasses and `__add__`/`__radd__` are untouched. `StrObject.cat` is a one-byte
hint (in the object's padding, so the struct stays 64 bytes) that says whether the data is a
concatenation buffer. Only buffers that the concatenation allocates carry it, and only they
are ever written; the data of Go string literals, static and interned strings, inline data,
and a subclass instance that shares its `str`'s data is never written. The record is the
header of the buffer's own allocation (a `[]uint64`, two words, the code units after it, so a
str needs no pointer to it). Spare capacity follows Go's `append` (double up to 256 bytes,
then 1.25x plus 192, rounded up to the allocator's size class), and a buffer is made only for
a chain: a left operand that a concatenation made and that has not been a left operand
before, or a buffer that is full, and only for results of more than the 24 bytes that a str
keeps inline. A result of `prefix + x` for many `x`, and the second result from a buffer that
another result already extended, have exact size (CPython's `PyUnicode_Concat` allocation),
so a short result never pins more than Go's growth would give a chain. 1,000,000 appends
take about 30 ms, as in CPython (13 s without the buffer). Under free threading the claim would have to
be a compare-and-swap of the high-water mark from the length of a to the new length, made
before the bytes are written (a thread that loses allocates a new buffer), and `cat` would
become an atomic; the written bytes reach other threads with the new object, as its
fields do.

WTF-8, which Ekuma uses for JavaScript strings, does not fit Python: in Python
`'\ud83d' + '\ude00'` is a two-code-point string distinct from `'\U0001F600'`, and WTF-8
merges the pair on concatenation. In the front end, where there are no objects yet, text that
may hold lone surrogates (string literals in the AST) is generalized UTF-8: UTF-8 that also encodes each
surrogate code point on its own in three bytes (`internal/gutf8`).

Performance choices of the codec and stringlib paths:

- The ASCII scans of the decoders (`find_first_nonascii`) and of max-char detection
  (`ucs1lib_find_max_char`) read a word at a time with the 0x8080.. mask, as CPython's
  ASCII_CHAR_MASK loops of unicodeobject.c and stringlib/find_max_char.h do; Go has no
  unaligned size_t, so the reads are explicit unsafe loads. The searches, copies and case
  mappings of one-byte strs work on such words too. All of them load and store through
  `wordAt`, `halfAt`, `putWord` and `putHalf` (`strsearch.go`), which put the first byte in the
  lowest bits on every machine, which keeps them endian-independent.
- `_PyUnicode_FromUCS1` copies into the object's inline storage (`newStrAlloc` + copy):
  `string(u)` + `newStrData` costs a separate data allocation per piece, so a
  whitespace split paid two allocations per word instead of one.
- `PyUnicodeWriter_WriteStr`/`WriteRepr` format an exact int straight into the writer
  (CPython's `_PyLong_FormatWriter`): writing a temporary str and copying it doubled
  the cost of `repr` of a container of ints.
- Small-method fast paths: the argument-clinic unpack of `bytes.decode` and of the
  `re` match/search methods is skipped when the call has exactly the arguments the
  fast case needs (zero or one positional, no keywords); the generic parser runs
  otherwise.

### The regex engine

`_sre` (`internal/vm/sre.go`, `internal/vm/sre_lib.go`) translates Modules/_sre of
CPython 3.15.3: the state, the compile step and the objects in sre.go, the matching
engine (sre_lib.h, instantiated per character width in C) in sre_lib.go as Go generics
over the code-unit type. Pointers into the string are code-unit indices, pointers into
the pattern are sub-slices of it, and the computed-goto dispatch is a switch whose
cases jump to labelled statements. Performance choices:

- The state of the module is a field of the interpreter, made on first use; the C
  library locale that LOCALE matching reads is an atomic pointer of the run's state.
  Both were weak-keyed global map lookups with a mutex, which cost more than a small
  match.
- The match state must stay on the stack: the exported buffer of a bytes-like input is
  a separate allocation (`state.buffer` is a `*Py_buffer`, nil for a str), because an
  embedded buffer whose address reaches the buffer protocol puts the whole state on
  the heap through Go's escape analysis — and so does a slice over an inline mark
  array, which is why the marks stay a small heap allocation as in C.
- The first context of the data stack — the one every SRE(match) allocates — is a
  field of the state (`data_stack_ctx`); the contexts that DO_JUMP adds are
  individually allocated and kept in `data_stack_ctxs` at their depth, never moving,
  so the reloads of the current context that C does when its single stack block moves
  are unnecessary. The slice is a high-water mark: a pop drops only the depth counter,
  so the pushes and pops of backtracking neither write nor scan slice headers, and
  DO_JUMP reuses the context of its depth inline.
- Repeat contexts come from the match state's pool, as in CPython, instead of one
  allocation per repeat entry.
- A match object with no capture group keeps its two marks inline in the object, as
  the variable part of C's allocation does.
- The literal-prefix scan of SRE(search) is CPython's algorithm (the overlap table for
  longer prefixes) over zero-based window loops, which Go compiles without a bounds
  check per character. A vectorized scan (bytes.IndexByte) was measured and rejected:
  it wins sparse scans but costs one function call per position where hits are dense.

### Numbers and hashing

`int` is an int64 in the value when it fits and a `math/big` integer otherwise. Hashes are
CPython's: integers modulo 2**61-1, `_Py_HashDouble` for floats, xxHash-based tuple hashes,
SipHash-1-3 for str and bytes over their PEP 393 data, keyed as CPython keys it (a random key,
or the LCG of `PYTHONHASHSEED`), so that with the same `PYTHONHASHSEED` a set iterates in the
same order as in CPython. `set` and `frozenset` translate `Objects/setobject.c` (probe
sequence, resizing, dummies) for the same reason; `dict` keeps insertion order.

## Execution

This section follows Ekuma's approach where Go and Python allow it.

- A register-based bytecode. Python-to-Python calls push frames on an interpreter stack of
  their own, not on Go's stack, so recursion depth is bounded and checked
  (`RecursionError`). Loop back-edges (`OpJumpBackward`) and calls check the eval breaker, which
  carries pending calls, signals, scheduled collections and the cancellation of a Run: when the
  `ctx` of `Interpreter.Run` is done, the Run's thread raises `KeyboardInterrupt` at its next
  check and in its blocking waits, which the cancellation wakes as a signal does, and a handler
  that swallows the interrupt raises it again (internal/vm/cancel.go; docs/go-api.md,
  "Cancellation and budgets"). At the checks in the code of asyncio, the interrupt and the
  `MemoryError` of the memory limit wait, as an event loop that they cut in two loses the tasks
  whose handlers it is to run (internal/vm/asyncio_interrupt.go). While a Run has a step budget, a bit of the breaker makes the
  back-edges and the calls of `evalFast` count the steps while the budget has room for them, and
  sends the last one to the driver; past the budget, the Run is cancelled (internal/vm/steps.go). A Run without a
  budget pays nothing for it.
- Generators and coroutines are shallow in Python, as in JavaScript: a suspended generator
  keeps its registers and pc on the heap, as Ekuma's generator does. The generator object has
  64 bytes, and its frame with the registers (up to 71) and the exception state is an allocation
  of its own (`genframe.go`). When the generator finishes, the frame leaves it and serves the
  next generator of the thread, as CPython's allocator gives the memory of a freed one to the
  next, where Go's collector would have to find it: a request of a web framework awaits dozens
  of coroutines. The object is never used again, so nothing depends on who refers to it. A frame
  with a frame object stays with that. A thread keeps at most 16 frames of each of 11 sizes
  (86 KB), cleared, until the next collection.
- A call of a generator, coroutine or async generator function makes the object from the flags
  of the code (`makeGenerator`), without entering the loop. CPython's `RETURN_GENERATOR` is a
  NOP in the code, marked by a flag: a frame that has not started waits at it, starts at the
  instruction after it (`bytecode.FirstTraceable`, C's `_co_firsttraceable`), and raises the
  exception of a `throw()` there, outside every handler of the code. In a generator expression
  the `GET_ITER` (`GET_AITER`) of its outermost iterable comes before it, as in CPython 3.15:
  the call runs that one instruction (`genexpr_get_iter`), the argument `.0` stays the
  iterable, and the iterator has a register of its own.
- `SEND` runs an exact generator or coroutine, and `FOR_ITER` an exact generator, in the
  caller's loop when its frame is not executing, as CPython's `SEND_GEN` and `FOR_ITER_GEN`
  do. The generator's frame is linked behind the caller's and is not an entry frame. A yield
  resumes the caller after the `SEND` or `FOR_ITER` with the value in its register. A return
  continues at the instruction's target (`SEND` keeps the value) without a `StopIteration`.
  An exception unwinds into the caller at the `SEND` or `FOR_ITER`, as from a call. The
  resumption checks the eval breaker where CPython's `RESUME` does: at the start and after a
  plain yield, not after the yield of a `yield from` or an `await`. Subclasses and other
  iterators and awaitables take the full protocol (`gen_send_ex2` or `tp_iternext`).
- `async for` runs an async generator in the caller's loop too. CPython makes an `asend()`
  object for each step, which the program sees only when it asks what a coroutine awaits, and
  wraps each value. Here the register of the awaitable has the async generator itself with a
  mark for the state of that object, which `cr_await`, `throw`, `close` and
  `gc.get_referents` make when they need it (`anextAwaitable`). A yield gives its value to the
  end of the `SEND`, and the end of the generator goes to the end of the loop without a
  `StopAsyncIteration`. With tracing or monitoring on, each step has its object and its events.
- Exceptions unwind through per-code exception tables (CPython 3.11's zero-cost model). The
  compiler records a protected range for each of C's `SETUP_*` blocks, and the innermost range
  that covers an instruction handles it. C's `POP_BLOCK` on a path that leaves a block before
  its end becomes a span the range does not cover. Such a path is the normal completion of an
  except handler, or a `return`, `break` or `continue` that runs the `finally` bodies and
  `__exit__` calls of the blocks it leaves. So an exception raised there goes to the
  enclosing block's handler, as in CPython.
- Calls of exact Python functions use vectorcall-style register slices, not argument tuples.
  Frame structs are values in pointer-stable chunks, and their registers lie in the thread's
  data-stack chunks. A call clears only the fast locals that argument binding left unwritten,
  and a return clears nothing. Before each collection (`gc.collect()`, and once per Go GC cycle
  through the eval breaker) a sweep drops what popped frames, slots above the stack top and
  temporaries dead at a frame's instruction still hold, as CPython's reference counts would
  have. It empties the register for the result of a call that has not returned too, which can
  hold what an earlier call left there. A generator clears its dead temporaries when it suspends.
  Method calls pass the receiver directly where the method was loaded as a bound method, and
  construction of a heap type can enter a Python `__init__` frame directly. Calls outside
  those exact guards take the full protocol. The `TypeError` for an `__init__` that returns
  something other than `None` is raised in the caller, at the call, once `__init__`'s frame is
  gone, as `EXIT_INIT_CHECK` of the `_Py_InitCleanup` shim frame does: `__init__`'s handlers
  do not see it and its frame is not in the traceback.
- CPython's static strings, `&_Py_ID(name)` and `&_Py_STR(name)`, are the fields of `_Py_ID`
  and `_Py_STR` (`internal/vm/zglobal_strings.go`, which `scripts/globalstringsgen` generates
  from the names the package uses): naming one is a load, not a lookup in the table of interned
  strings. Package initialization makes them, and `initStaticTypes` interns them before anything
  else, as `_PyUnicode_InitStaticStrings` does. `TestNoLiteralInterning` rejects the interning
  of a string literal.
- Go code that calls an object passes the arguments in an array that the callee may not keep,
  as C does (the rule of `internal/vm/call.go`). Go cannot see that a callee reached through a
  function pointer keeps nothing, so it moves such an array to the heap. `vectorcallStack`
  calls a Python function, or a method of one, through calls Go can follow, with the caller's
  array; any other callable gets a copy. The call helpers (`PyObject_CallOneArg`,
  `PyObject_VectorcallMethod`, the slot wrappers' `vectorcall_method`, `map`, the call of a
  `functools.partial`) go through it, with C's small stacks where C has them.
- Slices: a slice with no step that is not constant is subscripted with `OpBinarySlice` and
  `OpStoreSlice` (`BINARY_SLICE`/`STORE_SLICE`, `codegen_subscript` and `codegen_augassign`):
  the start and the stop are two consecutive registers that an augmented assignment reads for
  both instructions. An exact list with inline int bounds is sliced without the slice object.
  The eval loop fuses no instruction into its successor unless it performs every register
  write of both (`CHECK_FAST`+`MOVE`, `LOAD_GLOBAL`+`LOAD_NULL`, a comparison and its branch,
  `LOAD_CONST` and the int operation that reads it).
- The eval loop is split as Ekuma's `execFast`/`exec` are. `evalFast` (`internal/vm/ceval_fast.go`)
  is a `//go:noinline` loop over the instructions whose fast paths need no Go call: moves,
  constants, int and float arithmetic, comparisons and branches, cache hits of globals, names
  and attributes, iteration over the built-in iterators listed below, simple Python calls and
  the return. Every other
  opcode is an empty case, so the switch compiles to a jump table. An instruction it cannot
  complete returns to the driver, `_PyEval_EvalFrameDefault`, with none of its effects applied;
  the driver executes that one instruction in full and calls `evalFast` again. Only the frame,
  the pc and the registers cross between them, so Go keeps the loop's state in registers (a call
  in the wrong place makes Go store it before every dispatch; see the calls of C functions
  below). `frame.instrPtr` is written at calls
  and before each slow instruction, not for each fast one.
- Go code that calls Python code (the key of `sorted()`, the function of `map()`, `__hash__` of a
  key, a generator that `sum()` reads) enters the loop through small functions of
  `internal/vm/evalentry.go` and not through the driver, whose Go frame has 1.6 KB: they enter
  `evalFast` and make the RETURN_VALUE or YIELD_VALUE that ends the evaluation. `callExact` pushes
  the frame of a positional call as `OpCallPySimple` does, and `gen_iternext` resumes a generator.
  A few instructions that are one call of Go code (`in`, a subscript, `==`, displays) run there
  too (`entryInstr`). Whatever else `evalFast` leaves goes to the driver, which starts from what
  `evalFast` returned. Pending work, a budget of steps, a trace function and a tool take the
  driver from the start.
- FOR_ITER takes in `evalFast` the step of each built-in iterator whose `tp_iternext` needs no
  Go call: list, range, tuple, dict keys and values, str (Latin-1 characters), bytes,
  bytearray, set and reversed list. A one-byte tag on these types (`fastIterKind` in
  `internal/vm/fastiter.go`; none of them can be subclassed) selects the step through a jump
  table, so an iterator of any other type pays one bounds check on its way to the driver,
  where a chain of type comparisons had cost each step about 1.5 ns. Each step first checks
  for what makes `tp_iternext` raise (a set or dict that changed size, dict keys that changed)
  and for a result that needs an allocation (a str character past Latin-1). It leaves those
  to the driver with the iterator unchanged.
- A for loop that unpacks each item into names (`for k, v in d.items()`, `enumerate`, `zip`)
  never makes the item's tuple, where CPython reuses one. Its `FOR_ITER` gets
  `InstrFlagForIterUnpack` when the code is specialized if the `UNPACK_SEQUENCE` of the iterated
  value comes next. The step writes the items into the registers of the unpacking and skips it.
  In most loops the unpacking writes over the value's own register, and the step leaves the same
  registers behind. In one of ten (302 of 2,863 in CPython's `Lib`) the value is in a temporary
  register beside them, which the step sets to None: no code of the compiler reads it after the
  unpacking (`TestSpecializeRoundTripLibCorpus` checks that with the liveness of the registers),
  and code from marshal that does finds a value there. No step writes a register before it has
  all its items: when the loop ends or an iterator raises, the registers are as they were, which
  the loader's check of the code relies on. Dict items take this step in `evalFast`,
  and so do an `enumerate` and a `zip` of up to three lists, tuples and ranges, by a form of
  their own (below) that such a site gets only if the form can take the steps (`unpackForm`). A
  strict `zip` has the form for two different iterators, and leaves its end to the driver. Over other
  iterators, which may run Python code, an exact `enumerate` and an exact `zip` take the step in
  the driver (`forIterUnpack`). Any other iterator, or an unpacking of the wrong length, takes
  `tp_iternext` and the unpacking, which raise what they raise.
- An instruction whose inline cache is filled takes a form that says what the cache holds, as
  CPython's `specialize.c` rewrites `LOAD_ATTR` to `LOAD_ATTR_INSTANCE_VALUE`: loads and stores
  of attributes, loads of methods and of global names, and `FOR_ITER`
  (`internal/bytecode/runtimeforms.go`). The rules are:
  - The operation of a site is a function of its base operation and its cache entry (`siteOp`),
    and one function writes it (`syncSiteOp`), after every change of an entry's kind. So a form
    proves the kind of the entry and that its type version is not 0, and its case in `evalFast`
    tests only what can change while the entry stays. The forms of `CALL` are older, and their
    cases test the kind.
  - `Op.Base` is the only table from forms to operations. Whatever analyses instructions uses
    it (the liveness of registers does), and marshal, code comparison and the events of
    `sys.monitoring` see base operations only. Marshal data that holds a form is refused.
  - A form that misses leaves to the driver, where it is another name of the base operation:
    the driver tries every entry of the site and fills the cache. A site with several types or
    shapes has a form too if all its entries are of one kind (`attrPolyCache.sites`).
  - The comparisons with their jump (`OpLtIntJump` and the others of `Op.RunsNext`) are the
    only forms that the loader gives, not a cache: every comparison with a fused jump, also one
    with a constant int, starts as the form for two ints of one word, which runs the jump as
    well. The first operands of other types change it to its base operation for good. An
    instrumented code object has none of them, as the jump may have an event of its own.
  - A handler in either loop reads what it needs of the instruction before its first call that
    can run Python code or write a cache: that code can run the same instruction, or drop the
    caches, and change the operation in place.
  - An instruction of `evalFast` that changes the frame, the code, the instructions or the
    registers ends with `goto frames`, not with `continue`: in the loop these are constants,
    which amd64 would otherwise store at each dispatch.
- What compares by identity stays in `evalFast`: `==` and `!=` of None and of instances whose
  `tp_richcompare` is `object_richcompare` (a class that gets an `__eq__` gets another slot
  function), the truth of an object whose type has none of `nb_bool`, `mp_length` and
  `sq_length`, and `in` for a list or tuple of up to 32 items as long as each item is the key or
  surely different from it: ints of one word, None, such instances, and strs of another length,
  kind or hash. An item that could need a comparison sends the whole search to the driver, which
  starts it again; nothing has run by then.
- Specialization happens when a frame first runs a code object (`codeReady`), where CPython
  quickens a code object when it makes it: most of the code that the start-up unmarshals never
  runs. Until then a code object that marshal read keeps the encoding of its instructions and
  positions, and so does one that the compiler made for a function or a class of a module
  (`encode_code`), so that a module takes the same memory whether it comes from its source or from
  its pyc file. A code object itself is 256 bytes, a size class of Go's allocator
  (`TestCodeObjectSizeClass`): what few of them have is in `codeRare` (the exception table and the
  state of `sys.monitoring` and of compiled code), and what is computed when it is needed is in
  `codeLazy`. The names of a code object (`co_names`, then those of its variables) are one array of
  strs without a header (`codenames.go`), where CPython has two tuples: it holds 8 bytes for each
  name, where a tuple takes 40 and 16 for each. The tuple `co_names` is made when a program first
  asks for it, and code objects with equal names get the same one as long as it is in use
  (`namesTuples`, a table of weak pointers of the interpreter), as CPython's compiler merges the
  equal ones of a compilation. orochi's is the same for two compilations as well, and a constant
  that is equal to `co_names` is another object. pyc files hold generic instructions, and `bytecode.Specialize`
  (`internal/bytecode/specialize.go`) rewrites them in place, without
  moving any index, through a table of rules that each have an inverse (constant-operand
  forms, fusion flags, move chains). The code units, marshal and code comparison see the generic
  instructions (`bytecode.Generalize`). Call sites adapt as they run: a `CALL` of a Python
  function (or a bound method of one, whose `self` is unpacked into the argument window) that
  binds each positional argument to a parameter of its own, with nothing else to bind, becomes
  `OpCallPySimple` (CPython's `CALL_PY_EXACT_ARGS`). Whether a call is one is a number in the code
  of the callee (`coExactArgs`), and what else its frame needs is taken from the function of the
  call, so the instruction has no cache and serves all such functions that a site calls, where
  CPython's compares the version of the one function that it has seen. The number is -1 while
  calls enter the compiled code of the function. A callee that has defaults, keyword-only defaults
  or free variables makes the site an `OpCallPyGeneral`, which fills them from the function object
  once its `__defaults__`, `__kwdefaults__` and closure still match what the cache saw
  (`CALL_PY_GENERAL`). A site that was given up for several kinds of callees still gets
  `OpCallPySimple` with the first exact function that it calls. One of `len` becomes `OpCallLen`.
  A `CALL_KW` of the same exact Python function is cached as CPython's `CALL_KW_PY` and stays
  `CALL_KW` (a `CALL` has no register of keyword names). CPython binds the arguments of each
  hit with `initialize_locals`; the cache instead holds the binding that `initialize_locals`
  makes, worked out once for the function and the instruction's tuple of names: the parameter
  of each keyword, with the same guards of `__defaults__`, `__kwdefaults__` and the closure
  as `CALL_PY_GENERAL`, and a hit copies the positional values, the defaults, the keyword-only
  defaults and then the keyword values into the frame. A call that `initialize_locals` would
  bind otherwise (a keyword that is not a parameter's name object, a positional-only
  parameter given as a keyword, `*args` or `**kwargs` in the callee) or reject (a missing
  argument, two values for one parameter) is not cached, so it keeps CPython's errors. The hit
  of a callee without cells is taken in `evalFast`, in the case of `OpCallPySimple`, and the
  driver takes the others: a keyword call of a Python function went from 28 ns to 16
  (CPython 18).
  A `CALL` of a C callable becomes `OpCallNative`: `list.append` on an exact list,
  `isinstance`, `type(x)`, `str(x)` and `tuple(x)` guard the identity of the callable (a
  rebound `isinstance` or a subclass of `list` fails the guard), and the builtin functions
  and the method descriptors of `METH_O`, `METH_NOARGS` and `METH_FASTCALL` (with or without
  keywords) guard the callable's exact type and flags, and a method descriptor also the exact
  type of `self`. A failed guard makes the call generic once; repeated failures restore `CALL`
  for good.
  A `CALL` of a class whose objects are ordinary ones and whose `__init__` is a Python function
  that takes the arguments one by one becomes an `OpCallNative` too (`callInit`): it makes the
  object and pushes the frame of `__init__`, and `evalFast` goes on there. What the call enters
  is kept in the class (`TypeObject.init`, set by `initOfClass` and cleared with the version tag
  of the class) and not in the cache of the site, so a site that calls many classes hits as well
  as a site that calls one. Defaults, keywords, `*args` and a compiled `__init__` stay with the
  driver, which uses the same field. `C(a, b)` that sets two attributes went from 1,386 to 1,130
  instructions (CPython 1,293).
  `o[i]`, `len(o)` and the truth of `o` (`if o`, `not o`), where the class has a `__getitem__`, a
  `__len__` or a `__bool__` in Python, enter it in the same way (`specials.go`), where C calls it
  from the slot function. The class keeps the function too (`specialMethods`, noted by the driver
  when it runs the instruction in full), so these instructions need neither a cache nor a form of
  their own, and a site that has met such a class is as fast as before for lists, dicts and ints.
  The frame has a rule (`frameRule`), which says what its value is for: `evalFast` ends the
  instruction itself for a length of one word, True and False, and the driver for all others,
  among them those that are errors (`specialResult`). To come to the one call of `evalFast`, the
  instruction takes the operation `OpEnterSpecial` for one more trip through the dispatch, and
  `enterSpecialOf` puts its own back before anything else can see it. A `goto` from its case to
  the call moves the spills to the dispatch, a `goto` to the switch, which makes the switch the
  head of a loop, adds a jump to it, and a `continue` in each case adds a store to the dispatch on
  amd64: hence one label, `enterMethod`, for all of them. What an instruction does with its
  operands after the method, as in the text of an error, is done with those that it started with:
  a write through `f_locals` keeps them in the frame object first (`keepOperands`).
  `evalFast` makes calls from one place only, the case of `OpCallNative`: the calls of C
  functions (`callNativeRun`, and `callNativeFast` for the kinds that run less). Go has no
  callee-saved registers, so every value that is live across a call is stored before it and
  loaded after it, and `evalFast`'s loop state is live across every call it makes. Where the
  stores go is the point: Go puts the store of a value in the block that dominates all of that
  value's loads. With the call sites inside one case that block is the case, and the stores
  run only when the case calls. A second call site in another case (a cold path of
  `OpCallLen` was enough) moves them to the dispatch of every instruction: eight stores before
  each dispatch jump, `range_loop10` +21%, `call_f1` +17%, `attr_instance` +14%. It makes no difference whether the call is a plain
  `go:noinline` function, a `go:nosplit` one or a call through a function value. A call
  at the end of the function (`return f(...)`) has nothing live across it and costs no stores,
  but it leaves `evalFast` for good and the driver enters it again, which is what the driver's
  own round trip costs. Any other call that `evalFast` should make belongs in the `OpCallNative`
  case, or in a block that a `goto` from that case and from the others reaches (checked in the
  generated code: the stores stay in that block), and `TestEvalFastMachineCode`
  (`evalfast_asm_test.go`) checks the machine code for it. The test disassembles `evalFast`
  with `go tool objdump` (from a `go test -c` build of the package, since `go test` links
  its binary without a symbol table), cuts the code into basic blocks, and takes the code
  that runs on the way from the loop into each indirect jump that is reachable from the entry
  (the jump table of the opcode switch; the code of the entry runs once and does not count). It
  fails when that code holds more stack stores (stores addressed from SP) than the architecture's
  budget, with the stores listed with their source lines, and when any call that can return
  (not a panic, the stack check or the write barrier) is made from outside the `OpCallNative`
  case, whose lines it finds in `ceval_fast.go`. The budget is 0 on arm64, where the second
  call site of a cold path in `OpCallLen` brings eight stores, and 2 on amd64, which has fewer
  registers: the pc and its byte offset, which every instruction changes. The frame, its
  registers, the code and the instructions change with a call and a return only. An instruction
  that changes them does not `continue` but goes back to the label `frames` before the loop, so
  in the loop they are constants, and amd64 stores them once at the label (seven values) and not
  at each dispatch, as it did when they were variables of the loop. The test
  skips on other architectures, in race, coverage, msan, asan and framestress builds and when
  inlining is off, where the code differs, and without the go tool. `OROCHI_EVALFAST_BINARY`
  and `OROCHI_EVALFAST_GOARCH` point it at the test binary of another architecture
  (`GOARCH=amd64 go test -c`), so that one machine can check both.
  The width of the call matters as much as its number. With the instruction, its cache, `pc`, the
  registers as a slice, the first argument, the argument count and a flag (eleven words) the loop
  state of `evalFast` got the registers that those arguments do not want, and Go made three more
  register moves in the integer add and subtract (`01_loop_arithmetic` +2-3%) and stored the
  values that it held in R16 and R17 around the write barrier of every register store, which
  clobbers them; with a frame of 288 bytes and three instructions more at entry `range_loop10` was
  +4%. Now the call is `callNativeRun(ts, frame, pc, in, c)`: the callee takes the registers from
  `frame.localsplus`, returns `ts` (an argument that stays live across a call is stored at every
  entry of `evalFast`: 2.5% of `range_loop10`), and after the call `evalFast` reads `regs` and
  `code` from the frame again, so that only `pc`, `frame` and the pointer of `instrs` are stored
  across it; the length of `instrs` is dead in the loop (`OpCheckFast` uses `len(code.code)`),
  which also frees a register. The frame is 128 bytes, the entry the one of the build without the
  call, and the integer cases have the same instructions. Check any change to the call by
  comparing the assembly of `evalFast` before and after (`go tool objdump -s 'vm.evalFast$'`): the
  instructions of each case, the stack stores and the register moves. The guards of the five kinds
  are written twice, in `callNativeRun` and in `callNativeGuard` (the dry run), and must agree:
  `TestNativeCallGuardsAgree` applies builtin functions, method descriptors, stubs of every flag
  combination and other callables to many register shapes and compares the two copies with a table
  of CPython's guards (removing any one condition from either copy fails it). A
  call of a C function that raises makes `evalFast` return `evalFastFailed` as the pc and the
  driver unwinds from `frame.instrPtr`; a guard that fails returns to the driver as any other
  instruction `evalFast` cannot complete, and the driver keeps the slow paths of these call sites
  (the miss of `OpCallPySimple`, filling a cache for a C callable) in
  `go:noinline` functions (`callPySimpleMiss`, `fillEmptyCallSite`, `driveNativeCall`): the same
  code inline grew the driver's frame by 144 bytes and slowed loops, integer arithmetic and
  attribute loads by 5-15 percent. The sweep before each collection drops the caches'
  references to the functions, so a cache never keeps one alive. A `CALL_FUNCTION_EX` of an
  exact Python function that is not a generator or coroutine function enters the callee's frame
  in the same loop (no nested evaluation), and a call with a lone `*args` passes the object as
  it is and lets the instruction make the tuple, as CPython compiles it.
- `LOAD_NAME` with the locals being the globals reads one dict once only when it is an exact
  `dict`; a dict subclass takes `_PyEval_LoadName` (its `__getitem__` is the locals' lookup,
  and the globals' is not).
- Exact containers are probed without a call in `evalFast`: `d[k]`, `k in d`, `d[k] = v` and the
  `MAP_ADD` of a comprehension for an exact dict (keys that are small non-negative ints, or
  exact strs of a unicode-keys table of up to 128 slots, compared by identity or by hash, length
  and a bounded byte loop), `x in s` for an exact set or frozenset (keys as for a dict, and
  those that hash and compare by identity: types, functions, instances of a class without
  `__eq__`), `s[i]` for a Latin-1 str, `LIST_APPEND` on an exact list with room (`allocated >
  len`), and `SET_ADD` of an int or a str. A new key goes in only while the table has a free
  entry (one made by `new_keys_room` may have none though `dkUsable` is not 0) and holds no
  deleted one, whose place `find_empty_slot` and `set_add_entry` would give to the new key: the
  order of the entries of one hash, which a later lookup compares one by one, stays CPython's.
  The insertion into a dict is one block (`insertKey`) that reads the operands again, so that
  the probes keep few values: more than the registers hold are stored for every change of the
  frame. Anything else (a miss that needs a resize, a key of another type, an entry of equal
  hash that is not an int) returns to the driver with no effect. A dict subclass gets the same
  probes when its slot for the operation is dict's (`mp_subscript` is `dict_subscript`,
  `sq_contains` is `PyDict_Contains`, `mp_ass_subscript` is `dict_ass_sub`): lookups in
  `defaultdict`, `OrderedDict`, `Counter` and a subclass that does not define `__getitem__`,
  membership in `defaultdict` and `OrderedDict`, and stores to `defaultdict` and a subclass that
  defines neither `__setitem__` nor `__delitem__`. A hit gives what the slot would, and a miss,
  which calls `__missing__`, is the driver's. CPython specializes these instructions for an
  exact dict only, and a subclass goes through the generic instruction to the same slot, which
  costs CPython little; the round trip to the driver made orochi's lookups in a `defaultdict` or
  an `OrderedDict` 2 to 3 times as slow as CPython's. `internal/vm/dictfast.go` has the same
  probes as ordinary Go functions for the driver and the C-level lookups: `dictProbe` (a generic
  over the four index widths), `dictSetFast` (insert or replace an int or exact-str key when no
  resize is needed) and `setAddFast`. The probe of a set has two loops, one for ints and one for
  the other keys: a string comparison in the loop for ints made the ints' probe longer.
- An `array.array` of numbers is indexed in `evalFast` too: the read of an item of every type
  code but `Q`, `L`, `e`, `u`, `w` and the complex ones, and the store of a float in a `d` array
  or of an int that fits in a `q`, `l`, `i` or `B` array. So is the store in a `bytearray` that
  has memory of its own. What raises (an index out of range, a value that does not fit) and a
  subclass that defines `__getitem__` or `__setitem__` are the driver's. These tests come after
  those for lists, tuples and dicts, where the instruction went to the driver before.
- The table of a dict has one of two kinds of entries, as in C: `PyDictUnicodeEntry` (24 bytes: the
  key's object and the value) while all keys are exact strs, else `PyDictKeyEntry` (32: the hash,
  or the number that a key held in a value is, and then a `PyDictUnicodeEntry`). So a cache that
  holds the address of an entry reads the value without looking at the kind, and only what goes
  from one entry to the next has to know it (`slot`, `dictKeysSlots`). `PyDictKeysObject` has
  the address of the entries and their number (`dkRoom`), from which `DK_ENTRIES` and
  `DK_UNICODE_ENTRIES` make a slice with its bounds checks; `generalEntryAt` and
  `unicodeEntryAt` check nothing and take indices of the same table only. The counts have 32
  bits: past 2**32 slots a dict raises `MemoryError`.
- A small dict keys object (8, 16 and 32 slots) is one Go allocation with its indices and
  entries (`dictKeysWith`), and a tuple of 1 to 16 items one allocation with its items
  (`tupleWith`), also one read from a code object's file. A Go allocation costs
  13 ns for 64 bytes and 50 for 256 with pointers, so the number of allocations, not their
  size, is what an object's creation costs. A list is not given the same treatment: its items
  must be replaceable by a growth that follows CPython's `allocated` (visible in
  `sys.getsizeof`), which is why `[x for x in ...]` stays at 2x.
- `sorted()` and `list.sort` keep one `MergeState` (about 9 KB) per thread (`ts.sortState`) and
  clear exactly the slots a sort used before returning it, so no sort keeps an object alive
  (`TestSortKeepsNothingAliveSameAsCPython`); allocating the state for each sort had been two
  thirds of a sort of ten items. `sorted()` calls `list_sort` on its fresh list directly, as
  nothing can replace `sort` on an exact list.
- A sort of 16 or more ints, floats, strs, or tuples of these, in no order, does not compare them
  in pairs: `internal/vm/listsort_words.go` turns the keys into words of 64 bits with the same
  order and sorts these, by their digits when there are many. A stable sort has one result,
  whatever the way to it, and no comparison of these keys runs Python code. A few neighbours tell
  whether the list is in some order already; that one, and all other keys, go to C's merge sort.
  On an Apple M4 Max 100,000 random ints take 0.4 ms (CPython: 8.6), strs of up to eight characters
  1.7 ms (12), pairs of a str and an int 1.9 ms (21).
- In a comprehension copy propagation drops the register copy before `ListAppend`, `SetAdd` and
  `MapAdd`, which only read their operands (`copyScalarReadFields`).
- `LOAD_SUPER_ATTR` follows CPython's specializations: when the global `super` is the built-in
  type and the class is a type, the attribute comes from `_PySuper_Lookup` with no super object
  and, for a method, no bound method (`loadSuperAttr` in `internal/vm/superobject.go`). The
  compiler loads the class and the first parameter as `load_args_for_super` does (the
  parameter by its name, so a deleted one raises `UnboundLocalError` and a cell is read as a
  cell) and does not compile `super().__class__` this way, as CPython does not. The liveness
  analysis reads all three registers of the instruction in both forms. A zero-argument call in
  a function whose first parameter is a cell, or with no positional parameter, takes the
  general call. The driver cases of `LOAD_SUPER_ATTR`, `BUILD_TUPLE` and `BUILD_LIST` are
  calls of `go:noinline` functions: the inline code grew the driver's frame.
- An instruction whose result goes to a local variable writes the variable itself, without a
  temporary and a Move behind it (`storesResult` in `internal/bytecode/storevar.go` has the
  operations, `storeResults` of the compiler's flow graph the conditions). Each of them writes
  its register A last, once it has succeeded: a handler, a signal handler, a callback and
  `f_locals` find the old value until then. The periodic check at the end of a call and the
  `BRANCH_LEFT` callbacks of a loop come before the store, as they come before CPython's
  `STORE_FAST`; the result waits in `heldResults` meanwhile, where the scan for the exports of a
  buffer finds it. The `STORE_FAST` stays visible: it has a position of its own behind those of the
  instructions (`Code.Positions`), a code unit in `co_code`, an offset for `f_lasti` and
  `tb_lasti`, and an `INSTRUCTION` event, for which the frame object keeps the old value of the
  variable (`fKept`).
- One thread runs Python code of an interpreter at a time (a GIL with an eval breaker). The
  source of parallelism is many interpreters on goroutines, as with Ekuma's VMs and
  `concurrent.interpreters` (PEP 734): the Go embedding API opens interpreters that run in
  parallel (see below), and Python code makes subinterpreters with GILs of their own
  (`_interpreters`, `_interpqueues`, `_interpchannels`).
- A build tag that checks bytecode generation and execution, as Ekuma's `ekumavalidate` does, is
  not implemented.
- Lifetimes: a register keeps its value until it is overwritten or the frame ends, where
  CPython releases a stack entry as soon as an instruction consumes it. Objects are freed by
  Go's collector either way, so what can differ is reachability. The compiler narrows
  that difference: copy propagation removes redundant register copies, and a flow-sensitive
  liveness pass compacts temporary registers whose lifetimes do not overlap
  (`internal/bytecode/regcompact.go`). A dead temporary is therefore overwritten sooner,
  often within the same frame, but Python code must still not depend on collector timing.
  The pass shares registers inside the ranges that handlers protect too: a write there ends
  the old value's life on the paths that leave the instruction normally, a register that a
  handler reads stays live through the whole range it protects (the handler sees the old
  value when the instruction raises before its write), and the registers that the edge into
  a handler writes the exception and lasti to are kept apart from what is live at the
  handler. A generator's and a coroutine's whole body is such a range (the handler that turns
  a `StopIteration` into a `RuntimeError`); when a protected write killed nothing, no two
  temporaries there shared a register, and `return await f(n - 1) + await f(n - 2)` had 20
  temporaries where it now has 4, so each coroutine of it was a Go allocation of 576 bytes
  instead of 320.
  One lifetime the compiler keeps as CPython's stack does: a `for` loop's iterator counts as
  used by every instruction of the body (the instructions between its `ForIter` and the
  `ForIter`'s exit), so a body that ends in `break`, `return` or `raise` and never reaches
  the `ForIter` again still has the iterator in its register, and the register compactor
  never gives it to a temporary. Without that an object that only the iterator holds was
  freed inside the body, and a bytearray that `re.finditer` scans could be resized there
  (`BufferError` in CPython).
- The pace of the collector (`internal/vm/gcpace.go`): the `orochi` command and compiled programs
  set Go's percentage (`GOGC`) after each collection anew, unless the environment sets `GOGC`. A
  collection takes time from the computing thread although Go marks on other threads, because each
  store of a pointer goes through the write barrier while Go marks, and the evaluation loop stores
  one with each result. On an M-series Mac with 14 processors this is about 0.1 ms for each MB of
  live heap, as a mean over 16 benchmark programs, and less for simple work: 0.5 ms at 10 MB and
  1 ms at 50 MB for calls and arithmetic, half of the time that Go marks.
  So the room for garbage grows with the square root of the bytes that the program
  allocates per second, with the power 3/4 of the live heap, and when there are few processors. It is
  half of the live heap at least and five times at most, and the first collection comes at 20 MB,
  so that a short program has none. One constant, `gcPercentUsual`, trades memory for time. It is
  200. Measured over 20 programs of pyperformance on the same Mac, against a fixed percentage of
  500 (geometric means; the slowest program is sympy each time):

  | `gcPercentUsual` | time | peak memory | slowest program |
  |---|---|---|---|
  | 250 | 1.005 | 0.77 | 1.04 |
  | 200 | 1.013 | 0.68 | 1.05 |
  | 150 | 1.024 | 0.58 | 1.06 |

  `orochi.serve` has a fixed percentage of 200: how fast a server allocates depends on its clients.
  Embedders keep their own setting. The large arrays of
  the compressors, which hold no pointers and cost the collector nothing to mark, do not count:
  after each collection the percentage is set so that the goal is their size and what the rest
  would have without them. Otherwise the 768 MB of a zstd compressor of level 22 would let the
  heap grow to 4.6 GB.
### Finalization

Finalization (PEP 442), `internal/vm/finalize.go`. Go has no reference counts, so nothing says
when an object dies. orochi uses Go's two mechanisms, finalizers and cleanups, together with a
finalization of the live objects at exit. `tp_finalize` runs in three places:

- When Go's collector finds a registered object unreachable. A registered object has a Go
  finalizer (`runtime.SetFinalizer`), which runs on Go's own goroutine and so never runs Python:
  it puts the object on the interpreter's queue and sets the eval breaker's
  scheduled-collection bit on every thread state (a thread that takes the GIL while the queue
  is not empty sets it too). The thread that next reaches a safe point (`_Py_HandlePending`,
  where the weak reference callbacks run) calls `tp_finalize` of what the queue holds, the
  oldest object first, once at a time (a finalizer that reaches the eval breaker does not run
  the next one inside itself). `gc.collect()` runs Go's collector, waits until Go has queued
  the finalizers and cleanups of what it found (a second at most), runs the queue, and collects
  again as long as finalizers ran (an object that held another with a finalizer, a weak
  reference whose referent was finalized), so after it returns `__del__` has run for what the
  program dropped, as `support.gc_collect()` followed by a check expects. The `evalFast` fast
  path is untouched.
  Go's collector runs when the program allocates, and a program that waits does not: a socket
  that it dropped would stay open while it waits, and the wait would never end when it is for
  what the other end does then. So a run with signal handlers (the `orochi` command) collects
  when it is idle (`internal/vm/idlegc.go`): when nobody holds the GIL for 100 ms, Go's collector
  runs on a goroutine, and if it queued something, the wait of the main thread runs the queue and
  goes on (`signal_wake`). It costs a program that
  does not release the GIL nothing. Between two such collections there is 50 times the CPU
  time that one takes on all processors, and up to 10 s when they find nothing, until the program opens
  a socket, a pipe or a file to write. The goroutine does not run the finalizers
  itself: they would find a thread that the program does not know.
  An embedded run has no such wait. While it has a socket, a pipe, a file with data or a lock of a
  database open, the goroutine collects too, and closes on a thread state of its own what needs no
  Python code for that. All embedded runs of a process together have a hundredth of the time for these
  collections, and one counts for every run that has been waiting since before it began, so that a
  few are enough however many wait. Another one follows when something was closed: Go finds what an
  object holds only after the finalizer of that object, and what a collection of the host found need
  not be what the program waits for.
  A program can also look at what it dropped: the session of an object mapper keeps a state for each
  object by a weak reference whose callback removes it, and walks over all states at each commit. So
  there is a collection when the objects that such callbacks watch and that are new since the last
  one are 250 at least, and as many as were there before (`internal/vm/weakrefgc.go`). The command
  gives these collections a sixth of the time, all embedding interpreters of a process together a
  hundredth. In the command there is one also when 10,000 such objects are new and the heap has
  doubled since the last collection: that bounds the memory of a program that makes them quickly,
  whose collections would take longer, and so come later, each time. The program waits for them while
  its live heap is at most 64 MB: Go keeps an object for another collection when a weak reference to
  it is read during the marking.
- At the end of the run (`Py_FinalizeEx`, so the `orochi` command's exit and
  `Interpreter.Close`): every object that is registered and still alive is finalized, as
  CPython's module teardown finalizes the objects it drops. A registry of weak pointers holds
  them. The objects made while the modules are alive are finalized in `finalize_modules`, after
  `sys.path`, `sys.meta_path`, `sys.argv` and the like were set to None and `sys.stdout` to the
  stream of the start-up, as in CPython. So a finalizer can use the modules that are loaded and
  cannot import another. The order is oldest first, then the io objects, newest first, but a file
  object always before the ones it holds: a BZ2File before the file that it compresses into,
  whichever is older. Of two file objects over one raw stream or descriptor the one with data goes
  first, here and in the queue of a collection (`internal/vm/finalize_writers.go`): the other one
  closes the stream. An object whose memoryview is still alive gets its `__del__` first and its
  `__release_buffer__` after it. This is the order of CPython in a program that defines a function or a
  class: the program's names are then in a cycle, and the collector calls every `__del__` before it
  releases a view. Without one CPython drops the names one by one and releases the view first.
  What is left once the interpreter is cleared (the standard streams, objects
  that finalizers made) is finalized after it. A file that was written and never closed is flushed,
  and with `-X dev` or `-W` it warns `unclosed file` (as `<sys>:0:` at exit). What a frame of a
  daemon thread still holds is not finalized, as in CPython, where such a thread never ends, except
  that a file that the thread holds and is not using is flushed
  (`internal/vm/finalize_order.go`).
  When such a thread is in a finalizer or in the callback of a weak reference that does not end, what
  waits behind it in the queue runs in the main thread.
  This is what finalizes an object in a reference cycle. The collections of the finalization
  (the two of `finalize_modules`, the one of `finalize_interp_clear`, and the rounds that follow
  finalizers) run Go's collector only while it can change what the program sees: while it can
  find something that then runs code (a registered object that is alive and still has its Go
  finalizer, so not finalized, not closed, not a finished generator; a weak reference with a
  callback whose referent Go has not collected; a release whose object Go has not collected), or
  while an audit hook or `-v` can see which modules the first collection of `finalize_modules`
  leaves alive. The standard streams that `sys` still holds are not counted: no collection finds
  them before `sys` is cleared, and the finalizers of the streams that the start-up makes run no
  code of the program. Nor is an object whose finalizer does nothing that a program can see, as
  the object is now (`registerFinalizerIdle`): one that is closed or has ended, such as an event
  loop, a Popen, a ZipFile or a temporary file, and, while the filters ignore every ResourceWarning,
  one that its finalizer only closes: a file with nothing to write, a socket, a database connection.
  To find that out runs no code of the program, not even the `__eq__` of a key in a dict.
  The same holds for the callback by which a dropped ThreadPoolExecutor wakes its threads, which are
  gone by then, and for those of `weakref.finalize`, which call nothing once weakref's exit function
  has run. The statements and cursors of sqlite3 count while they hold a lock. While a coroutine that
  nobody awaited, a pending task or a future with an exception is left, all of these count, so that
  the messages come before the modules go. Otherwise the collections leave the memory to Go: a
  collection walks over the heap of the process, and the heap of a host that closes interpreters
  can be large. At the exit of `orochi -c pass`, two Go collections run where six did (the manual
  one of `Py_FinalizeEx`, for the weak reference callbacks of the import locks, and the one that
  finalizes the streams).
- Nowhere else: an object's `tp_finalize` runs at most once (`gc.is_finalized(obj)` is true
  after it; the flag is a weak-keyed set, as `Object` has no header bits), and an object that
  its finalizer resurrects is not finalized again when it dies a second time.
Registered: instances of a class that defines `__del__` (a type's `tp_finalize` is
`slot_tp_finalize`; the instance is registered when it is made, so a `__del__` added to a
class later does not apply to instances that already exist); io objects (FileIO, Buffered*,
TextIOWrapper, and the Python subclasses of any io class, but not an exact BytesIO or StringIO,
which hold memory only), whose `iobase_finalize` closes the file with CPython's ResourceWarning,
and sockets (`sock_finalize`); a file or socket that is closed explicitly takes its Go
finalizer off, so closing a file costs one removal; generators, coroutines and async
generators, but only those with a yield that a handler other than the generator's own covers (a
`try`, a `with`, an `except`: closing the generator runs code there), and every async
generator, as its finalizer hook (`sys.set_asyncgen_hooks`) is called, once its first
`__anext__`, `asend`, `athrow` or `aclose` initializes its hooks (before that it has not started
and has no hook, and finalizing it does nothing). Generators and coroutines are registered at
the first collection that they are alive at, and until then a list holds them (see "Reports about
asynchronous objects" below). Not registered: other generators, and other coroutines once they
have started; a generator or coroutine suspended in a `yield from` or `await` of an object that
is not a generator (an iterator with a `close()`), whose `close()` CPython calls;
`select.kqueue` objects.
Reports about asynchronous objects (`internal/vm/finalize_asyncio.go`): `coroutine ... was never
awaited` (also for the `asend()`, `athrow()` and `aclose()` of async generators),
`Task was destroyed but it is pending!` and `Future exception was never retrieved`. A Go finalizer
for every coroutine slows the `coroutines` benchmark 2.8 times, so the objects are tracked in two
steps:
- A new object is young: a list holds it with an ordinary pointer, which costs a store. A
  coroutine that is awaited at once (`await f()`, or `c = f()` and then `await c`) is not listed
  at all, and a task leaves the list when it finishes.
- A collection of Go's, or `gc.collect()`, ends the youth of the objects that are unfinished. An
  awaitable that has not started gets a Go finalizer. A coroutine that has not started, a task and
  a future get a weak pointer and a record of what the message shows, without the references that
  lead back to the object: a waiting task is always part of a cycle (its future calls it back), a
  coroutine often is (`self.c = self.run()`), and Go never frees a cycle that contains a
  finalizer. When the weak pointer is cleared the message is made with a stand-in, an object built
  from the record. What starts or closes the coroutine drops its record (the frame state
  `FRAME_CREATED_RECORDED` leads there), and a step of the task makes it young again, so a record
  is never out of date. A future that a collection finds alive keeps its record only while it is one of
  the newest 256 such futures; an older one is reported if it is alive at exit.
- The coroutines that a waiting task runs have a Go finalizer only while one of them is suspended
  inside a `try` or `with` of the program, so that Go frees the task's cycle otherwise. The
  waits of asyncio itself (`sleep()`, `Queue.get()`, `Event.wait()`, `Lock.acquire()` and others:
  `asyncioWaits`) have handlers that nobody can see run when the task is dead, and count as
  outside.
- A coroutine that an expression statement makes and drops (`f()` for `await f()`) is reported at
  that statement, as CPython does: the instructions after the call show that nothing reads its
  result.
- What is alive at exit is finalized itself, without stand-ins.
- Young objects are alive in the first collection that finds them, with all they refer to, and
  that collection sets the size of the heap at the next one. The unwinding (below) bounds this too.
- When there are more than 1,000 such objects and orochi paces the collector, not every collection
  ends in a pass over them, which would take longer than the collection: there is one when those
  made since the last one are four times as many as those that two passes have found alive, when
  the program has allocated 4 KB for each of them all, or half of what the memory limit
  (`GOMEMLIMIT`) leaves when this is less, or when something asked for the collection (`passDue`).
  The size of the heap cannot say when: young objects count in it with all that they refer to,
  dead or not.

Memory that waits for finalizers (`internal/vm/finalize_unwind.go`): Go frees an object with a
finalizer, and all that it refers to, only after the finalizer has run, so a payload under `k` such
objects that refer to each other survives `k` collections. If it is the share `f` of what the
program allocates, and the heap may grow by `g` (GOGC / 100) times its live part between
collections, the live heap multiplies with each collection when `f*g*k > 1`: with `g` = 5, the
most that the command has, one object with a `__del__` and a large attribute is enough, and so are
the streams of asyncio over TLS.
So when the finalizers that a collection queued have run and the live heap is 64 MB or more and
twice the base (what the last unwinding left, or the smaller heap that a collection found since),
orochi starts the next collection at once, and goes on as long as a collection still finds objects
that are older than the start (50 times at most, as `gc.collect()`). The program goes on meanwhile,
unless it makes garbage faster than these collections free it: then the thread waits for one with
the GIL, and signals, other threads and the end of a `Run` have their turn before the next.

A program pays about `k + 1` markings each time its live heap doubles, and nothing when its
collections queue no finalizers. Two rules keep it so when the heap is in use and not garbage. An
object that the program drops during the unwinding looks like part of a chain, so after 8
collections that made the heap less than a quarter smaller, it goes on only while each finds many
objects (a quarter of what the collection before the unwinding found). And after an unwinding that
freed less than an eighth of the heap, no other one starts for 50 times as long as it took, unless
the heap gets a quarter larger than what it left.

An embedded interpreter does the same, one unwinding at a time for all interpreters of the process.
It goes on when the interpreters whose finalizers a collection queued have run them, or without
those that have run none for 100 ms, whose garbage then does not count in the base. The host's GOGC
is never changed. The collection of an idle run (`idlegc.go`) and the unwinding do not start
collections against each other: the idle timer waits while a collection of an unwinding runs, and
then wakes the main thread for the finalizers that it queued.

The differences that a program sees: the report comes at a collection or at exit; a stand-in has
another identity, no callbacks, no context, and frames without local variables; and a pending task
that waits inside a `try` or `with` of the program is reported only at exit, and keeps its memory
until then, as its coroutine has a Go finalizer and is part of the task's cycle. A program that
allocates little waits for the collections that Go forces every two minutes: the first ends the
youth of an object, the second finds it dead.
Cost, in instructions of whole programs without collections (2026-12-22): creating and awaiting
tasks 2% fewer than before the reports, a tree of `gather()` 2% fewer, `asyncio.sleep(0)` in tasks
6% fewer and `contextlib.contextmanager` 18% fewer (their generators had a Go finalizer each),
`await f()` the same. A coroutine that is stored and awaited later costs about 60 instructions
more, 2 to 3% of a loop that does nothing else.
Releases without a finalizer: an object whose `tp_dealloc` frees a resource but which has no
`tp_finalize` (the statements, cursors and Blobs of `_sqlite3`) gets a Go cleanup
(`runtime.AddCleanup`) over a cell that holds the resource and not the object, so the object
is freed as usual, cycles included. The cleanup queues the release on the same queue, where
it runs with the GIL after the finalizers of its batch; a sqlite3 Connection has
`tp_finalize` and is registered.
What the program dropped and still looks for (`internal/vm/dropped.go`): after
`open(path, 'w').write(text)` the text is in the buffer of a file object that nothing refers to.
CPython has closed the file by then. Here a program that reads the file next would find it empty,
without an error. So the calls that can see the difference first look for an object that may be
dropped and holds data, and collect garbage when there is one:
- Opening a file, reading, writing, `stat`, `truncate`, `utime` and `mmap` look for the file
  objects that write the same file. The interpreter keeps those by device and inode.
- Starting a process, sending a signal, `os._exit` and `exec` look at all of them.
- The methods of a `BytesIO` and of a buffered file look for an object of a class with a finalizer
  that has the file as an attribute (a `GzipFile`, a `ZipFile`).
- Opening a file or a database looks for a shelf or a `dbm.dumb` database with changes.
- Closing a connection of `sqlite3` looks for a suspended generator that has one of its cursors, with
  rows left to fetch, as a variable: a `with closing(cursor)` in it would raise an error later.
- A call that finds no file descriptor left (`EMFILE`, `ENFILE`) and an `flock` that would wait
  collect too, and try once more.

An object may be dropped when Go has cleared the weak pointer to it, or when it holds data and is no
variable of the running functions nor a global of their modules. The call runs the finalizers that
run no Python code, and of the others those of the objects that it needs: a file object of the file,
an object that has it as an attribute, or one that refers to such an object, found with the traversal
of `gc.get_referents`. A `__del__` that sleeps and has nothing to do with the file waits for a safe
point. (A call that needs a lock or a descriptor, which any object may have, runs all, but collects
before it goes on after a slow one.) Threads take the finalizers from one list, one at a time. When
another thread runs one that the call needs, the call waits for it for half a second, longer when the
threads get few turns, and less each time that it has waited for the same one in vain. Two threads
that wait for each other so go on at once. A finalizer that closes a stream which one in another
thread is writing to runs after that one. A run of the queue passes it over, and the end of the other
one schedules the next run.

What the collections cost is bounded (`collectBudget`). Those that find nothing get 20 ms and then
a fiftieth of the time that passes. Where the call would otherwise fail or wait they get 200 ms and
a fifth. The first collection for each object is always allowed, so a program that writes a file,
drops it and reads it sees its data. An object that this collection finds alive, as the program
keeps it, has the budget only. What a file object of C holds needs no collection. Such calls get 20
ms and a hundredth, whatever they find, and the CPU time of all processors counts for them, which
is many times the duration. The time that a collection waits for a processor on a busy machine does
not count (`collectcost.go`). When that is used up, or when more than 64 MiB of the Go heap are
alive, orochi writes the buffer to the file, whether the object is dropped or not
(`fileWriter.flush`). A program can then see data of a live file object earlier than in CPython.
For the other objects a call can miss one when the budget is used up. In a program that closes its
files the cost is a map entry for each file opened for writing and a look at an empty map for the
other calls.

The finalizers that such a call runs may be Python code. That does not run inside another finalizer, with the lock of a buffered file, or before
the handler of a signal that has arrived. There only those of sockets and of file objects of C run,
and the others wait for the next safe point.

At a safe point one thread at a time runs what is queued, oldest first. The others meanwhile run what
needs no Python code. With reference counts the thread that drops an object waits for its `__del__`.
The nearest to that thread is the one that made the object. So a thread also runs the finalizers of its
own objects while another one has the queue, and one that has run a slow finalizer (20 ms) of an object
of another thread leaves the queue to the others for as long as that took (`handOver`), when one of
them waits for the GIL.

While all threads wait, Go does not collect, and the peer of a dropped socket or pipe would wait for
its end for ever. So the `orochi` command collects 100 ms after the program began to wait, and wakes
the main thread for the finalizers (`internal/vm/idlegc.go`). When that thread waits in the read of
a buffered file, the finalizers in Python code run there too, except those of an object that has a
buffered file in use as an attribute. The interpreter of an embedding program has no signals, so
nothing can wake its threads. It collects when it waits only while a socket, a file object that
writes or a cursor with a lock is open that the program may have dropped. A goroutine then closes
what Go has found, without running Python code. The interpreters of a process share a budget for
this, 20 ms and then a hundredth of the time. A program that closes what it opens has no such
collections, and none run while nothing happens in the program. When a program wakes up again and
again, the time to the next collection doubles after each one that finds nothing, up to 10 s or 200
times the CPU time of the collection, until the program opens something. So a socket that a server
dropped long after it was opened can stay open for that long.

Not covered: a program that is killed, a `ZipFile` that is closed after the handle of its
`open(name, 'w')` was dropped (a `ValueError`), and, in an embedding program, what only a finalizer
in Python code closes while all threads wait.

The same for `_sqlite3` (`internal/vm/sqlite3dropped.go`): a cursor that the program dropped with
rows left has a statement that is not done. It keeps a lock and, in WAL mode, an old snapshot. A
dropped Blob keeps what it wrote uncommitted. The module keeps weak pointers to the cursors with rows
left and to the Blobs. When a statement fails for a lock while one of them may be dropped, orochi
collects and runs it again. The first try does not wait for the connection's timeout. Before a
statement that starts a read, it compares the header of the wal-index with that of the connection's
snapshot, and collects when a dropped cursor keeps an old one. Closing a connection finalizes the
statements of all its cursors, so SQLite closes the database at once. A transaction that begins while
the connection has a dropped cursor keeps the read lock of that cursor until it ends.
How this differs from CPython:
- An object with a finalizer that is part of a reference cycle (a `__del__` instance that
  refers to itself, a generator whose frame refers to an object that refers to the generator, a
  pending task and its coroutine that waits inside a `try`) is never freed by Go
  (`runtime.SetFinalizer`: "a cycle that includes a block with a finalizer is not collected"), so
  its finalizer does not run before the end of the run, where the exit pass finalizes it, and its
  memory stays until then. CPython 3.4 and later finalize and free such cycles. `runtime.AddCleanup` over state kept apart from
  the object is no way out: the state would hold what the object holds, so the cycle would keep
  the cleanup's argument alive just as well. The CPython tests that make such cycles
  (test_finalization's `SelfCycleFinalizationTest` and `CycleChainFinalizationTest`, test_gc's
  `test_resurrection_*`, `DEBUG_SAVEALL`'s `gc.garbage`) fail for this reason. `gc.garbage`
  stays empty and `gc.collect()` returns 0. Without a finalizer, Go frees such a cycle without
  running anything; with one it keeps the cycle until exit. Measured with 20,000 objects of 10 KB
  that each hold a generator of their own method, suspended at a yield inside a `try` and
  dropped (2026-12-16): CPython runs every `finally` and peaks at 25 MB; orochi without the
  generators' finalizers ran none and peaked at 84 MB, and with them runs none before exit and
  peaks at 368 MB, growing with the count. orochi registers the generators' finalizers anyway,
  for the common case without a cycle (a `for x in gen(): break` closes the `with` inside the
  generator).
  A frame object makes no such cycle: a suspended frame does not refer to its generator, and
  its frame object (that of a traceback, when the generator caught an exception) refers to it
  weakly (`genframe.go`), as a frame object of CPython does not own its generator. A generator
  dropped at a `yield` in an `except` block is so closed and freed. A generator that has itself
  in a variable, after `gen.send(gen)`, makes none either (`hideSelf`), unless its frame has a
  frame object.
- A finalizer runs when a thread next reaches a safe point after Go found the object, not when
  the last reference goes, and in the thread that gets there first. The objects that one
  collection found are finalized oldest first, where CPython finalizes in the order the program
  drops them. `del x` alone runs nothing; `gc.collect()` does.
  The finalizers and weak reference callbacks are those of objects that died before the point
  where they run, and CPython runs them as the objects die, before signals that are pending now
  arrived. So the automatic run (`_Py_RunGC`) does not run while the main thread has a signal
  whose Python handler has not run: it stays scheduled for the next safe point, which comes after
  the handlers start. Run before the handlers, a finalizer or callback would run them at its first
  eval-breaker check, and a handler's exception (a `KeyboardInterrupt`) would end that callback,
  be reported as unraisable and not reach the code that the signal interrupted.
  A callback of a weak reference in Python code also waits while a function of its own top-level
  package is on the stack of the thread that would call it, or of the thread that made the weak
  reference (`internal/vm/weakrefwait.go`): CPython calls it where the last reference goes, which
  is seldom in the middle of the library that it belongs to. It runs at the first check after the
  outermost of these functions has returned, or 100 ms later wherever the program is.
  At the exit weakref goes through the dict of the `weakref.finalize` objects. No callback and no
  `__del__` runs in the middle of that, however long it takes, as each could change the dict.
- Go clears the weak pointers to an object when it queues the object's finalizer, where CPython
  clears the weak references of a non-cyclic object after `tp_finalize`. `finalizeObject`
  points the weak references back at the object before the finalizer runs, so it sees them
  alive and an object it resurrects keeps them; their callbacks run after the finalizer, at the
  collection that follows it (`runtime.AddCleanup` waits for the finalizer to finish), as
  CPython's do. Between the finalizer and that collection a weak reference to an object that
  did not resurrect itself still returns it; CPython's returns None.
- Exit order: CPython's finalization at exit finalizes the module globals in the order
  in which the dict clears them, with an incidental order from its collector for the rest;
  orochi finalizes them oldest first. A program that depends on the order of two `__del__`
  at exit can differ.
- Registering costs a weak pointer, a Go finalizer and a registry entry: about 330 ns in Go's
  benchmark. A generator or coroutine pays it only if a collection finds it unfinished. The fast paths of the evaluator are untouched; the
  benchmarks of `bench/` do not change.
What is left of this in the CPython suites: the
`check_free_after_iterating` tests pass in test_str, test_bytes, test_tuple, test_userlist,
test_array, test_dict, test_iter, test_ordered_dict and test_set; test_list's keeps failing for
`reversed` alone, since CPython's reverse list iterator keeps its list after it is exhausted
and its collector then finalizes the cycle that the test makes, which Go cannot. The failures of
test_finalization, test_gc and test_generators that are left are the cycles above.

### Signals

Go's runtime takes every signal on a thread of its own and installs its handlers with
`SA_RESTART`. The `_signal` module emulates C's handling with a hub
(`internal/vm/signalmodule_unix.go`): it receives the signals through `os/signal`, keeps the
handlers of each run and the masks and pending signals of its threads
(`internal/vm/signalmodule_mask.go`), and trips a signal for a run as C's `signal_handler` does.
The Python handler runs when the main thread next checks the signals, as in CPython. A signal sent
to the process is pending only while every thread blocks it, and the main thread takes it unless it
blocks it. A signal that the process sends itself (`os.kill`, and `signal.pidfd_send_signal` on
linux) is tripped before the call returns, as the kernel delivers it before the system call
returns.

No blocking system call fails with `EINTR` then, so the waits of the main thread watch the
run's trips instead (`internal/vm/signalmodule_eintr.go`). A wait takes the run's count of trips
when it starts, before it releases the GIL, and is interrupted when the count moves. It then
reports what C's call reports on `EINTR`, and CPython's code above it runs the handler and fails
with its exception or waits again with the time that remains (PEP 475):

- `time.sleep`, `signal.pause`, `sigwait` and the waits of the parking lot (`lock.go`: locks,
  joins of threads, events, queues) wait on the run's event, a channel that a trip closes. The
  parking lot's wait then gives `Py_PARK_INTR`, as a spurious wakeup of darwin's condition
  variable does in CPython.
- The waits of the select module (`select`, `poll`, `epoll` and `kqueue` objects, so the
  selectors and asyncio's loop) watch the run's interrupt fd too: a pipe of the run, made when a
  wait first needs it, to which a trip writes a byte. A wait drains the bytes of older trips
  first; it fails with `EINTR` when the count moved and no other descriptor is ready. The
  program does not see the pipe (`runtime_fds.go`, below). The run keeps the device and inode of
  both ends and checks them before each use, so that a wait makes a new pipe when the embedding
  program closed them, and no byte goes to a file that took their numbers. darwin gives a new pipe
  the inode numbers of one just closed, so there both
  ends carry the `F_NOSIGPIPE` flag too, which a pipe of the program lacks.
- A read or a write of `_Py_read` and `_Py_write` (`os.read`, `os.write`, the files of `open()`,
  so `input()`) waits first until its descriptor is ready, watching the interrupt fd too. A
  regular file is always ready: a file object whose file was a regular file when it was opened
  does not wait, and `os.read` and `os.write` check with a poll that does not wait (`select` on
  darwin, whose `poll` does not watch devices). A descriptor in non-blocking mode is not waited
  for.
- A call that blocks in the kernel where no such wait can precede it (`intr_call`): a write of
  more than `PIPE_BUF` bytes, which fills the room of a pipe and then blocks, the open of a
  FIFO, `flock`, `lockf`, `connect`, a receive with `MSG_WAITALL`, and darwin's sends that block
  in the kernel (below). The trip sends the thread of the call a signal that nothing else uses
  (`SIGEMT` on darwin, `SIGSTKFLT` on linux), whose handler, a return, has no `SA_RESTART`, so
  that the kernel ends the call as it ends one that a signal of a C program interrupts: with
  `EINTR`, or with the count of the bytes written. The thread may not have entered the kernel
  yet when the signal comes, so it is sent again until the call is over. The handler is there
  only while a call is interrupted. A signal of Go's runtime (`SIGURG`) can end such a call too:
  one that did nothing is made again, except `connect`, which goes on without its caller, and the
  thread blocks the other signals while it makes a call that can return part of its work.
- The calls of a blocking socket (`internal/vm/socketmodule_eintr.go`): a receive is made with
  `MSG_DONTWAIT` and waits until the socket is readable when it has nothing; `accept` waits
  until the socket is readable. On linux, a send is made with `MSG_DONTWAIT` and sends the rest
  when the socket has room again, so that a signal ends it with the count of the bytes sent, or
  with `EINTR` before any, as a blocking send ends. darwin's send blocks even with
  `MSG_DONTWAIT`, so a send of a stream (`AF_UNIX`, `AF_INET`, `AF_INET6`) is made in chunks
  that fit in the room of the socket, each when the socket is writable: one of `SO_SNDLOWAT`
  bytes, the room that a writable socket has, or the data of a kqueue's `EVFILT_WRITE` event
  (`sbspace` of the send buffer, the room that `sosend` fills without waiting). A signal between
  two chunks ends the send as on linux; else it sends all the bytes. `SO_SNDBUF` and `SO_NWRITE`
  do not tell the room: an `AF_UNIX` stream queues its data at the peer, and the room of TCP
  counts the mbufs of small writes. darwin's other sends (datagrams, which a chunk would split,
  and which `AF_UNIX` fails with `ENOBUFS` rather than block; ancillary data; flags such as
  `MSG_OOB`) wait until the socket is writable and then block in the kernel, where `intr_call`
  interrupts them. `SO_RCVTIMEO` and `SO_SNDTIMEO` bound the waits as
  they bound the calls: each wait of a send has the whole timeout where the kernel takes it
  again for each wait (darwin's `sbwait`) or each buffer (linux's `AF_UNIX` stream), and the
  waits of linux's other sends share it. The poll of a socket with
  a timeout (`internal_select`) watches the interrupt fd as the select module does.
- `os.waitpid` without `WNOHANG`: a helper goroutine waits for the change of state with `waitid`
  and `WNOWAIT`, which reaps nothing, while the call waits on the helper and the run's event;
  then `waitpid` takes the change at once. An interrupted wait leaves its helper waiting until a
  child changes state, and the next wait for the same children waits on it.

C restarts some calls when the signal's action has `SA_RESTART` (`signal.siginterrupt(sig,
False)`): reads and writes, the socket calls and `waitpid`. The hub keeps the flag of each
signal (`siginterrupt` sets and clears it, `signal.signal` clears it, as `PyOS_setsig` installs
its handler with `SA_ONSTACK` alone) and counts apart the trips of the signals whose action has
none, which the waits of these calls watch. `select`, `poll`, `epoll`, `kevent`, the sleeps and
the parking lot watch every trip, as C never restarts them; darwin's condition variable wakes
anyway, and on linux, where CPython's semaphore (`sem_clockwait`) is restarted, orochi's lock
wait ends as on darwin.

Go's runtime keeps `SIGPROF` from `os/signal`, for its profiler, so while a run has a handler of
it (`signal.setitimer` with `ITIMER_PROF` sends it) the hub gets it in a way of its own
(`sighub_watch_sigprof`): on darwin from a kqueue (`EVFILT_SIGNAL`), which leaves the runtime's
handler alone, and on linux from a handler in assembly that counts the signal and wakes a futex.

The program that a process executes, or that a child of it does, starts with the actions and the
mask that Python sees, which the process itself does not have: `os.execv`, `os.system`,
`os.posix_spawn` and `_posixsubprocess` give them to it (`exec_child_signals`). In the other
direction, a process that starts with signals blocked has them in the mask of its run
(`sighub_inherit`), except for the signals that end a Go program (`SIGINT`, `SIGTERM`, `SIGHUP`,
`SIGQUIT` and others): Go's runtime unblocks these before the first line of Go runs, so the program
cannot know that they were blocked, and one that was sent before ends it.

Go's runtime also has file descriptors of its own (its poller's, darwin's pipe for the signals and
linux's file of the cgroup's CPU limit), and the process ends when one of the first two is closed
under it. python3 has none, and a daemon closes every descriptor from 3 on. So the runtime's
descriptors, and the interrupt fd, are not open for Python code: every function that takes a
descriptor fails with `EBADF` for them, and `os.closerange` passes over them
(`internal/vm/runtime_fds.go`, which asks the runtime for the numbers). Also, the `orochi` command
and the programs of `orochi-compile` have the runtime open them out of the way
(`internal/runtimefds`), with numbers from the soft `RLIMIT_NOFILE` on, which no descriptor of
python3 has. When that limit is above 1024, they have numbers from 256 on (darwin) or from 1024 on
(linux), and `os.dup2` onto one of these two or three numbers fails. The first file that a program
opens has the number 3, as in CPython, and the interrupt fd moves when `os.dup2` takes its number.
On linux the command closes the file of the CPU limit, so that `GOMAXPROCS` follows the limit at
the start only.

Only the main thread is interrupted, as signals reach it in CPython, and the hub counts a trip
only for a signal that reaches it: one sent to the process or to the main thread. A signal that
another thread raises (`signal.raise_signal()`) runs C's handler on that thread, and
`_thread.interrupt_main()` sends no signal (`PyErr_SetInterruptEx` only sets the flags), so
neither ends a wait: the handler runs when the wait ends, as in CPython.

### Greenlets

The module `greenlet._greenlet` (`internal/vm/greenletobject.go`, `greenletmodule.go`) is a translation of greenlet
3.5.6, whose C code copies pieces of the C stack to let calls of one thread go on in another order than they began.
Here a greenlet is a goroutine, of which one runs at a time: a switch puts the part of the thread state that belongs to
the greenlet aside (`greenletRegs`: the frames and their chunks, the stack of handled exceptions, the counts of the
recursion, the context, what compiled code, the finalizers, a callback of the monitoring and a socket call in a sandbox
keep), puts that of the target in its place, and wakes the target through its channel. A field of `ThreadState` belongs
there when Go code changes it, calls Python code and puts the old value back, or cuts it back to an earlier length: with
greenlets such calls of a thread do not end in the reverse order of their begin. `greenlet_switch.go` is all that knows
of goroutines. The thread state itself, and with it the GIL, the thread's identity, its locks and its cancellation, is
one for all greenlets of a thread. A thread that uses no greenlets has a nil pointer, which nothing in the evaluation
loop or in a call looks at.

- What walks over the frames of the threads sees those of the greenlets that wait (`ThreadState.frameChains`): the
  caches of code that nobody runs, the sweep of dead frame slots, and the search for views of a buffer. The
  instrumentation of running code for `sys.monitoring` does not, as CPython reports no event of a greenlet that waited
  when a tool was turned on until another call has instrumented the code.
- A panic or `runtime.Goexit` in the goroutine of a greenlet goes on in that of the main greenlet, where the deferred
  calls that expect it are. The value of a panic is then a `*GreenletPanic`, with the value and the stack of the
  original.
- A greenlet that the program drops while it waits gets `GreenletExit`. Go's collector finds it, through a finalizer of
  the object, which nothing that the goroutine refers to keeps alive; the exception is raised at the next point where
  the thread of the greenlet runs finalizers. One that catches the exception and waits again is unwound when it is found
  the next time.
- At the end of a thread or of a Run each greenlet that waits gets `GreenletExit` once, or the interrupt of the Run when
  that was cancelled or has used up its steps: its handlers run as those of the main greenlet do, within the same grace.
  Those that are left after that, and all when the interpreter is finalized, are unwound. CPython leaves them, and what
  their frames hold, in memory.
- To unwind a greenlet is to end it without running Python code (`greenletThread.end`): the switch in which it waits
  fails, and `ThreadState.unwinds` makes each Python function end there, without its handlers, and each one that is
  called meanwhile end where it begins. The Go code between the frames sees a call that failed and releases what it
  holds: the lock of a buffered file, the mutex of a connection of SQLite, the lock of a module that is imported. For
  the last, and for the import lock, the handlers of importlib are looked up (`import_undoes`), but the calls that take
  and release a lock end too, and `import_release` then releases it in Go, as it does after the grace of a cancelled Run:
  no code of importlib is let run beyond a limit, since a program can call it with objects of its own. `runtime.Goexit`, which releases only
  what a deferred call does, is left for a thread that cannot have the GIL any more. A thread always ends its own
  greenlets, because all this uses the thread state.
- The greenlet that ends another one waits meanwhile as any other does (`greenletThread.unwound`), and the walks over the
  frames see it. Go code that is unwound can find a further greenlet that has to end. What Python code has to run then,
  finalizers, callbacks of weak references and handlers of signals, is left for the greenlet that goes on afterwards.
- Python code can run in the middle of a switch, where a class looks up `run` itself, and can switch away there. A
  greenlet that has ended does this when it looks for a parent to start: nobody can switch back to it, so the next
  greenlet of the thread unwinds it (`greenletThread.left`). What a switch has found out before such code runs, the
  target, its thread and its parents, is looked at again afterwards.
- Two greenlets cannot compile statements with one connection of SQLite at a time, as SQLite keeps its parsers in a stack:
  the second use of the connection raises `ProgrammingError`. Two threads wait for one another there.
- SQLite's functions are Go code with a stack of their own for each thread (`libc.TLS`), which is last in, first out. Each
  greenlet that uses SQLite has one of its own, with the number of its thread, as the mutexes of SQLite belong to the
  thread; the stack of one that has ended goes to the next that needs one.

## Tracing and monitoring (PEP 669)

`sys.monitoring`, `sys.settrace` and `sys.setprofile` follow Python/instrumentation.c and
Python/legacy_tracing.c of CPython 3.15.3.

- Instrumentation is in place: when an event set makes a location interesting, the
  instruction word of the code array is replaced by `opMonitoring` and the generic
  instruction is kept in the code object's monitoring data (`pyCodeMonitoring`), exactly as
  CPython swaps in its INSTRUMENTED_* opcodes. The mutation touches no pointers, and frames
  that cached the instruction slice see it because the array identity never changes. A
  per-instruction bit mask records why the location is wrapped: a line start, a way to one
  (below), an INSTRUCTION event, or the event of the operation itself. A callback that returns
  DISABLE takes its tool from the location (`pyCodeMonitoring.disabled`, a row of bytes for each
  event that somebody has disabled); the next time the instruction runs, `rewrap` finds what is
  still needed there and gives back the operation, with its run-time form, when it is nothing,
  so covered code runs in evalFast again. The instruction runs once more in its general form
  then (`monPendingWarmup`), as C's adaptive counter starts anew. JUMP, BRANCH_LEFT and BRANCH_RIGHT are
  instrumented events in CPython, so they can only fire where a wrapped instruction stands;
  a plain jump executes with no monitoring work at all. A frame whose code has no event at its start for the current version of
  the event sets (`pyCodeMonitoring.quietEntry`, found at the first entry) is entered in
  `evalFast` as without a tool.
- A global instrumentation version (`interp.monitoring.version`, CPython's
  `ceval.instrumentation_version`) invalidates lazy instrumentation. Monitoring is not
  sticky: while any tool has events every thread state has `monitoringActive` set, and bit 32
  of its `evalBreakerBits` (`_PY_MONITORING_ACTIVE_BIT`, above the 32 bits of
  `_Py_HandlePending`'s events, so `evalBreaker()` is the low half and `entryBreaker()` the
  whole word). The frame entries of evalFast test the whole word (one load, as they tested
  the breaker), so a call or a generator resumption goes to the driver while a tool is on,
  and the driver's frame entries test the whole word too, then `ts.monitoringActive`, then
  the breaker, so an entry with neither pending work nor a tool costs one load. When the
  last event is turned off the flag clears and every code object that was wrapped
  (`interp.monitoring.instrumented`) gets its instructions back, so a program runs at its
  normal speed after `sys.settrace(None)` or `sys.monitoring.set_events(tool, 0)`. Only a
  FOR_ITER that has not run since it had events keeps its wrapper until it does
  (`pyCodeMonitoring.idle`): C keeps in its counter that it runs once as the general operation,
  which another tool can see in the events at the end of a generator. `set_local_events`
  instruments only its code object again and leaves the version alone, as in C. While
  instrumented, a fused form that would run an instruction with a wrapper is taken apart
  (`Instr.Joined`; a fused compare-and-branch would take the branch
  before its event) and the call forms that evalFast and the specializers write at run time
  (`OpCallPySimple` and the rest) do not overwrite a wrapper; a call that reports C_RETURN or
  C_RAISE (a type call too, which the inlined `__init__` path would skip) takes the driver's
  generic call.
- The wrapper `opMonitoring` is `bytecode.OpCount`, the first value past the operations, and
  a case of the driver's own switch: it fires the events of the instruction
  (`monitoringBeforeInstruction`), then runs the generic form read from the code's `generic`
  array in the same dispatch. No other instruction pays a test for it. The driver's frame
  grew by 32 bytes for it, and evalFast's stayed 128: every cold path of the monitoring is a
  function of monitoring.go. The state of the events is in the padding of the frame's flags
  (a frame is 112 bytes and still pushed without being cleared; the entry of a frame that
  monitoring sees resets it): `_PyInterpreterFrame.monNext`, how the frame comes to its next
  instruction where that is not known from the code (below), and `monPending`, the event that
  the next instruction fires for this one.
- LINE events follow `initialize_lines`: the compiler's position table is reduced to the
  set of line starts, and a line event fires at one of them when the instruction before was on
  another line or there was none. C reads the instruction before from `instr_ptr`. Here only the
  starts are wrapped, and the other instructions of a line run in evalFast: `monitoring_lines.go`
  looks once at all the ways to a start. Where they agree, nothing has to be known at run time.
  Where they do not (the head of a loop, which the iterable comes from on the same line and the
  body from another), the instructions of the way that is taken less often are wrapped too and
  leave a mark in `monNext`, as do a frame's entry, a handler, an assignment to `f_lineno` and
  a tool that begins. Inside, an event has the index of its instruction;
  `monitoringOffsets` makes the offsets of a callback from it, in CPython's code units as those of
  `f_lasti`, `co_positions` and `co_lines` are.
- `sys.settrace` and `sys.setprofile` are tools 7 and 6 of the monitoring machinery
  (PY_MONITORING_SYS_TRACE_ID and PY_MONITORING_SYS_PROFILE_ID), as in legacy_tracing.c: their callbacks translate
  the monitoring events into call/line/return/exception/opcode and c_call/c_return/
  c_exception. A hook that raises turns its own kind of tracing off. `f_trace`,
  `f_trace_lines` and `f_trace_opcodes` drive the per-frame local events of the tool.
- Assigning `f_lineno` validates the jump as CPython's `frame_lineno_set_impl` does: the
  target must be a line start, and the evaluation stack there must be compatible with the one
  that the frame has. orochi has no such stack, so `mark_stacks` (`frameobject.go`) finds for
  each instruction the values that CPython would have on it, and the registers that hold them:
  the iterator of a loop, the `__exit__` of a `with`, the exception that the end of a handler
  restores, and the temporaries that are read later. A jump that is refused has CPython's
  message. Where the stacks agree, `frame_jump.go` runs the verifier of marshal data from the
  registers that the jump leaves at its target, and a jump that it does not accept raises
  `ValueError` too. A jump never fires the line event of its landing line, as in CPython.
  Only the frame whose event is being reported can be jumped (`ts.whatFrame`; CPython
  crashes on the older frames and orochi raises ValueError), and a jump out of an except
  block gives back the exception state that block saved in its register (the register
  PUSH_EXC_INFO filled and only POP_EXCEPT reads), as CPython pops the Except entry of its
  stack: without it `sys.exception()` kept the handled exception after the jump and chained
  into every exception raised later.
- Calls are reported as CPython reports them: CALL_FUNCTION_EX makes its arguments a tuple
  before the event (the event carries the first item) and reports C_RETURN, `super()`'s
  LOAD_SUPER_ATTR is its general form under monitoring (the call of `super`, its C_RETURN,
  then the attribute of the super object, bound, for a method too), and a class statement
  reports `__build_class__`. EXCEPTION_HANDLED runs with the frame still at the instruction
  that raised, as in CPython.
- The compiler gives lines as CPython's code generator and flow graph do, because line and
  jump events follow them: a call or attribute over several lines is at the line of its
  attribute (`update_start_location_to_match_attr`), nested tuples of constants and negated
  numbers fold to one constant at the line of the enclosing tuple or def (the defaults of a
  multi-line `def` are no line events), and the exits and handler entries that have no
  location take the line of the block before (`guarantee_lineno_for_exits`). Constants are
  folded as C's flow graph folds them (`internal/compiler/constfold.go`), and a small exit
  block is copied to the jumps that go to it (`inline_small_or_no_lineno_blocks`).
- Where orochi differs from CPython, observably: a generator or an object whose last
  reference goes away is finalized when the collector finds it, not at the statement (the
  `GeneratorExit` throw of an abandoned generator, which test_sys_settrace's test_13_genexp
  expects at the end of `any(gen())`, and the `__del__` of test_reentrancy's trace object);
  the finalizers run Python code at the safe points, traced like any call by the thread that
  reaches the point (events are off inside callbacks, so a tracer that makes finalizable
  objects itself does not recurse).
- An exception that a trace function raises after it has assigned `f_lineno` goes to the handler
  of the line that it jumped to. CPython takes the handler of the line before the jump, with the
  stack of the new one. The registers have been verified for the new line only, so the old handler
  could read one that holds something else.
- `threading.settrace`/`setprofile` and their `_all_threads` forms walk the interpreter's
  thread states as `PyThreadState` does.

## memoryview exports

CPython's reference counts release a temporary memoryview as soon as the evaluation stack
drops it, so the export it holds never blocks the exporter's next resize. orochi has no
reference counts, and a full collection per resize costs microseconds that grow with the
heap. `internal/vm/memoryview_exports.go` decides instead, at the moment an in-memory
exporter (bytearray, array.array, io.BytesIO) refuses an operation because exports exist,
whether the running code still holds a view: it scans the frames of the interpreter's
threads (every fast local, the cell and free variables, the temporaries live at the
current instruction, the module namespace of module-level code, and what the method
`__buffer__` of an object returned to a function of Go code that is running, as
`zlib.crc32(x, y)` is while it calls `y.__index__()`) and then the objects near
the calling thread's frames, up to three references away and within a fixed number of
values: the items of containers, the attributes of instances, the variables of suspended
generators and of closures (until a thousand such searches in a row have found nothing, so
that a program that reads its buffers through temporary views does not pay for them at
each one). The exports of the
views it does not find are released at once, so the operation proceeds. This deliberately
differs from CPython when the only reference to a view is somewhere else: in a deep
structure, past the first items of a long list, in a global of another module, in the
dict of a class, in the default of a parameter, or in an object that the search does not
look into, such as an iterator, a slice, a bound method, a functools.partial or
an exception. CPython keeps the export and raises BufferError at the resize; orochi
cannot tell that object graph from garbage without a collection, so the operation
proceeds, the view becomes a released view, and using it raises ValueError with
an explanation that names the resized object. Correct programs are unaffected, because
CPython raises in exactly those cases. `-X dev` restores CPython's behavior exactly (with
its cost), and mmap and shared memory always keep the exact collection, because releasing
a mapping that a live view still uses would crash. The scan costs nothing per memoryview:
the exporter counts the master exports of its managed buffers and stamps each with its
scan generation, and the scan release is a subtraction and a generation increment.

A class that derives from such a type and has a method `__release_buffer__` gets it called
when the last buffer is released, as in CPython, if nothing refers to the memoryview that
its `__buffer__` returned. `__buffer__` may have stored that view anywhere, so when the
search does not find it, a full collection decides whether it is still used. Each release
of a buffer of such a class costs a collection.

A memoryview of an object with a method `__release_buffer__` in Python code has a finalizer, as an
object with a `__del__` has: the method is called when the last view of the buffer is dropped without
`release()`. When the object itself holds the view, that is at the end of the run. Other memoryviews
have none. A cancelled `Run` leaves out the call of the method, as it leaves out the `__del__` methods,
but the object still gets its buffer back (`finalizeBare`). In the same way the descriptor of a dropped
file object or socket whose class has a `__del__` is closed without a call of that method.

A buffered file and the unpickler give a method of the program (`readinto()`, `write()` of a raw stream)
a memoryview of memory that they hold themselves. `memoryview_lend` makes it with an export of the object
that owns the memory, and `memoryview_lend_end` releases it when the method returns. What the method has
made of the view keeps its export: a mapping cannot be closed as long as it lives, and a result that is to
be a bytes object is copied. Only a view of the stream's own buffer, or of a bytes or a bytearray that is
written, stays usable, as nothing else can come to use that memory.

## Imports

- `import` runs CPython's own importlib. `importlib._bootstrap`, `importlib._bootstrap_external`
  and the other frozen modules are CPython's sources (`internal/frozen`) with the file names
  CPython's frozen code has (`<frozen importlib._bootstrap>`). As in CPython (`_freeze_module`),
  their marshaled code objects are made at build time: `go generate ./internal/frozen`
  (`tools/gen-frozen-code`) writes `internal/frozen/frozen_code.go`, which is committed because
  `go build` does not run `go generate`. Start-up unmarshals the data without the verifier that
  `marshal.loads` runs (see marshal below), since it is part of the executable, and that
  removes most of start-up (`-c pass` took 109.5 ms with the frozen modules compiled from source at every start, and takes about 13 ms now). The generated file records a fingerprint of the bytecode format (the
  magic number and the number, name and operand roles of every operation); the runtime uses the
  data only when it equals its own, and otherwise compiles the sources, so a build that forgot to
  regenerate runs slowly rather than running stale bytecode. `TestFrozenCodeGenerated` fails,
  naming the command, when the data differs from what the compiler produces. The same holds for
  the bootstrap of the embedded importer (`embedded_stdlib.py`, `embedded_stdlib_code.go`).
- The standard library can come from an `fs.FS`: package `stdlib` embeds CPython's pure-Python
  `Lib/` (599 Python files and ensurepip's pip wheel) in a deflated zip, and `internal/vm/embedded_stdlib.py` is a path hook and
  loader modeled on `zipimport` (`get_code`, `get_source`, `get_data`, `get_filename`,
  `is_package`, `importlib.resources`). The library sits at a virtual `<prefix>/lib/python3.15`, which getpath's
  `isfile`/`isdir` answer for when no real file does, so `sys.path`, `__file__` and `sysconfig`
  look as in an installed CPython. In the `orochi` command it is a fallback: a library found
  through `PYTHONHOME` or next to the executable wins; `Options.Stdlib` of the Go API is
  explicit. Embedded files have no modification times, so compiled code is cached as
  checked-hash pyc files (PEP 552) under `os.UserCacheDir()/orochi/<magic>/opt-N/`. The
  `.orochi-315.pyc` files that `go generate ./stdlib` writes into the package's second zip,
  `bytecode/lib-pyc.zip` (13.2 MB in v0.11.0, stored uncompressed, unchecked hash-based, optimization
  level 0), are not committed during development: git ignores the zip and a release commit adds
  it (docs/go-api.md, "Making a release"); `stdlib.FS` serves its files over those of the
  sources' zip. Without them the importer compiles the embedded source and uses the cache, which
  is why `import asyncio` takes about 8 times longer on a first run (439 ms against 54 ms with an
  empty cache, 2026-12-16).
- orochi's own Python modules, the package `orochi`, are frozen modules of the table that an
  application embedding CPython declares, `PyImport_FrozenModules` (`internal/vm/frozen.go`):
  their sources live in `internal/frozen/orochi`, outside the copy of CPython's `Lib/`, and
  `go generate ./internal/frozen` compiles them with the others. Unlike the standard library's
  frozen modules they have no source file (`origname` is None, as for `__hello_only__`), and
  `-X frozen_modules=off` leaves them frozen, as CPython does for that table. `orochi.install`
  (`python -m orochi.install pylock.toml`) installs a PEP 751 lock file: a Python front end
  parses the options and the lock and selects the packages with packaging 26.2, copied unchanged
  as `orochi._packaging` (`Pylock.select`, the markers and `sys_tags()`, so the choices are
  packaging's and pip's with this interpreter's values), and downloads what the cache lacks
  with `urllib.request` in a pool of 8 threads (the default SSL context and the proxies of the
  environment; socket and SSL reads release the GIL, so the threads overlap), so that the
  binary does not link `net/http`. The rest is the built-in module `_orochi_install`
  (`internal/installer`), which takes JSON requests: it says which archives the cache lacks
  and where their temporary files go, checks the size and sha256 of every archive, renames
  each download into a cache keyed by the hash (`os.UserCacheDir()/orochi/archives`), so that
  a cache file is always whole and checked, checks the wheels' member paths and RECORD hashes,
  unpacks into a staging directory inside the target, writes scripts, INSTALLER, REQUESTED,
  direct_url.json and RECORD as pip 26.1 does, compiles the pyc files, and moves each package
  into place, stashing what it replaces so that a failure rolls back that package. It releases
  the GIL for all of it except the step from orochi's code to a Python code object and its
  marshaling: the parser and the compiler (`internal/parser`, `internal/compiler`) are plain Go
  with no shared state, so `vm.PycCompiler.CompileNoGIL` runs them in several goroutines
  (checked with `-race` by `TestPycCompilerParallel`); a source they cannot compile alone (a
  coding cookie that needs a codec, a syntax error) goes to `compile()` with the GIL. The
  state of an installation lives in its call: there are no package-level variables to share
  between interpreters. Sdists are built only with `--allow-sdist`, by the environment's pip.
  `orochi.sync` syncs the environment of a uv project: uv locks (with a CPython, because it
  checks a lock file only with an interpreter it knows) and exports a pylock.toml file, the
  code of `orochi.install` installs it with the environment's interpreter, pip installs the
  project, and `RemoveOthers` removes what the lock file does not have.
- `orochi.bundle` makes one executable of a program without a Go toolchain: a copy of the
  orochi command with the program in it. `internal/bundler` collects the files with the code
  of `orochi-compile` (`internal/progfiles`), and `internal/embedprog` puts them behind the
  end of an ELF file, or into the `__LINKEDIT` segment of a Mach-O file, in front of a new
  ad-hoc signature that it writes itself. A variable of the command, which the copy has with
  other bytes, says where the program is and which one it is: `command.Main` looks there
  first, and without a program goes on as the command. `internal/progmain` runs the program,
  for these executables and for those of `orochi-compile`.
- Built-in modules are Go functions in the table of built-in modules (`PyImport_Inittab`). There
  are no C extensions and no dynamic loading: `_imp.extension_suffixes()` is empty.
- `_pickle` (`internal/vm/picklemodule.go`) translates `Modules/_pickle.c`: the bytes a Pickler
  writes, the objects an Unpickler builds, the memo proxies and the error messages are
  CPython's, so a pickle stream is byte-identical to CPython's for the same object and
  protocol (0 to 5, framing and out-of-band buffers included); the write buffer, which no
  Python object can observe, is recycled across picklers.
- `_sqlite3` (`internal/vm/sqlite3*.go`) translates `Modules/_sqlite/` directly over the C API
  of `modernc.org/sqlite/lib` (SQLite 3.54.1, itself a Go translation), never through
  `database/sql` or that package's driver. Native extension loading is impossible and the
  module behaves as CPython built without loadable SQLite extensions: Connection has no
  `enable_load_extension` or `load_extension` method. The binding drops the GIL around the
  SQLite calls CPython does (open, prepare, step, finalize, close, backup steps and Blob I/O)
  and reacquires it in scalar, aggregate, window, collation, authorizer, progress and trace
  callbacks. SQLite's own mutex methods are replaced by a GIL-aware implementation: only a
  contended acquisition drops the GIL, so a thread waiting for a connection mutex cannot hold
  the GIL while the callback that owns the mutex waits for it. A cached statement is owned by
  at most one cursor until its result is reset or complete; a second cursor that needs the same
  SQL while it is active prepares a fresh statement rather than resetting the active one.
  SQLite handles are released where CPython releases them: `close()` and the context manager
  close the Blobs, finalize the statements no cursor is using and close the database
  (`sqlite3_close_v2`, which waits for the statements that cursors still read). A Connection
  that the program drops is finalized (`connection_finalize`: `ResourceWarning: unclosed
  database`, then close). A dropped statement, cursor or Blob is released as its `tp_dealloc`
  releases it (finalize the statement, reset the statement the cursor was reading, close the
  Blob) by a Go cleanup that queues the release on the interpreter's finalizer queue
  (Finalization, above). CPython's statement cache wraps the connection itself, a cycle its
  collector frees; Go never frees a cycle that contains an object with a finalizer, so the
  cache here wraps a function that calls the connection through a weak pointer. Out-parameters
  that SQLite writes (the `sqlite3**` of `sqlite3_open_v2`, the statement and tail of
  `sqlite3_prepare_v2`) live on the libc TLS stack, never in a Go variable, whose address moves
  with the goroutine's stack. The `orochi_nosqlite` build tag leaves the module and its Go
  dependencies out of the executable; `import sqlite3` then fails with `ModuleNotFoundError: No
  module named '_sqlite3'`.
- Source encodings: the tokenizer decodes a source with a coding cookie other than UTF-8,
  latin-1 and ASCII through the codec machinery, as CPython's tokenizer does. It is given a
  `tokenizer.Codecs` (`internal/tokenizer/helpers.go`), which the front end implements
  (`internal/vm/pythonrun_codecs.go`): `Decode` for a string (`PyUnicode_Decode`, as
  `decode_str`) and `OpenReadline` for a file (a `TextIOWrapper`, as `fp_setreadl`, so a
  decoding error in the first chunk is `SyntaxError: encoding problem: X`). A tokenizer
  without Codecs (the tests of the packages below `vm`) decodes the three native encodings
  and raises `unknown encoding` for the rest; one with Codecs falls back to native decoding
  for those three when the codecs themselves are missing (a bare interpreter without the
  `encodings` package). The line of a `SyntaxError` is read back from the file for any
  `exec` parse (`_PyErr_ProgramDecodedTextObject`, `ParserOptions.ProgramText`).
- pyc files hold orochi's bytecode, so they must never mix with CPython's: their magic number
  is orochi's own, between 0x7700 and 0x77ff, which no CPython version uses (CPython 3.15's is
  3666), and `sys.implementation.cache_tag` is `orochi-315`
  (`__pycache__/NAME.orochi-315.pyc`). Writing and reading them needs `marshal`
  for orochi's code objects.

### marshal

`marshal` translates `Python/marshal.c` (`internal/vm/marshal.go`). Code objects are the one part
of the format that is orochi's own (`internal/vm/marshal_code.go`, whose top comment specifies
it):

- `TYPE_CODE` keeps CPython's fields, in CPython's order. The code, `co_linetable` and
  `co_exceptiontable` are bytes in orochi's encoding of its register bytecode: zigzag LEB128
  numbers; an instruction as its operation and flags bytes and A, B, C; each instruction's
  position as four deltas; each exception table entry as four numbers. The format has no
  version of its own: `PYC_MAGIC_NUMBER` (`import.go`) versions it, and changes
  whenever the format or the meaning of an instruction changes, and whenever the compiler's output
  changes so that pyc files written before would be wrong or would fail the verifier (a new
  operation or instruction flag, a corrected translation of a construct, new line information for
  instructions); new operations are appended to the list of operations
  (`internal/bytecode/ops.go`), so the numbers that earlier code objects hold keep their meaning.
  A change of the magic number (or of what the compiler emits) requires running
  `go generate ./internal/frozen` and committing the result: `frozen_code.go` and
  `embedded_stdlib_code.go` hold marshaled code. The pyc files of `stdlib` are not committed
  outside releases, so `go generate ./stdlib` is a release step.
- The attributes `co_code`, `co_linetable` and `co_exceptiontable` are not these bytes but
  CPython 3.15's code units and tables (`internal/vm/codeunits.go`), made from the instructions
  when a program first asks for one of them, and kept with the code object. The same units give
  the offsets that Python code sees: `f_lasti`, `tb_lasti`, `co_lines()`, `co_positions()`,
  `co_branches()` and the events of `sys.monitoring`. Inside, everything counts instructions.
  `internal/vm/codeunits_stack.go` finds the program for CPython's stack machine: it follows the
  stack through the instructions, adds the loads and stores of the fast locals that they name as
  operands, and `COPY`, `SWAP` and `POP_TOP`, and joins superinstructions as CPython's compiler
  does. `TestCodeUnitsOperands` runs the units on sets of values and compares the operands of each
  with the registers of its instruction. For code of which it finds no such program, each
  instruction becomes the one of CPython's that does its work, without the loads.
- `code()` and `code.replace()` take their instructions from an entry without an end after the
  entries of `co_exceptiontable`, which the readers of such tables skip: it has the bytes above
  and a checksum of the `co_code` that they belong to. So a code object that cloudpickle sends to
  another process runs there, and a `co_code` that orochi did not make raises `ValueError`.
- Reading validates a code object completely before making it, so that no marshal data can make
  the interpreter loop misbehave (the code embedded in the executable, the frozen modules, the
  importer's bootstrap and the command's embedded standard-library bytecode, is read through
  `PyMarshal_ReadTrustedObjectFromString`, which skips the verifier and keeps the cheap shape
  checks; the importer reads a library's pyc files that way only when the configuration says
  the library is part of the executable, `EmbeddedStdlibTrusted`, which the command sets, and the
  public API for `stdlib.FS` itself (`internal/ownlib`), and `_embedded_code` unmarshals only the bytes
  object that the thread's last `_embedded_read` of a pyc file of the library returned;
  `TestGeneratedPycs` runs the verifier over the release pyc files): CPython's `_PyCode_Validate` checks, the structure
  (`bytecode.Validate`), that every loop passes an `OpJumpBackward` (which checks the eval
  breaker) or an `OpYield`, and a flow-sensitive verifier of what `ceval_loop.go` assumes of the
  registers it reads without checking (a cell for `LOAD_DEREF`, an exception for `RERAISE`, a
  tuple of strs for the keyword names of a call, never NULL where NULL would crash, ...). The
  verifier models `ceval_loop.go` and what `frame.f_locals` and generators do with a
  frame's registers: a change there must change it, and `PYC_MAGIC_NUMBER`. A failure is a
  `ValueError("bad marshal data (...)")`. An exception can come before or after any instruction, from a
  trace function, a tool of `sys.monitoring`, a signal handler or `throw()`, so the verifier joins the
  registers before each instruction and after it into the state of its handler, whether or not the
  instruction can raise. The loop itself checks what the compiler takes from variables that other
  code can change: the defaults and keyword defaults of `MAKE_FUNCTION` and the parameters of
  `Generic[*params]`.
- An inlined comprehension borrows the registers of its variables, which can be the registers of
  cells. Where a callback raises next to it, `monitoringNotRun` gives the registers their cells back
  first (`bytecode.CellMoves`), so that the handlers around the comprehension find them.
- `marshal.loads` keeps nothing of the data of a module's code (`marshal_shared.go`). The
  instructions, which are decoded when they first run, the positions, the kinds of the variables and
  the texts of the constants refer to the data while it is read. Then they move to one block of the
  exact size (`dataParts`): about four fifths of the data, the rest being lengths, references and names. The
  interpreters of a process that read the same file have one block, which a table of weak pointers
  finds by the hash of the data and which is compared part by part. The names are not in it: each
  interpreter has its own interned strs, and which of them the file is the first to bring depends on
  what was imported before. The bytes object that importlib passes a view of is read without a copy.
- `FLAG_REF`: CPython marks an object with `FLAG_REF` when its reference count is above 1.
  orochi has no reference counts and counts the references inside the value written, so its
  bytes differ from CPython's only in the `FLAG_REF` and `TYPE_REF` of objects that something
  outside the value also references; the values read back are the same. The compiler merges the
  equal tuples of a compilation, those of names too, and the code objects keep no tuples of names,
  so the writer finds the equal ones by their contents, together with a constant that is equal to
  them (`marshalNames`). A value with code objects of several compilations has a reference then
  where CPython writes the names again.

## The Go embedding API

The package at the module root (`github.com/i2y/orochi`; docs/go-api.md documents it) is a thin layer over `internal/vm`'s CPython-shaped API:
`Interpreter` over `PyConfig_InitIsolatedConfig`/`Py_InitializeFromConfig`/`Py_FinalizeEx`,
`Thread` over a `ThreadState` that `Run` makes with `PyThreadState_New` and attaches with
`PyEval_AcquireThread`, and `Object` over a `vm.Value` plus its owning interpreter. Go's collector
owns the objects, so an `Object` is a strong reference with no `Close`.

- Interpreters may be open at once. Each `New` is a run of its own (`Py_InitializeFromConfig`
  with its own runtime state, GIL and table of built-in modules, which has its host modules), so
  runs execute in parallel. The static types are readied once per process and do not change
  afterwards; each interpreter has its own dicts of them, made from the types' dicts on first
  use (`internal/vm/static_shared.go`), and the objects that interpreters share have their
  hashes and other caches filled in before the first interpreter starts. docs/go-api.md lists
  the state that is the process's.
- The code of the executable (the frozen modules, the embedded library, the modules of a compiled
  program; never files or a library of the host's) is read from marshal data once or twice per process.
  Then it becomes templates (`internal/vm/code_shared.go`), and all interpreters that are made
  later make their code objects from these: from what the first start has read (importlib, codecs,
  the encodings, and what `site` imports) when the second interpreter is made, and from the code of
  any other module after the second time that it is read. They share what no program can change:
  interned strs (with the names of the functions and constants of the built-in modules that every
  start makes), numbers, bytes, tuples and slices of such objects, the arrays of names, all with
  their hashes filled in, the encoded instructions and positions, and the specialized instructions,
  of which each takes a copy when it first runs the code. Code objects, frozensets, strs that are not interned and the tuples that hold
  one of these are the interpreter's own. An interned str is the only one of its text in an
  interpreter, so the strs of the templates are among its interned ones from the beginning: the
  process has one table of shared strs, to which strs are only added (`internal/vm/interned.go`), and an
  interpreter sees those that were there when it was made, and uses the templates whose strs it
  sees. The names in a module of the executable that has been read twice, by two interpreters or by
  one (`importlib.reload`), are therefore interned in the interpreters that are made later, which a
  program can see (`sys.intern(s) is s`); no other name passes from one to another. The templates are made when the
  next interpreter is, which waits for them (1 ms for a plain start, 14 ms for `asyncio`, `unittest` and
  twelve others). Looking up a shared str or the place of the specialized instructions takes no lock.
  The marshal data of all templates is at most 4 MiB. The templates of a plain start take about
  0.8 MB, those of the fourteen modules 8 MB.
- The interned strs of an interpreter (`internal/vm/interned.go`) are in hash tables with open
  addressing: an array of 32-bit hashes and one of the strs, without the texts, which are those of the
  strs. The hash is Go's (`hash/maphash`), since marshal looks up texts of which there is no str yet.
  Those interned lately are held; when there are 8,192 of them, and as many as old ones, they become
  old: weak pointers hold them, so that Go frees those that nothing else refers to.
- `NewWithContext` starts an interpreter in two steps. The first (`Config.InitMain` 0) runs no
  code of the program. The second (`Py_InitializeMain`: the encodings, the `.pth` files,
  `sitecustomize`) runs as the code of a `Run` does, under the cancellation of the context
  (`internal/vm/cancel.go`), which ends with the start. A start that fails, or whose context
  ends, does not run the finalization, which is the program's code again: the run ends as after a
  memory fault (`PyRuntime_Abandon`, `internal/vm/runtime_end.go`), so that its threads end and
  its descriptors are closed. What the code had written to a buffered stream is lost.
- `CloseContext` runs the finalization under the cancellation of its context. Once that is
  due, what would only raise the interrupt is left out: the exit functions, the finalizers and
  the callbacks in Python code, the wait for threads. File objects are still flushed. The thread
  that finalizes gets the GIL before the threads that compute (`gil_goes_first`), as it would
  otherwise wait for a switch interval of each of them. An interpreter that another thread is
  making or ending is not waited for: the run then ends as after a memory fault. What remains in
  proportion to the program is work in Go: the objects to look at, the files to flush, the
  frames of a deep recursion to unwind.
- A mistake in orochi's own code, a panic of Go, ends the interpreter in which it happens, not
  the host's program (`internal/vm/runtime_end.go`). The panic unwinds the goroutine to its
  boundary: a `Run` (also the start and the end of an interpreter), a thread of Python code, a
  goroutine that orochi starts. The boundary asks whose code panicked: that of the innermost
  function on the stack that is not of Go's own library (`panic_origin`). A panic of the host's code
  goes on, as the host may wait for it. One of orochi's is kept as the fault of the run, whose
  threads then end as after a memory fault, and `Run` returns it as an `InternalError`. So a function
  that holds a lock of the process, or changes something that all interpreters share, releases
  it in a deferred call and leaves it whole, or calls nothing that can panic (`with_lock`). That
  holds for a lock of one run too when a finalizer of Go's or the hub of the signals takes it, as
  there is one goroutine for the finalizers of the process. A value that is made once for the
  process is made anew after a panic (`retryOnce`), or no interpreter starts any more with what is
  half made (`failOnce`, for the static types); `sync.Once` alone would go on with it. Two tests
  read the source for locks that nothing deferred unlocks (`head_lock_test.go`,
  `mutex_sections_test.go`). The `orochi` command is the whole process and ends with Go's report.
- What runs for an interpreter on no thread of it (a goroutine of orochi's own, a timer, a
  finalizer or a clean-up function of Go's) runs in `run_guard`, which ends the run of that
  interpreter by a mistake. Work for several runs, as the delivery of a signal, has a boundary for
  the step of each of them (`guardedRuns`). A mistake in what belongs to no run, or to one that has
  ended and of which the host asks no more, is written to `os.Stderr`, once for the process. The
  end of a run is made of parts (`endParts`), each of which is done although another one fails, and
  a start that a mistake ends gives back what it had of the process (`PyRuntime_GiveUp`).
- A thread that ends with the interpreter while it is in a call of a socket or a file leaves
  that open, as the call still uses the descriptor. The last such thread closes them
  (`leftOpen`).
- `Run` takes the calling goroutine's turn on the GIL. `Thread.check` is on every operation, so it
  reads three flags and nothing else (the Run or host call has not returned, the interpreter is
  not closed, the thread state is attached): Go has no cheap goroutine identity, so use from
  another goroutine is not detected. Only `Run` parses `runtime.Stack` for a goroutine id, to
  refuse a nested `Run`.
- `Thread.Detach(fn)` is `PyEval_SaveThread` and `PyEval_RestoreThread` around `fn` (the pair that
  `time.sleep`, lock acquisition and the `posix` calls use), with the restore in a deferred call so
  that a panic or `runtime.Goexit` in `fn` takes the GIL back before it unwinds. A detached thread
  state fails the same `Thread.check` (the attach flag), so a misuse is a panic that names
  `Detach`. It is stated as detaching, not as releasing the GIL, so that it keeps its meaning in a
  build without a GIL, as free-threaded CPython keeps `PyEval_SaveThread`. A `Run` on a goroutine
  whose enclosing `Run` is detached is allowed (`Interpreter.active` maps each goroutine to its
  innermost `Run`'s Thread, and `enterRun` asks that thread state whether it is attached). Eval
  breaker bits that arrive while detached are left for the next check, as in CPython.
- A Python exception becomes an `*Exception` that holds the exception object, its qualified type
  name and `str(exc)`. The traceback is formatted (through the `traceback` module) only when the
  exception leaves a `Run` in an error, or on `Thread.Traceback`, so Go code that handles a
  `KeyError` pays nothing for it.
- Host functions are `builtin_function_or_method` objects whose `MlMeth` calls the Go function
  with the call's own `ThreadState`; host modules are entries of `PyImport_Inittab`.
- Asynchronous host functions (`AsyncFunc`, `internal/vm/hostasync.go`) are functions that
  `async def` made, in the frozen module `orochi._async`, so that asyncio, `inspect` and
  tracebacks need to know nothing about them. The work of a call runs on a goroutine without the
  GIL and touches no Python object: it puts itself on a list of the *port* of its event loop and
  rings the loop, once for all works that end before the loop looks. The bell is a pipe that the
  loop watches with `add_reader`; package asgi, whose loop waits in Go, gives one of its own. The
  loop then sets the futures of the calls in its own thread, with no
  `loop.call_soon_threadsafe` and no second thread. Before it waits in the kernel, it gives way
  once to the works that it has started, which Go would start later otherwise. The half of the
  port that the goroutines use has no reference to the interpreter's memory, and the interpreter
  knows loops and ports by weak pointers only, so a work that never returns keeps neither a loop
  nor an interpreter.
- An asynchronous method of a `Class` (`ClassDef.AsyncMethods`) is such a function in the dict of
  the type, where it binds as any Python function does. A function does not check its first
  argument as a method descriptor does, and Python code can reach its closure, so the check of the
  instance (its type and its binding) is in the Go function that begins the work, at the first step
  of the coroutine: whatever way leads there, the Go method only gets the value of a bound
  instance of its class. The goroutine of the work has that value and not the instance, so the end
  of the binding does not change what the work returns.
- Code of an `Executor` with an await at its top level (`executor_await.go`) is compiled with
  `PyCF_ALLOW_TOP_LEVEL_AWAIT` and runs on an event loop of its own, which Python code in a private
  namespace ends in the order of `asyncio.Runner.close`; other code makes no loop and does not
  import asyncio. The `KeyboardInterrupt` of a limit differs from the one of Ctrl-C under
  `asyncio.run`, which cancels the main task: it is raised where the code waits, so that the
  handlers of the code run on the loop within the grace, and one that swallows it gets it again
  (`ThreadState.handlersEnd` hides the handlers of the driver from `cancel_handling`). When that is
  the end of a `TaskGroup`, the driver sets the interrupt as the error of the group, which cannot be
  left before its tasks have ended. The frames of the driver and of the loop are taken out of the
  tracebacks.
- An asynchronous tool (`Tool.Async`) is an `AsyncFunc` whose call enters the tool gate when its
  coroutine starts, on the loop's thread, so that the calls keep the order of the code, and waits
  there on the goroutine of its work. Version 2 of the child protocol carries it (`Async` of a
  tool, `Alone` of `tool_cancel`), and the host speaks it only when it has such a tool.

### The sandbox

`Options.Sandbox` (docs/go-api.md, "Sandbox") has no counterpart in CPython. It is enforced in
orochi's own Go code at each point where an interpreter reaches the operating system, not with
audit hooks: CPython raises no event for some operations (`os.stat`), and a hook sees a path
string that a symbolic link can redirect between the check and the use. orochi loads no native
code, so these points are all the ways Python code has to the system; Go code (host functions)
is outside it.

- **One pointer per interpreter.** `NewSandbox` (`internal/vm/sandbox.go`) resolves the entries
  once, and `Interpreter.sandbox` holds the result from before the first Python code runs. Each
  checked point reads it once, so an interpreter without a sandbox pays a nil test; the SQLite
  hooks, which are the process's, read one atomic counter of the sandboxes alive. A denial is an
  errno with a flag bit (`sandboxErrnoFlag`) that `PyErr_SetFromErrno` and its relatives turn
  into a `PermissionError` whose `strerror` says that the sandbox refused.
- **Files** (`sandbox_unix.go`). Each entry is opened as a directory descriptor. A path is made
  absolute, the longest entry that begins it chooses the root, and the rest is resolved by the
  walk of Go's `os.Root`: each component opened with `openat` and `O_NOFOLLOW` from the one
  before, links read and spliced in, `..` handled by starting over from the root, and the
  operation done with the `*at` function on the last component relative to its directory, with
  `AT_SYMLINK_NOFOLLOW` or `O_NOFOLLOW`. A link or `..` that leaves the entry ends the walk, and
  the path it leads to is resolved again as a path of its own, refused unless an entry holds it.
  Entries of both kinds nested in each other are told apart by the device and inode of each
  directory that the walk opens. `dir_fd` is refused (the `*at` functions leave
  `_have_functions`): a descriptor of a directory would be a root of its own. A change through a
  descriptor looks up the descriptor's current path (`F_GETPATH`, `/proc/self/fd`) and refuses
  when it cannot.
- **Network** (`sandbox_net.go`, `sandbox_socket.go`). A socket's family and type are checked when
  it is made, or adopted from a descriptor (with the descriptor's own family and type). Every
  address that a socket method takes goes through `getsockaddrarg`, so the check sits in a wrapper
  around it, after parsing, for `bind`, `connect`, `connect_ex`, `sendto` and `sendmsg`. Names are
  checked where they are resolved (`setipaddr`, `getaddrinfo`, `gethostbyname_ex`), and the
  addresses they resolve to are recorded in the sandbox, for the ports of the name's entry; with
  the table of descriptors, this is the state of a sandbox that changes. An `AF_UNIX` path is
  resolved by the file walk. For `connect`, `sendto` and `sendmsg` on Linux the socket is then
  pinned with an `O_PATH` descriptor and the kernel is given `/proc/self/fd/N`, so the check and
  the use see one file; darwin, which has no such path, checks and then uses. `bind` makes the
  file, and the kernel keeps the path it is given as the socket's address, which `getsockname`
  returns and peers see, so a `/proc/self/fd/N/name` would change the address: instead the walk
  is made again and the bind made while a process-wide lock (`sbNames`) holds off the renames,
  links, removals and new directories of all sandboxed code, which cannot make a symbolic link.
- **SQLite** (`sqlite3sandbox.go`, `sqlite3sandbox_unix.go`). `connect` checks the database's
  name with a port of `sqlite3ParseUri`. Beyond the files it names, SQLite opens journals,
  write-ahead logs and attached databases itself, so orochi replaces the entries of the system
  call table of modernc's unix VFS (`xSetSystemCall`: `open`, `access`, `stat`, `lstat`,
  `readlink`, `unlink`, `mkdir`, `rmdir`) with functions that find the interpreter of the calling
  thread from its C thread state and run the call through the walk. The table is the process's;
  it is installed at the first `connect` of any interpreter and passes the calls of the threads of
  interpreters without a sandbox through. SQLite's temporary files (`etilqs_*`, created with
  `O_EXCL` in its temporary directory) are let through. An authorizer that `set_authorizer`
  chains after, and cannot remove, checks `ATTACH` (and the internal `ATTACH` of `VACUUM INTO`)
  and refuses the pragmas that change the process.
- **Descriptors** (`sandbox_fds.go`). A descriptor is a number of the process, which the host
  shares, so each sandbox keeps a table of the numbers that its code may use: those that the
  interpreter opened for it (each function that makes one adds it), its standard streams and the
  host's `FDs` (shared: the code's close only takes them out, and `dup2` over them is refused).
  Every function that takes a descriptor holds it in the table for the call (`use`, `done`),
  without the GIL too; a number that is not in it raises `EBADF` (with the flag bit), so that code
  that probes descriptors sees one that is not open. A close takes the number out first and
  closes the descriptor when the last call that holds it is done, so that a number that the
  kernel gives back to the host is never the code's, whichever thread closes it; finalizers close
  through the table too. A descriptor that the interpreter itself opens and closes (`mmap`'s
  copy, `fdopendir`'s, the parents of the file walk) never enters the table.
- **Processes.** Without `Exec`, the functions that start processes or wait for them refuse.
  The operations that change the whole process are refused always (`sandboxForbid`); the
  environment is the interpreter's own copy (`posix_setenv`).
- **Subinterpreters.** A subinterpreter (`new_interpreter`) shares the sandbox of the interpreter
  that its configuration is copied from (the caller's, or the main interpreter's when the caller
  runs none): it takes a use of it (`Sandbox.Retain`) before its first Python code and ends it
  when it is deleted (`PyInterpreterState_Delete`), and so shares its table of descriptors, as
  the interpreters share the process's descriptors. The interpreters that Python code makes
  (`_interpreters`) are such subinterpreters, and the classification test classifies
  `_interpreters` and `_interpqueues`.
- **Completeness.** `TestSandboxClasses` (`sandbox_classes_test.go`) lists every function and
  method of the built-in modules and their types in an interpreter, and fails for one without a
  class in its table; for each function of a checked class it calls it in a sandbox and expects
  the refusal, and it calls each function that takes a descriptor with one of the host's. A new
  built-in function therefore needs a decision. It lists callables only: a
  property that reaches the system (`SSLContext.keylog_filename`) is tested on its own.

## Testing

- **Differential tests against CPython 3.15.3** (`/opt/homebrew/bin/python3`, or
  `OROCHI_CPYTHON`): token streams, `ast.dump()` output and syntax errors for every file of
  `Lib/` and for corpora of edge cases; program output for test programs. Tests skip when the
  interpreter is missing or is not 3.15.
- **CPython's own tests** (`Lib/test`), run file by file with `orochi -m unittest test.<name>`
  from the `Lib` directory of CPython's sources. The failures that
  remain come mostly from the differences from CPython described above (object lifetime in
  particular).
- Benchmarks against CPython 3.15 on the same machine.
