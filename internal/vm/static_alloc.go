// The objects that every start of a process makes for the static types: the
// descriptors in the templates of their dicts, and the strings that name them.
// orochi: C has them in its data segment or makes them one by one. They live
// as long as the process, so many of one type share an allocation here.

package vm

// staticBlock hands out the elements of arrays of T, which are never freed.
type staticBlock[T any] struct{ free []T }

const staticBlockLen = 128

// staticInternedMin is about the number of the strings that initStaticTypes
// interns.
const staticInternedMin = 3000

// next returns the address of a zero T.
func (b *staticBlock[T]) next() *T {
	if len(b.free) == 0 {
		b.free = make([]T, staticBlockLen)
	}
	p := &b.free[0]
	b.free = b.free[1:]
	return p
}

// staticBlocks are used by initStaticTypes, which runs once, and by nothing
// after it.
var staticBlocks struct {
	methods  staticBlock[PyMethodDescrObject]
	members  staticBlock[PyMemberDescrObject]
	getsets  staticBlock[PyGetSetDescrObject]
	wrappers staticBlock[PyWrapperDescrObject]
	strs     staticBlock[StrObject]
}

// staticDescr is PyType_GenericAlloc for the descriptors of the static types.
func staticDescr(ts *ThreadState, descrtype *TypeObject) *PyDescrObject {
	var descr *PyDescrObject
	switch descrtype {
	case &PyMethodDescr_Type, &PyClassMethodDescr_Type:
		descr = &staticBlocks.methods.next().PyDescrObject
	case &PyMemberDescr_Type:
		descr = &staticBlocks.members.next().PyDescrObject
	case &PyGetSetDescr_Type:
		descr = &staticBlocks.getsets.next().PyDescrObject
	case &PyWrapperDescr_Type:
		descr = &staticBlocks.wrappers.next().PyDescrObject
	default:
		return asDescr(PyType_GenericAlloc(ts, descrtype, 0))
	}
	descr.ObType = descrtype
	return descr
}

// staticStr is unicodeFromString for the names of the static types.
func staticStr(s string) *StrObject {
	if len(s) < 2 {
		return unicodeFromString(s)
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return unicodeFromString(s)
		}
	}
	p := staticBlocks.strs.next()
	p.ObType, p.data, p.hash, p.kind, p.ascii = &PyUnicode_Type, s, -1, PyUnicode_1BYTE_KIND, true
	return p
}

// reserveStaticDict makes room for n more items in d, the template of the
// dict of a static type. The table is the one that d would grow to.
func reserveStaticDict(ts *ThreadState, d *DictObject, n int) {
	if n <= d.maKeys.dkUsable || d.maUsed == 0 && n <= USABLE_FRACTION(PyDict_MINSIZE) {
		return
	}
	n += d.maUsed
	if d.maUsed == 0 {
		d.maKeys = new_keys_object(estimate_log2_keysize(n), true)
	} else {
		dictresize(ts, d, estimate_log2_keysize(n), true)
	}
}
