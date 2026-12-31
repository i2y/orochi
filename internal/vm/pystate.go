// Translates the parts of Include/cpython/pystate.h and Python/pystate.c of
// CPython 3.15.3 that the runtime reads: the interpreter and the thread state.

package vm

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
	"weak"

	"github.com/i2y/orochi/internal/bytecode"
)

// Interpreter is an interpreter: CPython's PyInterpreterState. Interpreters
// share nothing that Python code can change.
type Interpreter struct {
	modules  *DictObject // sys.modules
	builtins *DictObject // the dict of the builtins module
	sysdict  *DictObject

	// commonConsts are the values of LoadCommonConstant, indexed by the
	// CONSTANT_* constants (CPython's interp->common_consts).
	// orochi: near the start of the struct, so that the eval loop reads
	// them at an offset that needs neither its own instruction nor a nil
	// check of the interpreter.
	commonConsts [NUM_COMMON_CONSTANTS]Value

	// recursionLimit is sys.getrecursionlimit().
	recursionLimit int

	// intMaxStrDigits is sys.get_int_max_str_digits().
	intMaxStrDigits int

	// embedderAuditHook is the audit hook of the embedder of the
	// interpreter (PySys_SetInterpreterAuditHook, sysmodule.go), or nil.
	embedderAuditHook Py_InterpreterAuditHook

	// The interned strings (CPython's interned dict) other than the static
	// ones and the shared ones.
	interned internTable
	// internedOld are the interned strings that internedAge has moved out of
	// interned, which hold no string alive.
	internedOld internOldTable
	// nshared is how many of sharedStrs are interned strings of this
	// interpreter: those that were there when it was made.
	nshared uint32
	// typeCache is the type attribute lookup cache (interp->types.type_cache,
	// typeobject.go).
	typeCache typeCache
	// namesTuples are the tuples co_names that programs have asked for.
	namesTuples namesTuples

	// started is set at the end of the start, the import of site included: what
	// the interpreter reads until then every other one reads too.
	started bool
	// keepsInterned is set in an interpreter that makes what others share:
	// internedAge would take strings out of its table.
	keepsInterned bool

	// fs_codec is the codec of the file names (CPython's
	// interp->unicode.fs_codec).
	fs_codec _Py_unicode_fs_codec

	// staticSubclasses are the subclasses of each static type that are
	// heap types of this interpreter (CPython's managed static type state).
	staticSubclasses map[*TypeObject][]weak.Pointer[TypeObject]

	// basesChanges are the assignments of __bases__ under way (type_set_bases).
	basesChanges []*basesChange

	// nextVersionTag is the version tag of the next heap type that gets one.
	nextVersionTag uint32

	excState excState

	// codecs is the codec state (CPython's interp->codecs, codecs.go).
	codecs codecs_state

	// unicode is the state of str (CPython's interp->unicode,
	// unicode_codecs2.go).
	unicode _Py_unicode_state

	// sreState is the state of the _sre module (sre.go), made when first
	// needed. It is what sreStates kept in the weak-keyed map: the state
	// lives as long as its interpreter either way.
	sreState *_sremodulestate

	// decimalState and pickleState are the states of the _decimal and
	// _pickle modules (decimalmodule.go, picklemodule.go), made when first
	// needed, which live as long as their interpreter.
	decimalState *decimalState
	pickleState  *PickleState

	// sysState is what CPython keeps for the sys module in its interpreter
	// state (sysmodule.go), made when first needed.
	sysState atomic.Pointer[sysState]

	// extSlots are the values of the InterpSlots (extapi_state.go), by slot
	// index: the states of most extension modules, in the vm and outside.
	extSlots []unsafe.Pointer

	// codeVersion counts the code objects made (CPython's
	// func_state.next_version is per function; code versions number the
	// code objects for caches).
	codeVersion uint32

	// simpleCallCaches are the adaptive call cache entries whose strong
	// function references the frame sweep must drop.
	simpleCallCaches map[pythonCallSimpleCacheKey]struct{}

	// aotEnv is what the closures of compiled code found and watch
	// (aot_closure.go); nil until the first check.
	aotEnv *aotEnv

	// youngCaches are the functions whose inline caches may be dropped, and
	// youngCacheCount is the number of their caches (codecaches.go).
	youngCaches     []*PyCodeObject
	youngCacheCount int
	bodyCaches      bodyCaches // the caches that module and class bodies borrow

	// importlib is the importlib._bootstrap module once the import system
	// is set up (CPython's interp->imports.importlib), else NULL.
	importlib Value
	// importlibFns are functions of it (import_present.go).
	importlibFns importlibFunctions

	// embeddedProgramGlobals are the globals of the bootstrap of the
	// importer of the program of an orochi-compile binary
	// (installEmbeddedProgram), whose _EmbeddedFileLoader is __main__'s
	// loader; NULL in other runs.
	embeddedProgramGlobals Value

	// programFiles are the files of that program for open, stat and their
	// like (program_files.go), or nil.
	programFiles *programFiles

	// interactiveSrcCount numbers the sources of interactive runs that go
	// to linecache (CPython's _interactive_src_count).
	interactiveSrcCount int

	// importFunc is the builtins' __import__, which importlib passes to
	// itself (CPython's interp->imports.import_func).
	importFunc Value

	// importLock is the import lock (CPython's interp->imports.lock).
	importLock _PyRecursiveMutex

	// cachedObjects holds the objects CPython caches per interpreter in
	// interp->cached_objects (typevarobject.go).
	cachedObjects _Py_interp_cached_objects

	// imports holds the rest of CPython's interp->imports (import.go).
	// orochi: importlib, importFunc and importLock above are fields of it
	// in C.
	imports _import_state

	// sysdictCopy and builtinsCopy are the copies of the dicts of sys and
	// builtins made while they are set up, which an import of sys or
	// builtins after its deletion from sys.modules starts from (CPython's
	// interp->sysdict_copy and interp->builtins_copy).
	sysdictCopy  *DictObject
	builtinsCopy *DictObject

	// threadsMain is the thread state running the interpreter's program
	// (__main__), else nil (CPython's interp->threads.main).
	threadsMain atomic.Pointer[ThreadState]

	// signals is what the interpreter keeps of the signals of its run
	// (signalmodule.go).
	signals interp_signals

	// threads holds the other fields of CPython's interp->threads: the
	// list of the interpreter's thread states (pystate_threads.go).
	threads pythreads

	// ceval is the state of the interpreter's evaluation loop: its GIL and
	// its pending calls (CPython's interp->ceval, ceval_gil.go).
	ceval _ceval_state

	// monitoring is the PEP 669 state (CPython's interp->monitors and
	// monitoring_* fields; monitoring.go).
	monitoring monitoringState

	// sysTracingThreads and sysProfilingThreads count the thread states with
	// a trace or profile function (CPython's sys_tracing_threads and
	// sys_profiling_threads).
	sysTracingThreads   int
	sysProfilingThreads int

	// _gil is the interpreter's own GIL, which ceval.gil points to
	// (CPython's interp->_gil).
	_gil _gil_runtime_state

	// warnings is the state of the warnings machinery (CPython's
	// interp->warnings, Python/_warnings.c).
	warnings WarningsState

	// contextState is interp->context_watchers,
	// interp->active_context_watchers and the empty hamt
	// (context.go, hamt.go).
	contextState _PyContextInterpState

	// atexit is the atexit state (CPython's interp->atexit, atexitmodule.go).
	atexit atexit_state

	// gc is the state of the collector and the queue of the weak
	// references whose referents Go has collected (CPython's interp->gc,
	// gcmodule.go).
	gc _gc_runtime_state

	// ast is the state of the _ast module (CPython's interp->ast,
	// python_ast.go).
	ast ast_state

	config interpConfig
	// configMu guards the fields of config that change after the start-up,
	// PyConfig.Environ (posix_setenv, posix_unsetenv) and IntMaxStrDigits
	// (_PySys_SetIntMaxStrDigits), whose writers hold the GIL as well,
	// against the copy of config that new_interpreter makes without the
	// GIL (orochi's: see new_interpreter).
	configMu sync.Mutex

	// asyncioTasksHead is the list of the asyncio tasks whose thread state
	// ended while they were registered (interp->asyncio_tasks_head), and
	// asyncioTaskNodeFree the interpreter's free nodes (orochi's, to avoid
	// an allocation for every task registration). They are last so that
	// the fields the eval loop reads keep their offsets.
	asyncioTasksHead    asyncioTaskNode
	asyncioTaskNodeFree *asyncioTaskNode

	// fin is the state of the finalizers of the interpreter's objects
	// (finalize.go).
	fin finalizerState

	// attrTable is the second level of the attribute caches (orochi's;
	// attrtable.go), or nil before the first use.
	attrTable       *attrTable
	attrTableMisses int // before it was made

	// plainValueChanges counts the calls of plainValuesChanged.
	plainValueChanges int

	// handleRun is what callHandle knows about asyncio's handles (orochi's;
	// asyncio_handlerun.go), or nil.
	handleRun *handleRunCache

	// staticDicts are the interpreter's dicts of the static types, by their
	// staticIndex, made when first looked up (CPython's
	// interp->types.builtins[i].tp_dict; static_shared.go).
	staticDicts []*DictObject

	// classLayouts are the layouts of classes that derive from a static type
	// (classLayout).
	classLayouts map[classLayoutKey]*layout

	// slotNames are the interned strs of the names of slotdefs.
	slotNames []*StrObject
	// objreduce is object.__dict__['__reduce__'] in the interpreter
	// (_Py_INTERP_CACHED_OBJECT(interp, objreduce)).
	objreduce Value

	// next is the next interpreter of the runtime's list, older than
	// this one (CPython's interp->next).
	next *Interpreter

	// id is the interpreter's ID, 0 for the main interpreter, and
	// idRefcount and requiresIdref the references to it
	// (_PyInterpreterState_IDIncref).
	id            int64
	idRefcount    atomic.Int64
	requiresIdref int

	// starting, sessions, leaving, ending, endDeferred, deleting and changedBy
	// order the threads that use the interpreter and the one that ends it
	// (orochi's; interplife.go).
	starting    atomic.Bool
	sessions    int
	leaving     int
	ending      bool
	endDeferred bool
	deleting    bool
	changedBy   *runThread

	// _whence says what made the interpreter (_PyInterpreterState_WHENCE_*).
	_whence int

	/* Has been initialized to a safe state.

	   In order to be effective, this must be set to 0 during or right
	   after allocation. */
	_initialized int
	/* Has been fully initialized via pylifecycle.c. */
	_ready     int
	finalizing int

	/* Reference to the _PyRuntime global variable. This field exists
	   to not have to pass runtime in addition to tstate to a function.
	   Get runtime from tstate: tstate->interp->runtime. */
	// orochi: the runtime of the interpreter's run, which
	// interp.config.runtime is too (pylifecycle.go); an interpreter that
	// no run made (newInterpreter) has a runtime of its own, and no
	// config.runtime.
	runtime *_PyRuntimeState

	/* Set by Py_EndInterpreter().

	   Use _PyInterpreterState_GetFinalizing()
	   and _PyInterpreterState_SetFinalizing()
	   to access it, don't access it directly. */
	_finalizing atomic.Pointer[ThreadState]

	// featureFlags are the interpreter's Py_RTFLAGS_* (interpconfig.go),
	// which its configuration sets (init_interp_settings).
	featureFlags uint64

	// sandbox is the interpreter's allow-list of files, hosts and
	// subprocesses (orochi's; sandbox.go), or nil. It is set before the
	// interpreter runs Python code and does not change; a subinterpreter
	// made from this one gets the same (new_interpreter), with a Retain
	// that sandboxRetained records and PyInterpreterState_Delete
	// releases. The main interpreter's is the run's, which releases it.
	sandbox         *Sandbox
	sandboxRetained bool

	// dict is the interpreter's dict of PyInterpreterState_GetDict, made
	// when it is first asked for (nil until then).
	dict *DictObject

	// xi is the interpreter's cross-interpreter state (CPython's
	// interp->xi, crossinterp.go).
	xi _PyXI_state_t

	// threadsCtx is the context of the threads that Python code starts in
	// the interpreter, with threadsGrace for their handlers, or nil
	// (orochi's; PyInterpreterState_WatchThreads in cancel.go).
	threadsCtx   context.Context
	threadsGrace time.Duration
	// endingPipe is the interrupt fd of its threads (cancel_at_end).
	endingPipe endingPipe
	// left are the files that the threads that end with it use (runtime_end.go).
	left leftOpen

	// sockScratch holds memory that recv fills (sock_recv_scratch). Go drops
	// what is not used between two collections.
	sockScratch sync.Pool

	// sslPlain holds the buffers of the TLS connections (sslPlainBuf), which
	// can outlive the interpreter. It is nil until there is one.
	sslPlain *sync.Pool

	// dbm is the open databases of the _dbm module (dbmmodule_darwin.go).
	dbm dbm_interp_state

	// hostAsync is the state of the coroutine functions of the host
	// (hostasync.go), or nil.
	hostAsync *hostAsync

	// memoryviewNearMisses counts the searches of the objects near the
	// running code that found no memoryview, since the last one that did
	// (memoryviewScanNear in memoryview_exports.go).
	memoryviewNearMisses int
}

// interpConfig holds the settings of an interpreter that the runtime reads:
// the parts of CPython's PyConfig in use.
type interpConfig struct {
	// PyConfig is the configuration of the interpreter (CPython's
	// interp->config, which _PyInterpreterState_GetConfig returns):
	// pycore_create_interpreter (pylifecycle.go) copies the configuration
	// that Py_InitializeFromConfig read, and new_interpreter that of the
	// interpreter that makes a subinterpreter, and they fill the fields
	// below from it. An interpreter made by newInterpreter (the tests')
	// alone has a zero PyConfig (nil streams and Environ: the process's).
	PyConfig

	// bytesWarning is the count of -b options: 1 warns about comparing
	// bytes with str or int, 2 raises (sys.flags.bytes_warning).
	bytesWarning int

	// safePath is -P (sys.flags.safe_path).
	safePath bool

	// sysPath0 is the path that sys.path[0] starts as, when haveSysPath0
	// is set (CPython's sys_path_0).
	sysPath0     string
	haveSysPath0 bool
}

// ThreadState is the state of a thread running Python code: CPython's
// PyThreadState.
type ThreadState struct {
	// regcheck is the regcheck build's state of the thread, empty in the others.
	regcheck regcheckState

	// prev and next link the thread states of the interpreter, newest
	// first (interp.threads.head; pystate_threads.go).
	prev *ThreadState
	next *ThreadState

	interp *Interpreter

	// genFree are the frames that wait for a generator (genframe.go).
	genFree [genSizes]genFreeList

	// errno is C's errno, which is per thread as a thread state is: the
	// functions that set errno in C set it, and their callers read it
	// (see the top of fileutils.go).
	errno int

	// status records the stages of the thread state's life (CPython's
	// _status bit fields).
	status _PyThreadState_status

	// holdsGil is set while the thread state holds the GIL (CPython's
	// holds_gil).
	holdsGil bool

	// thread is what the thread states of the thread share: ownThread of
	// the first of them. closesEnded is set while the thread state closes
	// a run that has ended, and may take its GILs. cancelShared is cancel
	// for the end of the run, which another thread makes. (orochi's:
	// runtime_end.go.)
	thread       *runThread
	ownThread    runThread
	closesEnded  bool
	cancelShared atomic.Pointer[ThreadCancel]
	// ending wakes the waits of a started thread that has no cancellation when
	// the interpreter is finalized, or nil (orochi's: cancel_at_end).
	ending atomic.Pointer[ThreadCancel]
	// lockFd is 1 more than the descriptor whose lock the thread waits for in
	// the kernel, or 0 (orochi's: ioInUse).
	lockFd int

	// sqliteTLS is the modernc.org/libc TLS of this thread when _sqlite3 is
	// in use (orochi's; sqlite3module.go). It is an unsafe.Pointer so the
	// interpreter core does not import libc in orochi_nosqlite builds; it
	// still is a GC-scanned pointer, written only by this thread.
	sqliteTLS unsafe.Pointer
	// sqliteID is the number of its TLSs: each greenlet has one of its own.
	sqliteID int32
	// sqliteWaits is not nil while the thread waits for a mutex of SQLite, and stays
	// set when it ends there: the number of the TLS that has the mutex.
	sqliteWaits atomic.Pointer[int32]
	// sqliteCalls are the calls of SQLite that a greenlet is in and that the
	// cancellation of no Run ends, the innermost last, to end them when it is
	// unwound.
	// sqliteCallbacks are the connections that SQLite called Python code for, the
	// innermost last, and sqliteCompiles those of them that compile a statement.
	// (greenletobject.go)
	sqliteCalls                     []cancelUnblocker
	sqliteCallbacks, sqliteCompiles []uintptr
	// sqliteRuns are the connections of the calls of SQLite that run or compile a
	// statement of the program and that the thread is in, with all its greenlets
	// (sqlite3guard.go).
	sqliteRuns []uintptr
	// unwinds is set while a greenlet is unwound (greenletThread.end).
	unwinds bool
	// bareRelease is set while the release of a buffer leaves out the method
	// __release_buffer__ (finalizeBare).
	bareRelease bool

	// whence says what made the thread state (_PyThreadState_WHENCE_*).
	whence int

	// state is _Py_THREAD_DETACHED, _Py_THREAD_ATTACHED,
	// _Py_THREAD_SUSPENDED or _Py_THREAD_SHUTTING_DOWN. Other threads read
	// it (_PyThreadState_MustExit).
	state atomic.Int32

	// dict stores per-thread state (PyThreadState_GetDict), or NULL.
	dict Value

	// nameEntry and builtinsEntry say where the globals of the last new function
	// had __name__ and __builtins__ (dictGetNear).
	nameEntry, builtinsEntry int32

	// lazyImports is the set of lazy import placeholders this thread is
	// resolving (CPython's lazy_imports of _PyThreadStateImpl), or NULL.
	lazyImports Value

	// asyncExc is the asynchronous exception to raise (CPython's
	// async_exc, which _Py_atomic_exchange_ptr swaps): nil or a pointer to
	// it (PyThreadState_SetAsyncExc).
	asyncExc atomic.Pointer[Value]

	// sigIntrs counts the signals with a Python handler that were sent to
	// this thread (signal.pthread_kill) when it is not the thread that
	// handles signals: each ends the wait of its time.sleep, which then
	// checks the signals and goes on, as EINTR does in C.
	sigIntrs atomic.Uint64

	// threadId is the identifier of the thread the thread state is bound
	// to, and nativeThreadId its native identifier (CPython's thread_id
	// and native_thread_id; see PyThread_get_thread_ident).
	threadId       PyThread_ident_t
	nativeThreadId PyThread_ident_t

	// id is the unique id of the thread state in its interpreter.
	id uint64

	// threadingLocalKey and threadingLocalSentinel are the localdummy
	// objects of _thread._local for this thread (threadmodule.go), or NULL.
	threadingLocalKey      Value
	threadingLocalSentinel Value

	// threadName is the name of the thread that _thread.set_name gave it
	// (threadmodule.go): what CPython gives the OS thread with
	// pthread_setname_np. The thread states bound to the same thread share
	// it (_PyThreadState_NewBoundTo, _PyThreadState_BindTo), as they share
	// the OS thread in CPython.
	threadName *pythreadName

	// currentException is the exception being raised (NULL when none):
	// CPython's current_exception.
	currentException Value

	// excFresh is whether currentException was made by the interpreter just now,
	// so that nothing else refers to it, and heldFrame and heldPc are the frame
	// and the instruction that raised the exception of heldItem, when its
	// traceback entry is held back (heldtraceback.go).
	excFresh  bool
	heldFrame *_PyInterpreterFrame
	heldItem  *errStackItem
	heldPc    int

	// excInfo is the exception being handled, which sys.exception() returns:
	// the top of CPython's exc_info stack.
	excInfo *errStackItem
	// handlersEnd, if it is not nil, is the item of the exc_info stack from
	// which on the handlers are not those of the running code
	// (interrupt_outside, orochi's).
	handlersEnd *errStackItem

	// excState is the bottom of the exc_info stack: the exception handled
	// outside generators (CPython's exc_state).
	excState errStackItem

	// pyRecursionRemaining counts down the Python calls left before
	// RecursionError: CPython's py_recursion_remaining.
	pyRecursionRemaining int

	// cRecursionRemaining counts down the calls of Go code that recurse
	// (repr of nested containers, comparisons, ...) left before
	// RecursionError.
	cRecursionRemaining int

	// insistsOnGIL is set by PyThreadState_InsistOnGIL. Only the thread uses it.
	insistsOnGIL bool

	// visitsLook makes the visits of the items of containers look whether to
	// raise the interrupt of the cancelled Run or MemoryError
	// (_Py_CheckVisit). The end of the Run's context, that of its grace and
	// the memory limit set it on goroutines of their own (cancel.go,
	// memlimit.go).
	visitsLook atomic.Bool

	// memoryVisits counts the visits since the memory limit has set
	// _PY_MEMORY_BIT (cancel_visits). Only the thread uses it.
	memoryVisits int

	// memoryRest is how many checks with _PY_MEMORY_BIT still raise nothing after
	// a MemoryError, and memoryRested the shortage (memShortages) that had its rest
	// (mem_raised). Only the thread uses them.
	memoryRest   int
	memoryRested uint64

	// recursionHeadroom is set while a RecursionError is being raised.
	recursionHeadroom int

	// dyingQueues are the queues between interpreters that _queue_free is to
	// clear.
	dyingQueues []*_queue

	// reprStack holds the containers whose repr is being computed:
	// CPython's Py_Repr list of the thread state dict.
	reprStack []Value

	// currentFrame is the frame running Python code, or nil.
	currentFrame *_PyInterpreterFrame

	// evalBreakerBits asks the interpreter loop to stop at the next
	// backward jump or call for the work _Py_HandlePending does (CPython's
	// eval_breaker). Other goroutines may set it. The low 32 bits are the
	// events of _Py_HandlePending; _PY_MONITORING_ACTIVE_BIT, above them,
	// mirrors monitoringActive, so that a frame entry tests both with one load.
	evalBreakerBits atomic.Uint64

	// monitoringActive is set on every thread state while a tool has events
	// (monitoring.go). The calls and frame entries that evalFast makes go
	// through the driver then, which instruments the callee and fires its
	// entry events; CPython keeps the instrumentation version in the high
	// bits of eval_breaker for its RESUME check. It is a field of its own
	// here, so that the checks of the back edges stay one compare with zero.
	monitoringActive bool

	// enterOp is the operation of the instruction that is an OpEnterSpecial for its
	// next trip (enterSpecialOf).
	enterOp bytecode.Op

	// aotThrow is set by AOTContinueError (aot.go) for the
	// _PyEval_EvalFrameDefault with throwflag that it makes, which the
	// error of a callee leads to, not a throw: it fires no PY_THROW event.
	aotThrow bool
	// aotRefused is set from the refusal of a call at its site by compiled
	// code (aotCallSite) until the interpreter makes the call, so that it does
	// not ask again on its way.
	aotRefused bool

	// libcCtype is the LC_CTYPE locale of the C library that this thread
	// uses instead of the run's, while it decodes a string of another
	// category of the locale (libc_change_locale in libc_locale.go).
	libcCtype sre_ctype

	// sreCtxs and sreWords are the memory of the data stack of the last
	// _sre state this thread finished (state_give_memory in sre.go), which the
	// next one on this thread takes, as C's next allocation of a data
	// stack gets the memory that the last one gave back.
	// sreMarks is the memory of the marks of that state.
	sreCtxs  []*sre_ucs_match_context
	sreWords []int
	sreMarks []int

	// trigCache is the last sine and cosine computed by the math module on
	// this thread. The functions are pure, and the key comparison is by
	// bits so that -0 and NaN payloads keep their exact behavior.
	// trigCacheMask bit 0 is sin and bit 1 cos. trigPairScore is a small
	// saturation score of recent sin/cos pairs at the same angle; it decides
	// whether a new angle uses the shared sincos path.
	trigCacheX     uint64
	trigCacheSin   float64
	trigCacheCos   float64
	trigCacheMask  uint8
	trigPairScore  int8
	trigCacheValid bool

	// asyncGenFirstiter and asyncGenFinalizer are the hooks of
	// sys.set_asyncgen_hooks(), or NULL.
	asyncGenFirstiter Value
	asyncGenFinalizer Value

	// contextState is tstate->context and tstate->context_ver
	// (contextvars, context.go).
	contextState _PyContextThreadState

	// coroutineOriginTrackingDepth is
	// sys.get_coroutine_origin_tracking_depth().
	coroutineOriginTrackingDepth int

	// datastack is the chunk of the frames' localsplus in use and
	// spareChunk an emptied chunk kept for reuse. frameChunks is the first
	// chunk of frame structs and framestack the chunk pushes use.
	datastack   *datastackChunk
	spareChunk  *datastackChunk
	frameChunks *frameChunk
	framestack  *frameChunk

	// aotArgs is the buffer of aotArgs (aot_callx.go).
	aotArgs []Value

	// heldResults are the results of instructions that run a callback or a
	// signal handler before they store them (holdResult in ceval_gil.go).
	heldResults []Value

	// sortState is the MergeState that the thread's next list.sort uses
	// (list_sort_impl).
	sortState *MergeState
	// wordSort is the state of the thread's next sort by words.
	wordSort *wordSort

	// asyncioRunningLoop and asyncioRunningTask are the running loop and
	// task of this thread, and asyncioTasksHead its registered asyncio
	// tasks (_PyThreadStateImpl.asyncio_running_loop,
	// asyncio_running_task and asyncio_tasks_head).
	asyncioRunningLoop Value
	asyncioRunningTask Value
	asyncioTasksHead   asyncioTaskNode

	// hostWorkStarted says that the thread has started works of coroutine
	// functions of the host (hostasync.go) since it last let others run before
	// a wait (gil_lets_others_run).
	hostWorkStarted bool

	// tracing suppresses monitoring callbacks inside monitoring callbacks,
	// and whatEvent is the event being reported (CPython's tracing and
	// what_event). traceObj and profileObj are this thread's sys.settrace
	// and sys.setprofile functions (c_traceobj and c_profileobj).
	tracing    int
	whatEvent  int
	traceObj   Value
	profileObj Value

	// whatFrame is the frame of the event being reported: the only frame
	// whose f_lineno a callback may set (a frame suspended in a call, or an
	// older frame of the chain, resumes at the instruction it called from,
	// which CPython does not protect and orochi refuses).
	whatFrame *_PyInterpreterFrame

	// monitoringArgs is the array for the arguments of a callback, nil while
	// one runs (monitoringFire).
	monitoringArgs *[monitoringMaxArgs]Value

	// embeddedPyc is the pyc file of the embedded standard library that
	// _embedded_read returned last on this thread (embedded_stdlib.go).
	embeddedPyc embeddedPycRead

	// ctx is the context of the Run of the thread, and cancel the
	// cancellation by it, while the context can be done or the Run has a
	// step budget (cancel.go), whose handlers have cancelGrace. Only the
	// thread uses them. They are last, after the fields that the
	// interpreter loop reads.
	ctx         context.Context
	cancel      *ThreadCancel
	cancelGrace time.Duration
	// runHome is the thread state of the Run of the thread when the thread
	// attached this one in its place, in another interpreter
	// (cancel_handover), and nil for the Run's own: the home of a
	// cancellation that this one makes (cancel_new), to which it goes
	// back (cancel_return).
	runHome *ThreadState
	// cancelExc is the interrupt of the cancellation that the thread state
	// raised, a KeyboardInterrupt of its interpreter (cancel.go).
	cancelExc Value
	// heldDepth is how deep calls of held_getattr nest.
	heldDepth int

	// steps counts the steps of the Run of the thread while it has a
	// budget, which runs out when they pass stepsLimit; stepsErr is the
	// error of the Run then. While the code that Go's collector queued
	// runs (stepsCollector calls deep), steps and stepsLimit are its own,
	// and stepsOther and stepsOtherLimit hold those of the Run's other
	// code; at other times they hold the collector's (steps.go). Only the
	// thread uses them.
	steps           int64
	stepsLimit      int64
	stepsOther      int64
	stepsOtherLimit int64
	stepsCollector  int
	stepsErr        error

	// finalizers is the number of finalizers of the queue that the thread
	// runs, one inside the other, and finalizing the innermost. rawFile is
	// above zero while the thread has the lock of a buffered file and calls
	// its FileIO (dropped.go).
	finalizers int
	finalizing *finalizerCall
	// lateFrame is the frame that the innermost finalizer or callback of a
	// weak reference that the thread runs has interrupted, or nil
	// (lateWarning).
	lateFrame *_PyInterpreterFrame
	// finalizerPass is the number of the pass over the queue that the thread
	// makes, or 0 (finalizerState.pass).
	finalizerPass uint64
	// weakrefPass is the same for the callbacks of weak references
	// (runWeakrefQueue).
	weakrefPass uint64
	rawFile     int
	// noNative is finalizerState.added when this thread last found nothing in
	// the queue for runQueueNative.
	noNative uint64
	// waitedFor is the number of a finalizer of another thread, and
	// waitsInVain how often this one has waited for it and gone on without it
	// (finalizerState.waitForOthers).
	waitedFor   uint64
	waitsInVain int
	// waitsFor is the thread that runs that finalizer, during such a wait.
	waitsFor *ThreadState
	// finalizersRest is the time until which the thread leaves the queue to the
	// others, or zero (finalizerState.handOver).
	finalizersRest time.Time
	// wantsGIL is set while the thread waits for the GIL, to run Python code.
	wantsGIL atomic.Bool
	// waitsLong is set while the thread lets go of the GIL for a wait that takes time,
	// and gilWaited is the time in microseconds that it has let others run before it
	// takes the GIL (orochi's: gil_handover.go).
	waitsLong bool
	gilWaited uint64
	// idleCollector says that the thread state is one of idlegc.go.
	idleCollector bool
	// checkedFrames are the frames whose periodic check runs (_Py_HandlePending),
	// for python_sweep_stack. There is more than one when the handler of a signal,
	// which runs in the check, comes to a check of its own.
	checkedFrames []*_PyInterpreterFrame

	// sandboxPins are the descriptors that the AF_UNIX addresses of the
	// socket calls that run name, in a sandbox (sandbox_unix.go's
	// UnixAddr), those of a call within another one last: each call closes
	// its own (sandboxUnpin).
	sandboxPins []int

	// sandboxSQLite is the last refusal of the SQLite authorizer of a
	// sandbox on this thread (sqlite3sandbox.go).
	sandboxSQLite sandboxSQLiteDenial

	// hostScope is the scope of the bindings of host instances that the
	// host made on this thread state (hosttype.go), or nil until the first
	// one: PyThreadState_HostScope makes it, and PyThreadState_Clear and
	// PyThreadState_EndHostScope end it.
	hostScope *HostScope

	// hostMarks are the marks of the functions of the host that run on the thread,
	// hostDepth is how many run, one in the other, in the running greenlet, and hostCall
	// counts the marks (runtime_unwind.go).
	hostMarks []HostMark
	hostDepth int32
	hostCall  uint32

	// aotRec is the deopt buffer of the frameless compiled code that runs on
	// the thread (aot_fast.go), nil until its first record.
	aotRec *AOTRec

	// aotEnv is the interpreter's (aot_closure.go), nil until the thread's
	// first check.
	aotEnv *aotEnv

	// greenlets is what the thread keeps for its greenlets (greenletobject.go),
	// nil until it uses the module greenlet.
	greenlets *greenletThread

	// memoryWaits is not 0 while _PY_MEMORY_BIT waits for the end of what asyncio
	// does (memory_waits). Only the thread uses it.
	memoryWaits uint64

	// heldBuffers are the buffers of methods __buffer__ that functions of Go
	// code hold while they run (memoryview_hold_buffer).
	heldBuffers []*PyBufferWrapper
}

// errStackItem is an entry of the stack of exceptions being handled:
// CPython's _PyErr_StackItem.
type errStackItem struct {
	excValue *Object // the exception, None or nil
	previous *errStackItem
}

// Default limits.
const (
	defaultRecursionLimit  = 1000
	defaultCRecursionLimit = 10000
	defaultMaxStrDigits    = 4300 // _PY_LONG_DEFAULT_MAX_STR_DIGITS
)

/* --- Include/internal/pycore_interp.h --------------------------------- */

// The values of Interpreter._whence: what made the interpreter.
const (
	_PyInterpreterState_WHENCE_NOTSET      = -1
	_PyInterpreterState_WHENCE_UNKNOWN     = 0
	_PyInterpreterState_WHENCE_RUNTIME     = 1
	_PyInterpreterState_WHENCE_LEGACY_CAPI = 2
	_PyInterpreterState_WHENCE_CAPI        = 3
	_PyInterpreterState_WHENCE_XI          = 4
	_PyInterpreterState_WHENCE_STDLIB      = 5
	_PyInterpreterState_WHENCE_MAX         = 5
)

// _PyInterpreterState_GetFinalizing returns the thread state that ends
// interp (Py_EndInterpreter, or _Py_Finalize for the main interpreter), or
// nil.
func _PyInterpreterState_GetFinalizing(interp *Interpreter) *ThreadState {
	return interp._finalizing.Load()
}

// _PyInterpreterState_SetFinalizing records the thread state that ends
// interp. orochi: C's _finalizing_id, the identifier of its thread, has no
// reader.
func _PyInterpreterState_SetFinalizing(interp *Interpreter, tstate *ThreadState) {
	interp._finalizing.Store(tstate)
}

/* --- Python/pystate.c -------------------------------------------------- */

/*************************************/
/* the per-interpreter runtime state */
/*************************************/

//----------
// lifecycle
//----------

/* Calling this indicates that the runtime is ready to create interpreters. */

// _PyInterpreterState_Enable lets runtime make interpreters.
func _PyInterpreterState_Enable(runtime *_PyRuntimeState) PyStatus {
	interpreters := &runtime.interpreters
	interpreters.next_id = 0
	return _PyStatus_OK()
}

// alloc_interpreter returns a new interpreter in the state of C's static
// initializer _PyInterpreterState_INIT. orochi: Go's allocator does not
// fail, and the main interpreter is not allocated with the runtime
// (_main_interpreter). The static types are the process's (see
// initStaticTypes in typeobject.go): they are readied before the first
// interpreter, which keeps a dict for each (staticDicts).
func alloc_interpreter() *Interpreter {
	initStaticTypes()
	return &Interpreter{
		nshared:          shareLibraryCode(),
		typeCache:        start_type_cache(),
		_whence:          _PyInterpreterState_WHENCE_NOTSET,
		recursionLimit:   defaultRecursionLimit,
		intMaxStrDigits:  defaultMaxStrDigits,
		staticSubclasses: make(map[*TypeObject][]weak.Pointer[TypeObject]),
		nextVersionTag:   _Py_TYPE_BASE_VERSION_TAG,
		staticDicts:      make([]*DictObject, len(staticDictTypes)),
	}
}

/* Get the interpreter state to a minimal consistent state.
   Further init happens in pylifecycle.c before it can be used.
   All fields not initialized here are expected to be zeroed out,
   e.g. by PyMem_RawCalloc() or memset(), or otherwise pre-initialized.
   The runtime state is not manipulated.  Instead it is assumed that
   the interpreter is getting added to the runtime.

   Note that the main interpreter was statically initialized as part
   of the runtime and most state is already set properly.  That leaves
   a small number of fields to initialize dynamically, as well as some
   that are initialized lazily.

   For subinterpreters we memcpy() the main interpreter in
   PyInterpreterState_New(), leaving it in the same mostly-initialized
   state.  The only difference is that the interpreter has some
   self-referential state that is statically initializexd to the
   main interpreter.  We fix those fields here, in addition
   to the other dynamically initialized fields.
*/

// init_interpreter sets the fields of interp, which alloc_interpreter
// made, that make it an interpreter of runtime with the ID id, before
// next in the runtime's list.
func init_interpreter(interp *Interpreter, runtime *_PyRuntimeState, id int64,
	next *Interpreter, whence int) PyStatus {
	if interp._initialized != 0 {
		return _PyStatus_ERR("interpreter already initialized")
	}

	interp._whence = whence

	interp.runtime = runtime

	interp.id = id

	interp.idRefcount.Store(0)

	interp.next = next

	// We would call _PyObject_InitState() at this point
	// if interp->feature_flags were alredy set.

	_PyEval_InitState(interp)
	_PyGC_InitState(&interp.gc)
	// orochi: PyConfig_InitPythonConfig(&interp->config): the
	// configuration is copied in by pycore_create_interpreter and
	// new_interpreter, and an interpreter that no run made has a zero one
	// (see interpConfig). The type cache, the monitoring tools and the
	// code object generation start zero, and there are no allocator
	// queues, JIT executors or dtoa state (_PyType_InitCache,
	// mem_free_queue, the executor lists, _dtoa_state_INIT).
	asyncioLListInit(&interp.asyncioTasksHead) // llist_init(&interp->asyncio_tasks_head)
	// orochi: the frame sweep that follows each collection of Go's
	// (gcmodule.go).
	startFrameSweepSentinel(interp)

	interp._initialized = 1
	return _PyStatus_OK()
}

// _PyInterpreterState_New makes a new interpreter of runtime, which it
// adds to the runtime's list, and stores it in *pinterp. tstate is the
// thread state of the caller, nil when pycore_create_interpreter makes the
// main interpreter. orochi: the runtime is an argument (CPython's is
// _PyRuntime), and so is maker, a thread state of the calling thread, nil for the
// main interpreter (interps_of_ended_run).
func _PyInterpreterState_New(tstate *ThreadState, runtime *_PyRuntimeState, maker *ThreadState, pinterp **Interpreter) PyStatus {
	*pinterp = nil

	// tstate is NULL when pycore_create_interpreter() calls
	// _PyInterpreterState_New() to create the main interpreter.
	if tstate != nil {
		if _PySys_Audit(tstate, "cpython.PyInterpreterState_New") < 0 {
			return _PyStatus_ERR("sys.audit failed")
		}
	}

	/* We completely serialize creation of multiple interpreters, since
	   it simplifies things here and blocking concurrent calls isn't a problem.
	   Regardless, we must fully block subinterpreter creation until
	   after the main interpreter is created. */
	HEAD_LOCK(runtime)
	defer HEAD_UNLOCK(runtime)

	interpreters := &runtime.interpreters
	id := interpreters.next_id
	interpreters.next_id += 1

	// Allocate the interpreter and add it to the runtime state.
	var interp *Interpreter
	var status PyStatus
	old_head := interpreters.head
	if old_head == nil {
		// We are creating the main interpreter.
		interp = alloc_interpreter()

		interpreters.main = interp
	} else {
		if id < 0 {
			/* overflow or Py_Initialize() not called yet! */
			status = _PyStatus_ERR("failed to get an interpreter ID")
			goto error
		}
		if runtime.end.ended.Load() {
			// orochi: see interps_of_ended_run. The thread of the caller ends
			// when it wants a GIL.
			status = _PyStatus_ERR("the run has ended")
			goto error
		}

		interp = alloc_interpreter()
		interp.starting.Store(true) // orochi: interplife.go
		interp.changedBy = maker.thread
	}
	interpreters.head = interp

	status = init_interpreter(interp, runtime,
		id, old_head, _PyInterpreterState_WHENCE_UNKNOWN)
	if _PyStatus_EXCEPTION(status) {
		goto error
	}

	*pinterp = interp
	return _PyStatus_OK()

error:
	// orochi: free_interpreter: Go's collector frees the interpreter.
	return status
}

// PyInterpreterState_Delete removes interp, cleared, from its runtime with
// its thread states. tcur is the thread state of the caller, or nil: it is
// detached when it belongs to interp. orochi: there is no current thread
// state, and nothing to free (Go's collector frees the interpreter, its
// configuration and its thread states).
func PyInterpreterState_Delete(tcur *ThreadState, interp *Interpreter) {
	runtime := interp.runtime
	interpreters := &runtime.interpreters

	// XXX Clearing the "current" thread state should happen before
	// we start finalizing the interpreter (or the current thread state).
	if tcur != nil && interp == tcur.interp {
		/* Unset current thread.  After this, many C API calls become crashy. */
		_PyThreadState_Detach(tcur)
	}

	zapthreads(interp)

	// orochi: no reference totals or allocated blocks to account for
	// (_PyInterpreterState_FinalizeRefTotal and
	// _PyInterpreterState_FinalizeAllocatedBlocks).

	with_head_lock(runtime, func() {
		var p **Interpreter
		for p = &interpreters.head; ; p = &(*p).next {
			if *p == nil {
				Py_FatalError("PyInterpreterState_Delete: NULL interpreter")
			}
			if *p == interp {
				break
			}
		}
		if interp.threads.head != nil {
			Py_FatalError("PyInterpreterState_Delete: remaining threads")
		}
		*p = interp.next

		if interpreters.main == interp {
			interpreters.main = nil
			if interpreters.head != nil {
				Py_FatalError("PyInterpreterState_Delete: remaining subinterpreters")
			}
		}
	})
	interp_ends(interpreterWeakPointer(interp)) // orochi: interplife.go

	// orochi: a subinterpreter ends its use of the sandbox that it shares
	// (new_interpreter), now that it runs no more code.
	if interp.sandboxRetained {
		interp.sandboxRetained = false
		interp.sandbox.Release()
	}

	// orochi: _Py_qsbr_fini, _PyObject_FiniState, PyConfig_Clear and
	// free_interpreter: see above.
}

//----------
// accessors
//----------

// _PyInterpreterState_IsReady reports whether interp is fully initialized.
func _PyInterpreterState_IsReady(interp *Interpreter) bool {
	return !interp.starting.Load() && interp._ready != 0 // orochi: interplife.go
}

// _PyInterpreterState_GetWhence says what made interp
// (_PyInterpreterState_WHENCE_*).
func _PyInterpreterState_GetWhence(interp *Interpreter) int {
	return interp._whence
}

// _PyInterpreterState_SetWhence records what made interp.
func _PyInterpreterState_SetWhence(interp *Interpreter, whence int) {
	interp._whence = whence
}

//----------
// interp ID
//----------

// _PyInterpreterState_ObjectToID returns the interpreter ID idobj, an int,
// or -1 with an exception set.
func _PyInterpreterState_ObjectToID(ts *ThreadState, idobj Value) int64 {
	if !_PyIndex_Check(idobj) {
		PyErr_Format(ts, PyExc_TypeError,
			"interpreter ID must be an int, got %.100s",
			Py_TYPE(idobj).TpName)
		return -1
	}

	// This may raise OverflowError.
	// For now, we don't worry about if LLONG_MAX < INT64_MAX.
	id := PyLong_AsLongLong(ts, idobj)
	if id == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}

	if id < 0 {
		PyErr_Format(ts, PyExc_ValueError,
			"interpreter ID must be a non-negative int, got %R",
			idobj)
		return -1
	}
	return id
}

// PyInterpreterState_GetID returns the ID of interp, or -1 with
// RuntimeError set when interp is nil.
func PyInterpreterState_GetID(ts *ThreadState, interp *Interpreter) int64 {
	if interp == nil {
		PyErr_SetString(ts, PyExc_RuntimeError, "no interpreter provided")
		return -1
	}
	return interp.id
}

// _PyInterpreterState_GetIDObject returns the ID of interp as an int.
func _PyInterpreterState_GetIDObject(interp *Interpreter) Value {
	interpid := interp.id
	if interpid < 0 {
		return NULL
	}
	return PyLong_FromLongLong(interpid)
}

// _PyInterpreterState_IDIncref adds a reference to the ID of interp.
func _PyInterpreterState_IDIncref(interp *Interpreter) {
	interp.idRefcount.Add(1)
}

// _PyInterpreterState_IDDecref drops a reference to the ID of interp, and
// ends interp when it was the last one and interp requires the references
// (_PyInterpreterState_RequireIDRef). caller is a thread state of the
// calling thread, which it runs (attached) or not, or nil (a thread that
// orochi did not start). orochi: there is no current thread state: it is
// caller when caller is attached. The thread state that ends interp is
// bound to the thread of caller.
//
// orochi: a thread that drops the last reference while interp is being
// ended leaves interp to the end under way, as when interp's own
// Interpreter object is finalized at its end. CPython 3.15.3 starts a
// second Py_EndInterpreter of interp there, inside the first, which hangs
// (an interpreter whose last reference is its own, closed or left at the
// exit); orochi's finalizers run later than CPython's (finalize.go), so
// the last reference goes at the end more often. While code runs in interp,
// its end waits for that (interp_end_unreferenced).
func _PyInterpreterState_IDDecref(caller *ThreadState, interp *Interpreter) {
	refcount := interp.idRefcount.Add(-1) + 1

	if refcount == 1 && interp.requiresIdref != 0 {
		interp_end_unreferenced(caller, interp, false)
	}
}

// _PyInterpreterState_RequiresIDRef reports whether interp ends when the
// last reference to its ID goes.
func _PyInterpreterState_RequiresIDRef(interp *Interpreter) bool {
	return interp.requiresIdref != 0
}

// _PyInterpreterState_RequireIDRef sets whether interp ends when the last
// reference to its ID goes.
func _PyInterpreterState_RequireIDRef(interp *Interpreter, required bool) {
	if required {
		interp.requiresIdref = 1
	} else {
		interp.requiresIdref = 0
	}
}

//-----------------------------
// look up an interpreter state
//-----------------------------

func interp_look_up_id(ts *ThreadState, runtime *_PyRuntimeState, requested_id int64) *Interpreter {
	interp := runtime.interpreters.head
	for interp != nil {
		id := PyInterpreterState_GetID(ts, interp)
		if id < 0 {
			return nil
		}
		if requested_id == id {
			return interp
		}
		interp = PyInterpreterState_Next(interp)
	}
	return nil
}

/* Return the interpreter state with the given ID.

   Fail with RuntimeError if the interpreter is not found. */

// _PyInterpreterState_LookUpID returns the interpreter of the run of ts
// whose ID is requested_id, or nil with InterpreterNotFoundError set.
// orochi: the interpreters of the run of ts (CPython's of its one
// runtime).
func _PyInterpreterState_LookUpID(ts *ThreadState, requested_id int64) *Interpreter {
	var interp *Interpreter
	if requested_id >= 0 {
		runtime := ts.interp.runtime
		with_head_lock(runtime, func() {
			interp = interp_look_up_id(ts, runtime, requested_id)
		})
	}
	if interp == nil && PyErr_Occurred(ts) == nil {
		PyErr_Format(ts, PyExc_InterpreterNotFoundError,
			"unrecognized interpreter ID %lld", requested_id)
	}
	return interp
}

// _PyInterpreterState_LookUpIDObject is _PyInterpreterState_LookUpID for
// an ID that is an int.
func _PyInterpreterState_LookUpIDObject(ts *ThreadState, requested_id Value) *Interpreter {
	id := _PyInterpreterState_ObjectToID(ts, requested_id)
	if id < 0 {
		return nil
	}
	return _PyInterpreterState_LookUpID(ts, id)
}

/***********************************/
/* routines for advanced debuggers */
/***********************************/

// PyInterpreterState_Head returns the newest interpreter of runtime.
// orochi: the runtime is an argument (CPython's is _PyRuntime).
func PyInterpreterState_Head(runtime *_PyRuntimeState) *Interpreter {
	return runtime.interpreters.head
}

// PyInterpreterState_Main returns the main interpreter of runtime.
func PyInterpreterState_Main(runtime *_PyRuntimeState) *Interpreter {
	return _PyInterpreterState_Main(runtime)
}

// PyInterpreterState_Next returns the interpreter after interp in the
// list of its runtime.
func PyInterpreterState_Next(interp *Interpreter) *Interpreter {
	return interp.next
}

// _PyInterpreterState_Main returns the main interpreter of runtime.
func _PyInterpreterState_Main(runtime *_PyRuntimeState) *Interpreter {
	return runtime.interpreters.main
}

// _Py_IsMainInterpreterFinalizing reports whether interp is the main
// interpreter and its run is being finalized.
func _Py_IsMainInterpreterFinalizing(interp *Interpreter) bool {
	/* bpo-39877: Access _PyRuntime directly rather than using
	   tstate->interp->runtime to support calls from Python daemon threads.
	   After Py_Finalize() has been called, tstate can be a dangling pointer:
	   point to PyThreadState freed memory. */
	// orochi: Go's collector keeps the interpreter that the caller holds.
	return _PyRuntimeState_GetFinalizing(interp.runtime) != nil &&
		interp == _PyInterpreterState_Main(interp.runtime)
}

// nextCodeVersion returns a new version number for a code object.
func (interp *Interpreter) nextCodeVersion() uint32 {
	interp.codeVersion++
	return interp.codeVersion
}

// The indexes of Interpreter.commonConsts (CPython's pycore_opcode_utils.h).
const (
	CONSTANT_ASSERTIONERROR      = bytecode.CommonConstantAssertionError
	CONSTANT_NOTIMPLEMENTEDERROR = bytecode.CommonConstantNotImplementedError
	CONSTANT_BUILTIN_TUPLE       = bytecode.CommonConstantBuiltinTuple
	CONSTANT_BUILTIN_ALL         = bytecode.CommonConstantBuiltinAll
	CONSTANT_BUILTIN_ANY         = bytecode.CommonConstantBuiltinAny
	CONSTANT_BUILTIN_LIST        = bytecode.CommonConstantBuiltinList
	CONSTANT_BUILTIN_SET         = bytecode.CommonConstantBuiltinSet
	CONSTANT_NONE                = bytecode.CommonConstantNone
	CONSTANT_EMPTY_STR           = bytecode.CommonConstantEmptyStr
	CONSTANT_TRUE                = bytecode.CommonConstantTrue
	CONSTANT_FALSE               = bytecode.CommonConstantFalse
	CONSTANT_MINUS_ONE           = bytecode.CommonConstantMinusOne
	NUM_COMMON_CONSTANTS         = bytecode.NumCommonConstants
)

// evalBreaker reports whether the interpreter loop has work to do before
// it goes on (_Py_HandlePending).
func (ts *ThreadState) evalBreaker() bool { return uint32(ts.evalBreakerBits.Load()) != 0 }

// pendingBreaker is evalBreaker for the checks that are not steps of the
// budget of a Run (steps.go), CALL's _CHECK_PERIODIC of the calls of C
// functions: the bit of the budget alone leaves _Py_HandlePending nothing
// to do there. The interpreter loops, which the inliner gives only the
// smallest functions, open-code it or call _Py_HandlePending for nothing.
func pendingBreaker(ts *ThreadState) bool {
	b := uint32(ts.evalBreakerBits.Load())
	return b != 0 && b != _PY_STEPS_BIT
}

// _PY_MONITORING_ACTIVE_BIT is set in evalBreakerBits while monitoring has
// events (monitoringActive).
const _PY_MONITORING_ACTIVE_BIT = uint64(1) << 32

// entryBreaker is evalBreaker for a frame entry (CPython's RESUME): it is also
// set while monitoring has events, when the entered code may need instrumenting.
func (ts *ThreadState) entryBreaker() bool { return ts.evalBreakerBits.Load() != 0 }

// setMonitoringActive sets monitoringActive and its bit in evalBreakerBits.
func (ts *ThreadState) setMonitoringActive(on bool) {
	ts.monitoringActive = on
	if on {
		ts.evalBreakerBits.Or(_PY_MONITORING_ACTIVE_BIT)
	} else {
		ts.evalBreakerBits.And(^_PY_MONITORING_ACTIVE_BIT)
	}
}

/* Bits that can be set in PyThreadState.eval_breaker */
// orochi: the one that _Py_ScheduleGC sets (gcmodule.go); the others of
// Include/internal/pycore_ceval.h are in ceval_gil.go.
const _PY_GC_SCHEDULED_BIT = 1 << 4

// _PY_FRAME_SWEEP_BIT asks the thread holding the GIL to drop stale frame
// and datastack references after a Go GC cycle (orochi's bit). It is above
// the bits of CPython (_PY_EVAL_EVENTS_BITS): one of theirs would also ask
// for what that bit asks, as _PY_EVAL_PLEASE_STOP_BIT (1 << 5) asks the
// thread to detach and attach again.
const _PY_FRAME_SWEEP_BIT = 1 << 9

// PyThreadState_GetFrame returns the frame object of the running frame of
// tstate, or nil. orochi: making the frame object cannot fail, so C's
// PyErr_Clear() on failure disappears.
func PyThreadState_GetFrame(tstate *ThreadState) *PyFrameObject {
	f := _PyThreadState_GetFrame(tstate)
	if f == nil {
		return nil
	}
	frame := _PyFrame_GetFrameObject(f)
	return frame
}

func get_main_thread(interp *Interpreter) *ThreadState { return interp.threadsMain.Load() }

func set_main_thread(interp *Interpreter, ts *ThreadState) { interp.threadsMain.Store(ts) }

// _PyErr_SetInterpreterAlreadyRunning raises InterpreterError.
func _PyErr_SetInterpreterAlreadyRunning(ts *ThreadState) {
	PyErr_SetString(ts, PyExc_InterpreterError, "interpreter already running")
}

// _PyInterpreterState_SetRunningMain records that ts, the current thread
// state, runs interp's program. orochi: CPython reads the current thread
// state; here it is ts.
func _PyInterpreterState_SetRunningMain(ts *ThreadState, interp *Interpreter) int {
	if get_main_thread(interp) != nil {
		_PyErr_SetInterpreterAlreadyRunning(ts)
		return -1
	}
	if ts.interp != interp {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"current tstate has wrong interpreter")
		return -1
	}
	set_main_thread(interp, ts)

	return 0
}

// _PyInterpreterState_SetNotRunningMain records that interp's program has
// ended.
func _PyInterpreterState_SetNotRunningMain(interp *Interpreter) {
	set_main_thread(interp, nil)
}

// _PyInterpreterState_IsRunningMain reports whether interp runs its
// program.
func _PyInterpreterState_IsRunningMain(interp *Interpreter) bool {
	if get_main_thread(interp) != nil {
		return true
	}
	// Embedders might not know to call _PyInterpreterState_SetRunningMain(),
	// so their main thread wouldn't show it is running the main interpreter's
	// program.  (Py_Main() doesn't have this problem.)  For now this isn't
	// critical.  If it were, we would need to infer "running main" from other
	// information, like if it's the main interpreter.  We used to do that
	// but the naive approach led to some inconsistencies that caused problems.
	return false
}

// _PyThreadState_IsRunningMain reports whether ts runs its interpreter's
// program.
func _PyThreadState_IsRunningMain(ts *ThreadState) bool {
	interp := ts.interp
	// See the note in _PyInterpreterState_IsRunningMain() about
	// possible false negatives here for embedders.
	return get_main_thread(interp) == ts
}

// _PyInterpreterState_ReinitRunningMain forgets the thread running the
// program unless it is ts (after a fork).
func _PyInterpreterState_ReinitRunningMain(ts *ThreadState) {
	interp := ts.interp
	if get_main_thread(interp) != ts {
		set_main_thread(interp, nil)
	}
}

// _Py_GetMainModule returns sys.modules["__main__"], None when there is
// none, or NULL on error.
func _Py_GetMainModule(ts *ThreadState) Value {
	// We return None to indicate "not found" or "bogus".
	modules := _PyImport_GetModulesRef(ts, ts.interp)
	if modules.IsNULL() || Is(modules, Py_None) {
		return modules
	}
	var module Value
	PyMapping_GetOptionalItem(ts, modules, _Py_ID.__main__.value(), &module)
	if module.IsNULL() && PyErr_Occurred(ts) == nil {
		return Py_None
	}
	return module
}

// _Py_CheckMainModule checks that module, what _Py_GetMainModule returned,
// is a module, raising ModuleNotFoundError or ImportError if not.
func _Py_CheckMainModule(ts *ThreadState, module Value) int {
	if module.IsNULL() || Is(module, Py_None) {
		if PyErr_Occurred(ts) == nil {
			_PyErr_SetModuleNotFoundError(ts, _Py_ID.__main__.value())
		}
		return -1
	}
	if !Py_IS_TYPE(module, &PyModule_Type) {
		// The __main__ module has been tampered with.
		msg := PyUnicode_FromString("invalid __main__ module")
		if !msg.IsNULL() {
			PyErr_SetImportError(ts, msg, _Py_ID.__main__.value(), NULL)
		}
		return -1
	}
	return 0
}

// PyInterpreterState_GetDict returns the dict that interp keeps for
// extensions, made the first time.
func PyInterpreterState_GetDict(interp *Interpreter) Value {
	if interp.dict == nil {
		interp.dict = asDict(PyDict_New())
	}
	/* Returning NULL means no per-interpreter dict is available. */
	return interp.dict.value()
}
