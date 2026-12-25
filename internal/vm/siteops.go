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
// type makes the cache polymorphic: it has a form where all its entries are of
// one kind that attrPolyCache.sites can hold.
//
// The forms of calls are older and do not follow this rule: their cases test
// the kind of the cache.

// siteOp returns the operation of a site of the operation base with the cache
// entry c.
func siteOp(base bytecode.Op, c *inlineCache) bytecode.Op {
	if c.polymorphic {
		switch {
		case base == bytecode.OpLoadAttr && c.poly().kind == cacheAttrInstance:
			return bytecode.OpLoadAttrInstances
		case base == bytecode.OpLoadMethod && c.poly().kind == cacheAttrMethod:
			return bytecode.OpLoadMethods
		}
		return base
	}
	switch base {
	case bytecode.OpLoadAttr:
		switch {
		case c.kind == cacheModuleAttr:
			return bytecode.OpLoadAttrModule
		case c.version == 0:
		case c.kind == cacheAttrInstance:
			return bytecode.OpLoadAttrInstance
		case c.kind == cacheAttrSlot:
			return bytecode.OpLoadAttrSlot
		case c.kind == cacheAttrClass:
			return bytecode.OpLoadAttrNondescriptor
		case c.kind == cacheAttrClassObject:
			return bytecode.OpLoadAttrClass
		case c.kind == cacheAttrProperty:
			return bytecode.OpLoadAttrProperty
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
		case c.kind == cacheAttrMethodLazyDict && c.version != 0:
			return bytecode.OpLoadMethodLazyDict
		}

	case bytecode.OpStoreAttr:
		switch {
		case c.version == 0:
		case c.kind == cacheStoreShape:
			return bytecode.OpStoreAttrInstance
		case c.kind == cacheStoreAdd:
			return bytecode.OpStoreAttrAdd
		case c.kind == cacheStoreSlot:
			return bytecode.OpStoreAttrSlot
		}

	case bytecode.OpLoadGlobal:
		switch c.kind {
		case cacheGlobal:
			return bytecode.OpLoadGlobalModule
		case cacheBuiltin:
			return bytecode.OpLoadGlobalBuiltin
		}

	}
	return base
}

// iterKind returns what the FOR_ITER in has met, or what is known of the
// GET_ITER in, one of the kinds from cacheForRange on or cacheEmpty. It is in the
// place of the index of a cache (Instr.Cache), as they need no more.
func iterKind(in *bytecode.Instr) uint8 { return uint8(in.Cache) }

// forIterOp returns the operation of a FOR_ITER of the kind kind.
func forIterOp(kind uint8) bytecode.Op {
	switch kind {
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
	return bytecode.OpForIter
}

// polySite is an entry of a polymorphic cache as a form reads it: what decides
// a hit, and what the hit loads. The version is unique among all types and
// never reused, so it stands for the type, and it proves that value is alive.
type polySite struct {
	version uint32 // 0: no entry
	offset  uint32 // of the instExt in the instance; for an entry with a shape
	shape   *instanceShape
	value   cacheRef
	index   int32
}

// sync fills sites from the entries of c, whose poly is p, when they are all of
// one kind, a load of an attribute of instances or of a method, and clears kind
// otherwise.
func (p *attrPolyCache) sync(c *inlineCache) {
	p.kind = cacheEmpty
	if c.kind != cacheAttrInstance && c.kind != cacheAttrMethod {
		return
	}
	entries := [...]*inlineCache{c, &p.entries[0], &p.entries[1], &p.entries[2]}
	for i, e := range entries {
		if e.kind == cacheEmpty {
			p.sites[i] = polySite{}
			continue
		}
		if e.kind != c.kind || e.version == 0 {
			return
		}
		p.sites[i] = polySite{version: e.version, shape: cacheShape(e), offset: e.auxVersion, index: e.index, value: e.value.o}
	}
	p.kind = c.kind
}

// hasSiteOp reports whether siteOp gives op a form.
func hasSiteOp(op bytecode.Op) bool {
	switch op {
	case bytecode.OpLoadAttr, bytecode.OpLoadMethod, bytecode.OpStoreAttr, bytecode.OpLoadGlobal, bytecode.OpForIter:
		return true
	}
	return false
}

// unpackForm returns cacheForEnumerate or cacheForZip for an enumerate or a zip
// whose steps into n registers the form takes, and cacheForOther for one whose
// every step it would leave to the driver.
func unpackForm(iter Value, n int) uint8 {
	stepped := func(inner Value) bool {
		tp := Py_TYPE(inner)
		return tp == &PyListIter_Type || tp == &PyTupleIter_Type || tp == &PyRangeIter_Type
	}
	if Py_TYPE(iter) == &PyEnum_Type {
		if n == 2 && stepped(_enumobject_CAST(iter).en_sit) {
			return cacheForEnumerate
		}
		return cacheForOther
	}
	lz := cast[zipobject](iter.O)
	its := asTuple(lz.ittuple).ObItem
	if len(its) != n || n == 0 || n > maxForIterZip || lz.strict != 0 && (n != 2 || Is(its[0], its[1])) {
		return cacheForOther
	}
	for _, inner := range its {
		if !stepped(inner) {
			return cacheForOther
		}
	}
	return cacheForZip
}

// noteForIter gives the FOR_ITER of co at pc, which steps iter now, the form
// for it, or none once it has met two kinds of iterators.
func noteForIter(co *PyCodeObject, pc int, iter Value) {
	in, kind := &co.code[pc], cacheForOther
	switch Py_TYPE(iter) {
	case &PyRangeIter_Type:
		kind = cacheForRange
	case &PyListIter_Type:
		kind = cacheForList
	case &PyTupleIter_Type:
		kind = cacheForTuple
	case &PyEnum_Type, &PyZip_Type:
		if co.code[pc].Flags&bytecode.InstrFlagForIterUnpack != 0 {
			kind = unpackForm(iter, int(co.code[pc+1].C))
		}
	}
	if iterKind(in) == kind {
		return
	}
	if iterKind(in) != cacheEmpty {
		kind = cacheForOther
	}
	in.Cache = uint16(kind)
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
	if base == bytecode.OpForIter {
		next = forIterOp(iterKind(&co.code[pc]))
	} else if co.coInline != nil {
		c := cacheAt(co, pc)
		if c.polymorphic {
			c.poly().sync(c)
		}
		next = siteOp(base, c)
	}
	if next != *op {
		*op = next
	}
}

// dropCaches drops the caches of co, and the forms of its instructions that
// depend on them.
func (co *PyCodeObject) dropCaches() {
	co.coInline = nil
	for pc := range co.code {
		syncSiteOp(co, pc)
	}
}

// cacheAt returns the cache of the instruction pc of code, one that has a cache
// (hasCache). A frame that runs has the caches of its code (codeReady).
func cacheAt(code *PyCodeObject, pc int) *inlineCache {
	in := &code.code[pc]
	if framestressBuild && in.Op == opMonitoring {
		framestressCheckSite(code, in, code.coMonitoring.generic[pc].Op.Base())
		return &code.inlineCaches()[in.Cache]
	}
	return cacheOf(code, in)
}

// cacheOf is cacheAt for the instruction in, of the code or of the generic form
// that it has while it is instrumented. It is as small as what Go inlines into
// evalFast.
func cacheOf(code *PyCodeObject, in *bytecode.Instr) *inlineCache {
	if framestressBuild {
		framestressCheckSite(code, in, in.Op.Base())
	}
	return (*inlineCache)(unsafe.Add(unsafe.Pointer(code.coInline), uintptr(in.Cache)*unsafe.Sizeof(inlineCache{})))
}
