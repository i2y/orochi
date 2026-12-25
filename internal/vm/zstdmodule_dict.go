// Translates Modules/_zstd/zstddict.c and zstddict.h of CPython 3.15.3 with
// Modules/_zstd/clinic/zstddict.c.h: the type ZstdDict of the module _zstd
// (zstdmodule.go).
//
// orochi: c_dicts is a Go map, where C has a dict of capsules. The digested
// dictionaries are not freed by hand: a context that still uses one may go
// away after the ZstdDict, so they are left to Go's collector.

package vm

import "github.com/i2y/orochi/internal/zstd"

// zstdDict is ZstdDict.
type zstdDict struct {
	Object

	/* Reusable compress/decompress dictionary, they are created once and
	   can be shared by multiple threads concurrently, since its usage is
	   read-only.
	   c_dicts maps a compressionLevel to its ZSTD_CDict. */
	d_dict  *zstd.DDict
	c_dicts map[int]*zstd.CDict

	/* Dictionary content. */
	dict_buffer []byte

	/* Dictionary id */
	dict_id uint32

	/* Lock to protect the digested dictionaries */
	lock PyMutex
}

func zstdDict_CAST(op Value) *zstdDict { return cast[zstdDict](op.O) }

const zstd_ZstdDict_new__doc__ = "ZstdDict(dict_content, /, *, is_raw=False)\n" +
	"--\n" +
	"\n" +
	"Represents a Zstandard dictionary.\n" +
	"\n" +
	"  dict_content\n" +
	"    The content of a Zstandard dictionary as a bytes-like object.\n" +
	"  is_raw\n" +
	"    If true, perform no checks on *dict_content*, useful for some\n" +
	"    advanced cases. Otherwise, check that the content represents\n" +
	"    a Zstandard dictionary created by the zstd library or CLI.\n" +
	"\n" +
	"The dictionary can be used for compression or decompression, and can be\n" +
	"shared by multiple ZstdCompressor or ZstdDecompressor objects."

func zstd_ZstdDict_new_impl(ts *ThreadState, type_ *TypeObject, dict_content *Py_buffer, is_raw bool) Value {
	// orochi: the state that the methods of the object need.
	if zstd_get_state(ts) == nil {
		return NULL
	}
	/* All dictionaries must be at least 8 bytes */
	if dict_content.Len < 8 {
		PyErr_SetString(ts, PyExc_ValueError,
			"Zstandard dictionary content too short "+
				"(must have at least eight bytes)")
		return NULL
	}

	op := PyType_GenericAlloc(ts, type_, 0)
	if op.IsNULL() {
		return NULL
	}
	self := zstdDict_CAST(op)

	/* ZSTD_CDict dict */
	self.c_dicts = make(map[int]*zstd.CDict)

	if allocTooLarge(dict_content.Len) {
		PyErr_NoMemory(ts)
		return NULL
	}
	self.dict_buffer = make([]byte, dict_content.Len)
	copy(self.dict_buffer, dict_content.Buf)

	/* Get dict_id, 0 means "raw content" dictionary. */
	self.dict_id = zstd.GetDictID_fromDict(self.dict_buffer)

	/* Check validity for ordinary dictionary */
	if !is_raw && self.dict_id == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "invalid Zstandard dictionary")
		return NULL
	}
	return op
}

var zstd_ZstdDict_new__parser = _PyArg_Parser{
	keywords: []string{"", "is_raw"},
	fname:    "ZstdDict",
}

func zstd_ZstdDict_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [2]Value
	nargs := len(args.ObItem)
	noptargs := nargs - 1
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var dict_content Py_buffer
	is_raw := 0

	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &zstd_ZstdDict_new__parser,
		1 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, fastargs[0], &dict_content, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if noptargs != 0 {
		is_raw = PyObject_IsTrue(ts, fastargs[1])
		if is_raw < 0 {
			goto exit
		}
	}
	return_value = zstd_ZstdDict_new_impl(ts, type_, &dict_content, is_raw != 0)

exit:
	/* Cleanup for dict_content */
	if !dict_content.Obj.IsNULL() {
		PyBuffer_Release(ts, &dict_content)
	}
	return return_value
}

const zstdDict_dictid_doc = "The Zstandard dictionary, an int between 0 and 2**32.\n\n" +
	"A non-zero value represents an ordinary Zstandard dictionary,\n" +
	"conforming to the standardised format.\n\n" +
	"A value of zero indicates a 'raw content' dictionary,\n" +
	"without any restrictions on format or content."

func zstdDict_repr(ts *ThreadState, ob Value) Value {
	dict := zstdDict_CAST(ob)
	return PyUnicode_FromFormat(ts, "<ZstdDict dict_id=%u dict_size=%zd>",
		dict.dict_id, len(dict.dict_buffer))
}

var zstdDict_members = []PyMemberDef{
	{Name: "dict_id", Get: func(ts *ThreadState, obj Value) Value {
		return PyLong_FromUnsignedLong(uint64(zstdDict_CAST(obj).dict_id))
	}, Flags: Py_READONLY, ReadOnly: true, Doc: zstdDict_dictid_doc},
}

const zstd_ZstdDict_dict_content__doc__ = "The content of a Zstandard dictionary, as a bytes object."

func zstd_ZstdDict_dict_content_get(ts *ThreadState, self Value, closure any) Value {
	return bytesCopy(zstdDict_CAST(self).dict_buffer)
}

const zstd_ZstdDict_as_digested_dict__doc__ = "Load as a digested dictionary to compressor.\n" +
	"\n" +
	"Pass this attribute as zstd_dict argument:\n" +
	"compress(dat, zstd_dict=zd.as_digested_dict)\n" +
	"\n" +
	"1. Some advanced compression parameters of compressor may be\n" +
	"   overridden by parameters of digested dictionary.\n" +
	"2. ZstdDict has a digested dictionaries cache for each compression\n" +
	"   level.  It's faster when loading again a digested dictionary with\n" +
	"   the same compression level.\n" +
	"3. No need to use this for decompression."

func zstd_ZstdDict_as_digested_dict_get(ts *ThreadState, self Value, closure any) Value {
	return PyTuple_Pack(self, PyLong_FromLong(DICT_TYPE_DIGESTED))
}

const zstd_ZstdDict_as_undigested_dict__doc__ = "Load as an undigested dictionary to compressor.\n" +
	"\n" +
	"Pass this attribute as zstd_dict argument:\n" +
	"compress(dat, zstd_dict=zd.as_undigested_dict)\n" +
	"\n" +
	"1. The advanced compression parameters of compressor will not be\n" +
	"   overridden.\n" +
	"2. Loading an undigested dictionary is costly. If load an undigested\n" +
	"   dictionary multiple times, consider reusing a compressor object.\n" +
	"3. No need to use this for decompression."

func zstd_ZstdDict_as_undigested_dict_get(ts *ThreadState, self Value, closure any) Value {
	return PyTuple_Pack(self, PyLong_FromLong(DICT_TYPE_UNDIGESTED))
}

const zstd_ZstdDict_as_prefix__doc__ = "Load as a prefix to compressor/decompressor.\n" +
	"\n" +
	"Pass this attribute as zstd_dict argument:\n" +
	"compress(dat, zstd_dict=zd.as_prefix)\n" +
	"\n" +
	"1. Prefix is compatible with long distance matching, while\n" +
	"   dictionary is not.\n" +
	"2. It only works for the first frame, then the\n" +
	"   compressor/decompressor will return to no prefix state.\n" +
	"3. When decompressing, must use the same prefix as when compressing."

func zstd_ZstdDict_as_prefix_get(ts *ThreadState, self Value, closure any) Value {
	return PyTuple_Pack(self, PyLong_FromLong(DICT_TYPE_PREFIX))
}

var zstdDict_getset = []PyGetSetDef{
	{Name: "dict_content", Get: zstd_ZstdDict_dict_content_get, Doc: zstd_ZstdDict_dict_content__doc__},
	{Name: "as_digested_dict", Get: zstd_ZstdDict_as_digested_dict_get, Doc: zstd_ZstdDict_as_digested_dict__doc__},
	{Name: "as_undigested_dict", Get: zstd_ZstdDict_as_undigested_dict_get, Doc: zstd_ZstdDict_as_undigested_dict__doc__},
	{Name: "as_prefix", Get: zstd_ZstdDict_as_prefix_get, Doc: zstd_ZstdDict_as_prefix__doc__},
}

func zstdDict_length(ts *ThreadState, ob Value) int {
	return len(zstdDict_CAST(ob).dict_buffer)
}

var zstdDictType TypeObject

var zstdDict_slots = TypeSlots{PySequenceMethods: PySequenceMethods{SqLength: zstdDict_length}}

func init() {
	zstdDictType = TypeObject{
		TpName:      "compression.zstd.ZstdDict",
		specSlots:   true,
		TpBasicsize: 56, // sizeof(ZstdDict)
		TpMembers:   zstdDict_members,
		TpGetset:    zstdDict_getset,
		TpNew:       zstd_ZstdDict_new,
		TpRepr:      zstdDict_repr,
		TpDoc:       zstd_ZstdDict_new__doc__,
		TypeSlots:   &zstdDict_slots,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_GC,
		layout:      layoutOf[zstdDict](0),
	}
}
