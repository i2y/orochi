// Finished async generators and the event loop of asyncio.
//
// orochi: an event loop keeps the async generators that have been iterated in
// loop._asyncgens, a WeakSet, and closes them at its end
// (shutdown_asyncgens). In CPython one that `async for` has exhausted is
// freed there and then, and leaves the set. Here Go's collector would have to
// find it first: asyncio.run() would make a task for each async generator that
// the program ever finished, to close what is closed. So a generator leaves the
// set when it finishes. That also holds for one that the program still refers
// to, which CPython closes once more, without any effect.

package vm

import (
	"runtime"
	"strings"
)

// asyncgenFinished takes gen, an async generator that has finished, out of the
// set of the event loop whose finalizer hook it has, and out of the list of
// young generators when it is the last, so that the coroutine before it can be
// (coroReturn), or takes its Go finalizer off.
func asyncgenFinished(ts *ThreadState, gen *PyAsyncGenObject) {
	asyncgenLeaveLoop(gen)
	if gen.giHooksInited && !gen.giTracked {
		// It has been through a collection, which gave it a Go finalizer
		// (registerYoung). Nothing is left to finalize, and Go would keep the
		// generator for one more collection, and the callbacks of its weak
		// references with it.
		runtime.SetFinalizer(valueOf(gen).O, nil)
		return
	}
	fs := &ts.interp.fin
	if n := len(fs.young) - 1; n >= 0 && fs.young[n].gen == gen {
		fs.young[n] = youngGen{}
		fs.young = fs.young[:n]
		asyncgenNotYoung(gen)
	}
}

// asyncgenYoung reports whether obj is an async generator that
// finalizerState.young lists.
//
// orochi: the event loop's set refers weakly to each async generator, with a
// callback, which Go calls through a cleanup of the generator. Making that
// costs as much as the rest of the first iteration, and few need it: the young
// list keeps the generator alive, and most have finished and left the set
// before it lets them go. So the cleanup waits until then (weakrefList.waits),
// for the callbacks that only take the reference out of such a set
// (quietWeakrefCallback).
func asyncgenYoung(obj Value) bool {
	return Py_IS_TYPE(obj, &PyAsyncGen_Type) && _PyGen_CAST(obj).giTracked
}

// asyncgenNotYoung is called when gen leaves finalizerState.young: if it is an
// async generator with weak references whose callbacks have no cleanup yet, it
// gets one.
func asyncgenNotYoung(gen *PyGenObject) {
	if gen.ObType != &PyAsyncGen_Type {
		return
	}
	gen.giTracked = false
	list := gen.giWeakreflist
	if list == nil || !list.waits {
		return
	}
	list.waits = false
	for wr, i := list.next(0); wr != nil; wr, i = list.next(i + 1) {
		if !wr.wrCallback.IsNULL() {
			list.addCleanup(valueOf(gen).O)
			return
		}
	}
}

// asyncgenLeaveLoop takes gen, an async generator that has finished, out of
// the set of the event loop whose finalizer hook it has. It runs no Python
// code and leaves the exception that is set alone.
func asyncgenLeaveLoop(gen *PyAsyncGenObject) {
	hook := gen.giOriginOrFinalizer
	if gen.giWeakreflist == nil || hook.IsNULL() || !Py_IS_TYPE(hook, &PyMethod_Type) {
		return
	}
	fn := PyMethod_GET_FUNCTION(hook)
	if !PyFunction_Check(fn) || !isAsyncioFinalizerHook(cast[PyFunctionObject](fn.O).funcCode) {
		return
	}
	set := plainAttribute(PyMethod_GET_SELF(hook), _Py_ID._asyncgens)
	if set.IsNULL() {
		return
	}
	data, remove := plainAttribute(set, _Py_ID.data), plainAttribute(set, _Py_ID._remove)
	if data.IsNULL() || !PySet_CheckExact(data) || remove.IsNULL() {
		return
	}
	for wr, i := gen.giWeakreflist.next(0); wr != nil; wr, i = gen.giWeakreflist.next(i + 1) {
		if Is(wr.wrCallback, remove) && setDiscardIdentical(asSet(data), wr.value(), wr.hash) {
			wr.wrCallback = NULL // nothing is left for it to do
			return
		}
	}
}

// isAsyncioFinalizerHook reports whether code is that of
// BaseEventLoop._asyncgen_finalizer_hook of asyncio.
func isAsyncioFinalizerHook(code *PyCodeObject) bool {
	if code == nil || code.coQualname == nil || code.coFilename == nil ||
		code.coQualname.goString() != "BaseEventLoop._asyncgen_finalizer_hook" {
		return false
	}
	file := code.coFilename.goString()
	return strings.HasSuffix(file, "/asyncio/base_events.py") || strings.HasSuffix(file, `\asyncio\base_events.py`)
}

// plainAttribute returns the attribute name in the __dict__ of v, or NULL when
// it has none or when finding it could run Python code.
func plainAttribute(v Value, name *StrObject) Value {
	var value Value
	if _PyObject_TryGetInstanceAttribute(v, name, &value) {
		return value
	}
	dictptr := _PyObject_GetDictPtr(v)
	if dictptr == nil || *dictptr == nil || !DK_IS_UNICODE((*dictptr).maKeys) {
		return NULL
	}
	return dictStrValue(*dictptr, name)
}

// dictStrValue returns the value of name in d, whose keys are all strings, or
// NULL.
func dictStrValue(d *DictObject, name *StrObject) Value {
	ix := unicodekeys_lookup_unicode(d.maKeys, name.value(), unicodeHash(name))
	if ix < 0 {
		return NULL
	}
	return DK_UNICODE_ENTRIES(d.maKeys)[ix].meValue
}

// setDiscardIdentical takes key, whose hash is hash, out of so and reports
// whether so had it. It compares by identity only.
func setDiscardIdentical(so *PySetObject, key Value, hash Py_hash_t) bool {
	if hash == -1 {
		return false
	}
	mask := uint64(so.mask)
	perturb := uint64(hash)
	i := uint64(hash) & mask
	for {
		probes := uint64(0)
		if i+LINEAR_PROBES <= mask {
			probes = LINEAR_PROBES
		}
		for j := i; j <= i+probes; j++ {
			entry := &so.table[j]
			if entry.hash == 0 && entry.key.IsNULL() {
				return false
			}
			if Is(entry.key, key) {
				entry.key = dummy
				entry.hash = -1
				so.used--
				return true
			}
		}
		perturb >>= PERTURB_SHIFT
		i = (i*5 + 1 + perturb) & mask
	}
}
