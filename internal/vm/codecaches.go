package vm

import (
	"math/bits"
	"sync"
)

// Most functions that a program runs while it starts never run again, or not
// before their caches would have to be filled anew, and an inline cache for
// each of their instructions is more memory than everything else of them. So
// the caches of a function are dropped again when many functions have run
// since, unless a frame is running it. The next call makes them again
// (codeReady), and a function that has come back maxCacheDrops times keeps
// them. This does not depend on when Go's collector runs: a small program, or
// a loop of a large one, runs as it would without it.
const (
	// youngCachesMax is the number of instructions whose caches wait to be
	// dropped at most: 640 KB of them.
	youngCachesMax = 1 << 13
	maxCacheDrops  = 2
)

// makeCaches makes the inline caches of co, which ts is to run, and
// remembers those that may be dropped. The body of a module or a class borrows
// them (bodyCaches), those of a generator may be needed by one that is
// suspended, and compiled code expects its own. ts is nil for code that keeps
// them.
func (co *PyCodeObject) makeCaches(ts *ThreadState) {
	if ts != nil && co.coCacheDrops < maxCacheDrops && co.coAOT == nil &&
		co.coFlags&(CO_OPTIMIZED|CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) == CO_OPTIMIZED {
		interp := ts.interp
		if interp.youngCacheInstrs+len(co.code) > youngCachesMax || framestressBuild {
			dropYoungCaches(interp)
		}
		interp.youngCaches = append(interp.youngCaches, co)
		interp.youngCacheInstrs += len(co.code)
	}
	if n := len(co.code); ts != nil && co.coCacheDrops == bodyNotRun && co.coAOT == nil && n <= bodyCachesMax && co.coFlags&bodyFlags == 0 {
		co.coCacheDrops = bodyLent
		co.coCaches = ts.interp.bodyCaches.take(n)
		return
	}
	co.coCaches = make([]inlineCache, len(co.code))
}

// The body of a module or a class runs once, so what it learns is of no use
// afterwards. Its caches are lent to it, and the next body has them: the
// import of a large program would otherwise make an array for each. A body that
// runs again gets caches of its own.
const (
	bodyNotRun uint8 = iota
	bodyLent         // coCaches is lent (bodyEnded)
	bodyRun

	// Bodies of up to bodyCachesMin<<(bodyCachesSizes-1) instructions borrow.
	bodyCachesMin   = 1 << 6
	bodyCachesSizes = 7
	bodyCachesMax   = bodyCachesMin << (bodyCachesSizes - 1)

	// bodyFlags are the flags that code other than such a body has.
	bodyFlags = CO_OPTIMIZED | CO_GENERATOR | CO_COROUTINE | CO_ASYNC_GENERATOR
)

// bodyCaches are cleared arrays of inline caches that no code uses, by their
// size: bodyCachesMin caches, twice as many, and so on. Go's collector frees
// those that wait.
type bodyCaches [bodyCachesSizes]sync.Pool

// take returns empty caches for n instructions.
func (b *bodyCaches) take(n int) []inlineCache {
	size := bits.Len(uint(max(n, 1)-1) / bodyCachesMin)
	if a, _ := b[size].Get().(*[]inlineCache); a != nil {
		return (*a)[:n]
	}
	return make([]inlineCache, bodyCachesMin<<size)[:n]
}

// put takes back a, which nothing uses any more.
func (b *bodyCaches) put(a []inlineCache) {
	clear(a)
	size := bits.Len(uint(cap(a)-1) / bodyCachesMin)
	b[size].Put(&a)
}

// bodyEnded takes back the caches that co has borrowed, after a run of it has
// ended. The code can run elsewhere at the same time, in another thread or
// below this run; it then keeps them.
func bodyEnded(ts *ThreadState, co *PyCodeObject) {
	if co.coCacheDrops != bodyLent || co.coFlags&bodyFlags != 0 {
		return
	}
	co.coCacheDrops = bodyRun
	interp := ts.interp
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	for t := interp.threads.head; t != nil; t = t.next {
		for frame := t.currentFrame; frame != nil; frame = frame.previous {
			if frame.fExecutable.O == &co.Object {
				return
			}
		}
	}
	a := co.coCaches
	co.coCaches = nil
	interp.bodyCaches.put(a)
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
			for frame := ts.currentFrame; frame != nil; frame = frame.previous {
				if !frame.fExecutable.IsNULL() && PyCode_Check(frame.fExecutable) {
					asCode(frame.fExecutable).coRunning = running
				}
			}
		}
	}
	HEAD_LOCK(interp)
	mark(true)
	kept := young[:0]
	interp.youngCacheInstrs = 0
	for _, co := range young {
		if co.coRunning {
			kept = append(kept, co)
			interp.youngCacheInstrs += len(co.code)
		} else {
			co.coCaches = nil
			co.coCacheDrops++
		}
	}
	mark(false)
	HEAD_UNLOCK(interp)
	clear(young[len(kept):])
	interp.youngCaches = kept
}

// PyInterpreterState_DropStartCaches drops the inline caches of the functions
// that the start of the interpreter of ts ran, a quarter of the memory of an
// interpreter that waits for work: most of them never run again. It does not
// count as a drop, so they keep their caches as early as others do. It also
// drops what the registers of the finished frames refer to, such as the code of
// modules.
func PyInterpreterState_DropStartCaches(ts *ThreadState) {
	interp := ts.interp
	started := interp.youngCaches
	interp.youngCaches = append([]*PyCodeObject(nil), started...)
	dropYoungCaches(interp)
	for _, co := range started {
		if co.coCaches == nil {
			co.coCacheDrops--
		}
	}
	if len(interp.youngCaches) == 0 {
		interp.youngCaches = nil
	}
	python_sweep_thread_frames(ts)
}
