package vm

import (
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// Loads that know what they load. The instruction of a site whose cache has
// one entry, of a kind with a run-time form (bytecode/runtimeforms.go), takes
// that form, as CPython's specialize.c rewrites LOAD_ATTR to
// LOAD_ATTR_INSTANCE_VALUE and the like.
//
// The operation of such a site is a function of its base operation and of its
// cache entry (siteOp), and syncSiteOp, which writes it, runs after every
// change of the kind of the entry. So a form proves that the entry has its
// kind and, where a type version guards it, a version that is not 0, which is
// no version. evalFast tests neither: only what can change while the entry
// stays, which is the object and what it is.
//
// A form that misses leaves evalFast, and the driver, for which it is a further
// name of the base operation, tries every entry and fills the cache. A second
// type makes the cache polymorphic, whose form is the base operation.
//
// The forms of calls are older and do not follow this rule: their cases test
// the kind of the cache.

// siteOp returns the operation of a site of the operation base with the cache
// entry c.
func siteOp(base bytecode.Op, c *inlineCache) bytecode.Op {
	if c.poly != nil {
		return base
	}
	switch base {
	case bytecode.OpLoadAttr:
		if c.kind == cacheAttrInstance && c.version != 0 {
			return bytecode.OpLoadAttrInstance
		}

	case bytecode.OpLoadMethod:
		switch {
		case c.kind == cacheModuleAttr:
			return bytecode.OpLoadMethodModule
		case c.kind == cacheAttrMethod && c.version != 0:
			if cacheShape(c) == nil {
				return bytecode.OpLoadMethodNoDict
			}
			return bytecode.OpLoadMethodWithValues
		}

	case bytecode.OpLoadGlobal:
		switch c.kind {
		case cacheGlobal:
			return bytecode.OpLoadGlobalModule
		case cacheBuiltin:
			return bytecode.OpLoadGlobalBuiltin
		}

	case bytecode.OpForIter:
		switch c.kind {
		case cacheForRange:
			return bytecode.OpForIterRange
		case cacheForList:
			return bytecode.OpForIterList
		case cacheForTuple:
			return bytecode.OpForIterTuple
		case cacheForEnumerate:
			return bytecode.OpForIterEnumerate
		case cacheForZip:
			return bytecode.OpForIterZip
		}
	}
	return base
}

// hasSiteOp reports whether siteOp gives op a form.
func hasSiteOp(op bytecode.Op) bool {
	return op == bytecode.OpLoadAttr || op == bytecode.OpLoadMethod || op == bytecode.OpLoadGlobal || op == bytecode.OpForIter
}

// noteForIter gives the FOR_ITER of co at pc, which steps iter now, the form
// for it, or none once it has met two kinds of iterators.
func noteForIter(co *PyCodeObject, pc int, iter Value) {
	c, kind := &co.coCaches[pc], cacheForOther
	switch Py_TYPE(iter) {
	case &PyRangeIter_Type:
		kind = cacheForRange
	case &PyListIter_Type:
		kind = cacheForList
	case &PyTupleIter_Type:
		kind = cacheForTuple
	case &PyEnum_Type, &PyZip_Type:
		// A step that finds one of the inner iterators at its end has written
		// the items before it: only registers that no code can see may get
		// them.
		if co.code[pc].Flags&bytecode.InstrFlagForIterUnpack != 0 && int(co.code[pc+1].A) >= co.coNlocalsplus {
			kind = cacheForEnumerate
			if Py_TYPE(iter) == &PyZip_Type {
				kind = cacheForZip
			}
		}
	}
	if c.kind == kind {
		return
	}
	if c.kind != cacheEmpty {
		kind = cacheForOther
	}
	c.kind = kind
	syncSiteOp(co, pc)
}

// syncSiteOp gives the instruction of co at pc the operation that its cache
// entry calls for. It writes nothing for an operation without such forms.
func syncSiteOp(co *PyCodeObject, pc int) {
	op := &co.code[pc].Op
	if *op == opMonitoring {
		// The instruction has events and runs in its generic form. It gets
		// this one when the instrumentation ends (restoreCodeInstructions).
		op = &co.coMonitoring.specialized[pc].Op
	}
	base := op.Base()
	if !hasSiteOp(base) {
		return
	}
	next := base
	if co.coCaches != nil {
		next = siteOp(base, &co.coCaches[pc])
	}
	if next != *op {
		*op = next
	}
}

// dropCaches drops the caches of co, and the forms of its instructions that
// depend on them.
func (co *PyCodeObject) dropCaches() {
	co.coCaches = nil
	for pc := range co.code {
		syncSiteOp(co, pc)
	}
}

// cacheAt returns the cache of the instruction pc of code. A frame that runs
// has the caches of its code (codeReady), one for each instruction.
func cacheAt(code *PyCodeObject, pc int) *inlineCache {
	return (*inlineCache)(unsafe.Add(unsafe.Pointer(unsafe.SliceData(code.coCaches)), uintptr(pc)*unsafe.Sizeof(inlineCache{})))
}
