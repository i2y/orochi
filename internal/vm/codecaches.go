package vm

import (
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
// remembers those that may be dropped. The ones of a module or a class body
// go with the code object, those of a generator may be needed by one that is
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
	if co.coInlineCount == 0 {
		co.coInline = &noCaches
		return
	}
	caches := make([]inlineCache, co.coInlineCount)
	if len(caches) > maxSites {
		caches[maxSites].kind = cacheNever
	}
	co.coInline = &caches[0]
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
	HEAD_UNLOCK(interp)
	clear(young[len(kept):])
	interp.youngCaches = kept
}
