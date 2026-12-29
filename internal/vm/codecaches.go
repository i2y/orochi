package vm

import (
	"math/bits"
	"sync"
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// The operations that have an inline cache: those whose caches most executions
// read, and those that read theirs seldom.
const (
	cacheHot = iota + 1
	cacheCold
)

var opCaches = [256]uint8{
	bytecode.OpLoadName:      cacheHot,
	bytecode.OpStoreName:     cacheHot,
	bytecode.OpLoadGlobal:    cacheHot,
	bytecode.OpStoreGlobal:   cacheHot,
	bytecode.OpLoadAttr:      cacheHot,
	bytecode.OpLoadMethod:    cacheHot,
	bytecode.OpStoreAttr:     cacheHot,
	bytecode.OpCall:          cacheHot,
	bytecode.OpCallKw:        cacheHot,
	bytecode.OpLoadSpecial:   cacheHot,
	bytecode.OpLoadSuperAttr: cacheHot,
	bytecode.OpGetItem:       cacheCold,
}

// hasCache reports whether the instructions of the generic operation op have an
// inline cache.
func hasCache(op bytecode.Op) bool { return opCaches[op] != 0 }

// noCaches is what coInline points to in code without such an instruction that
// is ready to run. Nothing reads or writes it.
var noCaches inlineCache

// inlineCaches returns the inline caches of co.
func (co *PyCodeObject) inlineCaches() []inlineCache {
	if co.coInline == nil {
		return nil
	}
	return unsafe.Slice(co.coInline, co.coInlineCount)
}

// numberCaches gives the instructions that have an inline cache the index of
// it, and returns how many caches there are. Those that run most come first, so
// that they are close together in memory. Instructions past the first maxSites
// get the index of the one that nothing fills.
func numberCaches(instrs []bytecode.Instr) int32 {
	n := 0
	for temperature := uint8(cacheHot); temperature <= cacheCold; temperature++ {
		for i := range instrs {
			if in := &instrs[i]; opCaches[in.Op] == temperature {
				in.Cache = uint16(min(n, maxSites))
				n++
			}
		}
	}
	return int32(min(n, maxSites+1))
}

// Most functions that a program runs while it starts never run again, or not
// before their caches would have to be filled anew, and the inline caches
// of their instructions are more memory than everything else of them. So
// the caches of a function are dropped again when many functions have run
// since, unless a frame is running it. The next call makes them again
// (codeReady), and a function that has come back maxCacheDrops times keeps
// them. This does not depend on when Go's collector runs: a small program, or
// a loop of a large one, runs as it would without it.
const (
	// youngCachesMax is the number of caches that wait to be dropped at most.
	youngCachesMax = 1 << 12
	maxCacheDrops  = 2
)

// makeCaches makes the inline caches of co, which ts is to run, and
// remembers those that may be dropped. The body of a module or a class borrows
// them (bodyCaches), those of a generator may be needed by one that is
// suspended, and compiled code expects its own. ts is nil for code that keeps
// them.
func (co *PyCodeObject) makeCaches(ts *ThreadState) {
	if ts != nil && co.coInlineCount != 0 && co.coCacheDrops < maxCacheDrops && co.coAOT == nil &&
		co.coFlags&(CO_OPTIMIZED|CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) == CO_OPTIMIZED {
		interp := ts.interp
		if interp.youngCacheCount+int(co.coInlineCount) > youngCachesMax || framestressBuild {
			dropYoungCaches(interp)
		}
		interp.youngCaches = append(interp.youngCaches, co)
		interp.youngCacheCount += int(co.coInlineCount)
	}
	switch n := int(co.coInlineCount); {
	case n == 0:
		co.coInline = &noCaches
		return
	case ts != nil && co.coCacheDrops == bodyNotRun && co.coAOT == nil && n <= bodyCachesMax && co.coFlags&bodyFlags == 0:
		co.coCacheDrops = bodyLent
		co.coInline = ts.interp.bodyCaches.take(n)
	default:
		co.coInline = &make([]inlineCache, n)[0]
	}
	if caches := co.inlineCaches(); len(caches) > maxSites {
		caches[maxSites].kind = cacheNever
	}
}

// The body of a module or a class runs once, so what it learns is of no use
// afterwards. Its caches are lent to it, and the next body has them: the
// import of a large program would otherwise make an array for each. A body that
// runs again gets caches of its own.
const (
	bodyNotRun uint8 = iota
	bodyLent         // coInline is lent (bodyEnded)
	bodyRun

	// Bodies of up to bodyCachesMin<<(bodyCachesSizes-1) caches borrow.
	bodyCachesMin   = 1 << 5
	bodyCachesSizes = 7
	bodyCachesMax   = bodyCachesMin << (bodyCachesSizes - 1)

	// bodyFlags are the flags that code other than such a body has.
	bodyFlags = CO_OPTIMIZED | CO_GENERATOR | CO_COROUTINE | CO_ASYNC_GENERATOR
)

// bodyCaches are cleared arrays of inline caches that no code uses, by their
// size: bodyCachesMin caches, twice as many, and so on. A pool holds the address
// of the first one. Go's collector frees those that wait.
type bodyCaches [bodyCachesSizes]sync.Pool

// take returns the first of n empty caches.
func (b *bodyCaches) take(n int) *inlineCache {
	size := bodyCachesSize(n)
	if first, _ := b[size].Get().(*inlineCache); first != nil {
		return first
	}
	return &make([]inlineCache, bodyCachesMin<<size)[0]
}

// put takes back the n caches of take, which nothing uses any more.
func (b *bodyCaches) put(first *inlineCache, n int) {
	clear(unsafe.Slice(first, n))
	b[bodyCachesSize(n)].Put(first)
}

func bodyCachesSize(n int) int { return bits.Len(uint(n-1) / bodyCachesMin) }

// bodyEnded takes back the caches that co has borrowed, after a run of it has
// ended. The code can run elsewhere at the same time, in another thread, in a
// greenlet that waits or below this run; it then keeps them.
func bodyEnded(ts *ThreadState, co *PyCodeObject) {
	if co.coCacheDrops != bodyLent || co.coFlags&bodyFlags != 0 {
		return
	}
	co.coCacheDrops = bodyRun
	interp := ts.interp
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	for t := interp.threads.head; t != nil; t = t.next {
		for top := range t.frameChains {
			for frame := top; frame != nil; frame = frame.previous {
				if frame.fExecutable == &co.Object {
					return
				}
			}
		}
	}
	first := co.coInline
	co.dropCaches()
	interp.bodyCaches.put(first, int(co.coInlineCount))
}

// dropYoungCaches drops the caches of the functions of interp.youngCaches
// that no frame of the interpreter's threads runs. The calling thread holds the
// GIL, and no thread has set up a frame that is not yet its current one:
// nothing between codeReady and that runs Python code or gives the GIL up,
// but the binding of keywords, which calls codeReady again.
// What still refers to a cache in Go code, such as a call that the cache was
// to be filled for, keeps the memory of the dropped ones.
func dropYoungCaches(interp *Interpreter) {
	young := interp.youngCaches
	if len(young) == 0 {
		return
	}
	mark := func(running bool) {
		for ts := interp.threads.head; ts != nil; ts = ts.next {
			for top := range ts.frameChains {
				for frame := top; frame != nil; frame = frame.previous {
					if frame.fExecutable != nil && PyCode_Check(objectValue(frame.fExecutable)) {
						cast[PyCodeObject](frame.fExecutable).coRunning = running
					}
				}
			}
		}
	}
	kept := young[:0]
	with_head_lock(interp, func() {
		mark(true)
		interp.youngCacheCount = 0
		for _, co := range young {
			if co.coRunning {
				kept = append(kept, co)
				interp.youngCacheCount += int(co.coInlineCount)
			} else {
				co.dropCaches()
				co.coCacheDrops++
			}
		}
		mark(false)
	})
	clear(young[len(kept):])
	interp.youngCaches = kept
}

// PyInterpreterState_DropStartCaches drops the inline caches of the functions
// that the start of the interpreter of ts ran, a quarter of the memory of an
// interpreter that waits for work: most of them never run again. It does not
// count as a drop, so they keep their caches as early as others do. It also
// drops what the registers of the finished frames refer to, such as the code of
// modules, the memory in which the start has sorted lists, 9 KB, and the large
// type cache, 128 KB, and gives the chunks of the frames back, 41 KB: an
// embedding program runs its code on other thread states, and ts gets new ones
// when it needs them.
func PyInterpreterState_DropStartCaches(ts *ThreadState) {
	interp := ts.interp
	started := interp.youngCaches
	interp.youngCaches = append([]*PyCodeObject(nil), started...)
	dropYoungCaches(interp)
	for _, co := range started {
		if co.coInline == nil {
			co.coCacheDrops--
		}
	}
	if len(interp.youngCaches) == 0 {
		interp.youngCaches = nil
	}
	ts.sortState, ts.wordSort = nil, nil
	python_sweep_thread_frames(ts)
	if threadChunks.recycle(ts) {
		ts.datastack, ts.spareChunk = nil, nil
		ts.frameChunks, ts.framestack = nil, nil
	}
	if interp.typeCache.full != nil {
		interp.typeCache = new_type_cache()
	}
}
