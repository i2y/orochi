// Modules/_zoneinfo.c and Modules/clinic/_zoneinfo.c.h of CPython 3.15.3:
// the _zoneinfo module, translated function by function.
//
// orochi: how this differs from CPython:
//   - Reference counting, the deallocator, the traversal and clearing
//     functions and the freeing of the C arrays disappear. Go's collector
//     owns the objects, the transitions and the rules.
//   - The critical sections of the type are the GIL, as everywhere in
//     orochi.
//   - The parsers of the TZ string take the string and a position in it,
//     where C moves a pointer; zoneinfo_at reads C's terminating NUL past
//     its end.
//   - A TransitionRuleType is a Go interface, whose method is C's function
//     pointer.
//   - An argument of utcoffset, dst and tzname that has the attributes of a
//     datetime and is not one makes C read fields that it does not have;
//     here its fold is 0 and its year comes from its ordinal.
//   - The names that other files of this package define too have the prefix
//     zoneinfo_.

package vm

import "strings"

/*[clinic input]
module zoneinfo
class zoneinfo.ZoneInfo "PyObject *" "PyTypeObject *"
[clinic start generated code]*/

type _ttinfo struct {
	utcoff         Value
	dstoff         Value
	tzname         Value
	utcoff_seconds int64
}

type _tzrule struct {
	std      _ttinfo
	dst      _ttinfo
	dst_diff int
	start    TransitionRuleType
	end      TransitionRuleType
	std_only bool
}

// PyZoneInfo_ZoneInfo is a zoneinfo.ZoneInfo.
type PyZoneInfo_ZoneInfo struct {
	PyDateTime_TZInfo
	key             Value
	file_repr       Value
	weakreflist     *weakrefList
	trans_list_utc  []int64
	trans_list_wall [2][]int64
	trans_ttinfos   []*_ttinfo // References to the ttinfo for each transition
	ttinfo_before   *_ttinfo
	tzrule_after    _tzrule
	_ttinfos        []_ttinfo // Unique array of ttinfos
	fixed_offset    bool
	source          uint8
}

// The size of a PyZoneInfo_ZoneInfo of C on a 64-bit platform, and the
// offset of its weakreflist.
const (
	sizeofPyZoneInfo_ZoneInfo              = 208
	offsetofPyZoneInfo_ZoneInfoWeakreflist = 32
)

func PyZoneInfo_ZoneInfo_CAST(op Value) *PyZoneInfo_ZoneInfo {
	return cast[PyZoneInfo_ZoneInfo](op.O)
}

// TransitionRuleType is a rule of a TZ string: a CalendarRule or a DayRule.
type TransitionRuleType interface {
	year_to_timestamp(year int) int64
}

type CalendarRule struct {
	month  uint8 /* 1 - 12 */
	week   uint8 /* 1 - 5 */
	day    uint8 /* 0 - 6 */
	hour   int16 /* -167 - 167, RFC 8536 §3.3.1 */
	minute int8  /* signed 2 digits */
	second int8  /* signed 2 digits */
}

type DayRule struct {
	julian uint8  /* 0, 1 */
	day    uint16 /* 0 - 365 */
	hour   int16  /* -167 - 167, RFC 8536 §3.3.1 */
	minute int8   /* signed 2 digits */
	second int8   /* signed 2 digits */
}

type StrongCacheNode struct {
	next *StrongCacheNode
	prev *StrongCacheNode
	key  Value
	zone Value
}

type zoneinfo_state struct {
	ZoneInfoType *TypeObject

	// Imports
	io_open             Value
	_tzpath_find_tzfile Value
	_common_mod         Value

	// Caches
	TIMEDELTA_CACHE       Value
	ZONEINFO_WEAK_CACHE   Value
	ZONEINFO_STRONG_CACHE *StrongCacheNode

	NO_TTINFO _ttinfo
}

// Constants
const EPOCHORDINAL = 719163

var DAYS_IN_MONTH = [...]int{
	-1, 31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31,
}

var DAYS_BEFORE_MONTH = [...]int{
	-1, 0, 31, 59, 90, 120, 151, 181, 212, 243, 273, 304, 334,
}

const (
	SOURCE_NOCACHE = 0
	SOURCE_CACHE   = 1
	SOURCE_FILE    = 2
)

const ZONEINFO_STRONG_CACHE_MAX_SIZE = 8

func zoneinfo_get_state(ts *ThreadState, mod Value) *zoneinfo_state {
	state, _ := PyModule_GetState(ts, mod).(*zoneinfo_state)
	if state == nil {
		panic("orochi: _zoneinfo module has no state")
	}
	return state
}

func zoneinfo_get_state_by_cls(ts *ThreadState, cls *TypeObject) *zoneinfo_state {
	return zoneinfo_get_state(ts, cls.HtModule)
}

// zoneinfomodule is the definition of the _zoneinfo module (init fills it
// in, since the functions that it leads to refer to it).
var zoneinfomodule PyModuleDef

func zoneinfo_get_state_by_self(ts *ThreadState, self *TypeObject) *zoneinfo_state {
	mod := PyType_GetModuleByDef(ts, self, &zoneinfomodule)
	if mod.IsNULL() {
		panic("orochi: no superclass of " + self.TpName + " is defined by _zoneinfo")
	}
	return zoneinfo_get_state(ts, mod)
}

// zoneinfo_call_method is PyObject_CallMethod with object arguments.
func zoneinfo_call_method(ts *ThreadState, obj Value, name string, args ...Value) Value {
	return PyObject_CallMethodObjArgs(ts, obj, PyUnicode_InternFromString(ts, name).value(), args...)
}

func zoneinfo_new_instance(ts *ThreadState, state *zoneinfo_state, typ *TypeObject, key Value) Value {
	var file_obj Value

	file_path := PyObject_CallFunctionObjArgs(ts, state._tzpath_find_tzfile, key)
	if file_path.IsNULL() {
		return NULL
	} else if Is(file_path, Py_None) {
		meth := state._common_mod
		file_obj = zoneinfo_call_method(ts, meth, "load_tzdata", key)
		if file_obj.IsNULL() {
			return NULL
		}
	}

	var self_zinfo *PyZoneInfo_ZoneInfo
	var rv Value
	self := PyType_GenericAlloc(ts, typ, 0)
	if self.IsNULL() {
		goto error
	}

	if file_obj.IsNULL() {
		file_obj = PyObject_CallFunctionObjArgs(ts, state.io_open, file_path, PyUnicode_FromString("rb"))
		if file_obj.IsNULL() {
			goto error
		}
	}

	self_zinfo = PyZoneInfo_ZoneInfo_CAST(self)
	if zoneinfo_load_data(ts, state, self_zinfo, file_obj) != 0 {
		goto error
	}

	rv = zoneinfo_call_method(ts, file_obj, "close")
	file_obj = NULL
	if rv.IsNULL() {
		goto error
	}

	self_zinfo.key = key

	goto cleanup
error:
	self = NULL
cleanup:
	if !file_obj.IsNULL() {
		exc := PyErr_GetRaisedException(ts)
		tmp := zoneinfo_call_method(ts, file_obj, "close")
		_PyErr_ChainExceptions1(ts, exc)
		if tmp.IsNULL() {
			self = NULL
		}
	}
	return self
}

func get_weak_cache(ts *ThreadState, state *zoneinfo_state, typ *TypeObject) Value {
	if typ == state.ZoneInfoType {
		return state.ZONEINFO_WEAK_CACHE
	}
	return PyObject_GetAttrString(ts, typeValue(typ), "_weak_cache")
}

/*[clinic input]
@critical_section
@classmethod
zoneinfo.ZoneInfo.__new__

    key: object

Create a new ZoneInfo instance.
[clinic start generated code]*/

func zoneinfo_ZoneInfo_impl(ts *ThreadState, typ *TypeObject, key Value) Value {
	state := zoneinfo_get_state_by_self(ts, typ)
	instance := zone_from_strong_cache(ts, state, typ, key)
	if !instance.IsNULL() || PyErr_Occurred(ts) != nil {
		return instance
	}

	weak_cache := get_weak_cache(ts, state, typ)
	if weak_cache.IsNULL() {
		return NULL
	}
	instance = zoneinfo_call_method(ts, weak_cache, "get", key)
	if instance.IsNULL() {
		return NULL
	}

	if Is(instance, Py_None) {
		tmp := zoneinfo_new_instance(ts, state, typ, key)
		if tmp.IsNULL() {
			return NULL
		}

		PyZoneInfo_ZoneInfo_CAST(tmp).source = SOURCE_CACHE
		instance = zoneinfo_call_method(ts, weak_cache, "setdefault", key, tmp)
		if instance.IsNULL() {
			return NULL
		}
	}

	if !PyObject_TypeCheck(instance, typ) {
		PyErr_Format(ts, PyExc_RuntimeError,
			"Unexpected instance of %T in %s weak cache for key %R",
			instance, _PyType_Name(typ), key)
		return NULL
	}

	update_strong_cache(state, typ, key, instance)
	return instance
}

var zoneinfo_ZoneInfo_parser = _PyArg_Parser{
	keywords: []string{"key"},
	fname:    "ZoneInfo",
}

func zoneinfo_ZoneInfo(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var argsbuf [1]Value
	nargs := PyTuple_GET_SIZE(args)

	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &zoneinfo_ZoneInfo_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		return NULL
	}
	key := fastargs[0]
	return zoneinfo_ZoneInfo_impl(ts, typ, key)
}

/*[clinic input]
@classmethod
zoneinfo.ZoneInfo.from_file

    cls: defining_class
    file_obj: object
    /
    key: object = None

Create a ZoneInfo file from a file object.
[clinic start generated code]*/

const zoneinfo_ZoneInfo_from_file__doc__ = "from_file($type, file_obj, /, key=None)\n" +
	"--\n" +
	"\n" +
	"Create a ZoneInfo file from a file object."

var zoneinfo_ZoneInfo_from_file_parser = _PyArg_Parser{
	keywords: []string{"", "key"},
	fname:    "from_file",
}

func zoneinfo_ZoneInfo_from_file(ts *ThreadState, typ Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var argsbuf [2]Value
	nargs := builtinNargs(args, kwnames)
	noptargs := len(args) - 1
	key := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &zoneinfo_ZoneInfo_from_file_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	file_obj := args[0]
	if noptargs != 0 {
		key = args[1]
	}
	return zoneinfo_ZoneInfo_from_file_impl(ts, asType(typ), cls, file_obj, key)
}

func zoneinfo_ZoneInfo_from_file_impl(ts *ThreadState, typ, cls *TypeObject, file_obj, key Value) Value {
	selfv := PyType_GenericAlloc(ts, typ, 0)
	if selfv.IsNULL() {
		return NULL
	}
	self := PyZoneInfo_ZoneInfo_CAST(selfv)

	file_repr := PyObject_Repr(ts, file_obj)
	if file_repr.IsNULL() {
		return NULL
	}

	state := zoneinfo_get_state_by_cls(ts, cls)
	if zoneinfo_load_data(ts, state, self, file_obj) != 0 {
		return NULL
	}

	self.source = SOURCE_FILE
	self.file_repr = file_repr
	self.key = key
	return selfv
}

/*[clinic input]
@classmethod
zoneinfo.ZoneInfo.no_cache

    cls: defining_class
    /
    key: object

Get a new instance of ZoneInfo, bypassing the cache.
[clinic start generated code]*/

const zoneinfo_ZoneInfo_no_cache__doc__ = "no_cache($type, /, key)\n" +
	"--\n" +
	"\n" +
	"Get a new instance of ZoneInfo, bypassing the cache."

var zoneinfo_ZoneInfo_no_cache_parser = _PyArg_Parser{
	keywords: []string{"key"},
	fname:    "no_cache",
}

func zoneinfo_ZoneInfo_no_cache(ts *ThreadState, typ Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var argsbuf [1]Value
	nargs := builtinNargs(args, kwnames)

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &zoneinfo_ZoneInfo_no_cache_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	key := args[0]
	return zoneinfo_ZoneInfo_no_cache_impl(ts, asType(typ), cls, key)
}

func zoneinfo_ZoneInfo_no_cache_impl(ts *ThreadState, typ, cls *TypeObject, key Value) Value {
	state := zoneinfo_get_state_by_cls(ts, cls)
	out := zoneinfo_new_instance(ts, state, typ, key)
	if !out.IsNULL() {
		PyZoneInfo_ZoneInfo_CAST(out).source = SOURCE_NOCACHE
	}

	return out
}

/*[clinic input]
@critical_section
@classmethod
zoneinfo.ZoneInfo.clear_cache

    cls: defining_class
    /
    *
    only_keys: object = None

Clear the ZoneInfo cache.
[clinic start generated code]*/

const zoneinfo_ZoneInfo_clear_cache__doc__ = "clear_cache($type, /, *, only_keys=None)\n" +
	"--\n" +
	"\n" +
	"Clear the ZoneInfo cache."

var zoneinfo_ZoneInfo_clear_cache_parser = _PyArg_Parser{
	keywords: []string{"only_keys"},
	fname:    "clear_cache",
}

func zoneinfo_ZoneInfo_clear_cache(ts *ThreadState, typ Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var argsbuf [1]Value
	nargs := builtinNargs(args, kwnames)
	noptargs := len(args)
	only_keys := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &zoneinfo_ZoneInfo_clear_cache_parser,
		/*minpos*/ 0 /*maxpos*/, 0 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if noptargs != 0 {
		only_keys = args[0]
	}
	return zoneinfo_ZoneInfo_clear_cache_impl(ts, asType(typ), cls, only_keys)
}

func zoneinfo_ZoneInfo_clear_cache_impl(ts *ThreadState, typ, cls *TypeObject, only_keys Value) Value {
	state := zoneinfo_get_state_by_cls(ts, cls)
	weak_cache := get_weak_cache(ts, state, typ)
	if weak_cache.IsNULL() {
		return NULL
	}

	if only_keys.IsNULL() || Is(only_keys, Py_None) {
		zoneinfo_call_method(ts, weak_cache, "clear")

		clear_strong_cache(state, typ)
	} else {
		iter := PyObject_GetIter(ts, only_keys)
		if iter.IsNULL() {
			return NULL
		}

		for {
			item := PyIter_Next(ts, iter)
			if item.IsNULL() {
				break
			}
			// Remove from strong cache
			if eject_from_strong_cache(ts, state, typ, item) < 0 {
				break
			}

			// Remove from weak cache
			tmp := zoneinfo_call_method(ts, weak_cache, "pop", item, Py_None)
			if tmp.IsNULL() {
				break
			}
		}
	}

	if PyErr_Occurred(ts) != nil {
		return NULL
	}

	return Py_None
}

/*[clinic input]
@permit_long_summary
zoneinfo.ZoneInfo.utcoffset

    cls: defining_class
    dt: object
    /

Retrieve a timedelta representing the UTC offset in a zone at the given datetime.
[clinic start generated code]*/

const zoneinfo_ZoneInfo_utcoffset__doc__ = "utcoffset($self, dt, /)\n" +
	"--\n" +
	"\n" +
	"Retrieve a timedelta representing the UTC offset in a zone at the given datetime."

var zoneinfo_ZoneInfo_utcoffset_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "utcoffset",
}

func zoneinfo_ZoneInfo_utcoffset(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if !(kwnames == nil && len(args) == 1) {
		args = _PyArg_UnpackKeywords(ts, args, builtinNargs(args, kwnames), nil, kwnames, &zoneinfo_ZoneInfo_utcoffset_parser,
			/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, make([]Value, 1))
		if args == nil {
			return NULL
		}
	}
	dt := args[0]
	return zoneinfo_ZoneInfo_utcoffset_impl(ts, self, cls, dt)
}

func zoneinfo_ZoneInfo_utcoffset_impl(ts *ThreadState, self Value, cls *TypeObject, dt Value) Value {
	state := zoneinfo_get_state_by_cls(ts, cls)
	tti := find_ttinfo(ts, state, PyZoneInfo_ZoneInfo_CAST(self), dt)
	if tti == nil {
		return NULL
	}
	return tti.utcoff
}

/*[clinic input]
@permit_long_summary
zoneinfo.ZoneInfo.dst

    cls: defining_class
    dt: object
    /

Retrieve a timedelta representing the amount of DST applied in a zone at the given datetime.
[clinic start generated code]*/

const zoneinfo_ZoneInfo_dst__doc__ = "dst($self, dt, /)\n" +
	"--\n" +
	"\n" +
	"Retrieve a timedelta representing the amount of DST applied in a zone at the given datetime."

var zoneinfo_ZoneInfo_dst_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "dst",
}

func zoneinfo_ZoneInfo_dst(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if !(kwnames == nil && len(args) == 1) {
		args = _PyArg_UnpackKeywords(ts, args, builtinNargs(args, kwnames), nil, kwnames, &zoneinfo_ZoneInfo_dst_parser,
			/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, make([]Value, 1))
		if args == nil {
			return NULL
		}
	}
	dt := args[0]
	return zoneinfo_ZoneInfo_dst_impl(ts, self, cls, dt)
}

func zoneinfo_ZoneInfo_dst_impl(ts *ThreadState, self Value, cls *TypeObject, dt Value) Value {
	state := zoneinfo_get_state_by_cls(ts, cls)
	tti := find_ttinfo(ts, state, PyZoneInfo_ZoneInfo_CAST(self), dt)
	if tti == nil {
		return NULL
	}
	return tti.dstoff
}

/*[clinic input]
@permit_long_summary
zoneinfo.ZoneInfo.tzname

    cls: defining_class
    dt: object
    /

Retrieve a string containing the abbreviation for the time zone that applies in a zone at a given datetime.
[clinic start generated code]*/

const zoneinfo_ZoneInfo_tzname__doc__ = "tzname($self, dt, /)\n" +
	"--\n" +
	"\n" +
	"Retrieve a string containing the abbreviation for the time zone that applies in a zone at a given datetime."

var zoneinfo_ZoneInfo_tzname_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "tzname",
}

func zoneinfo_ZoneInfo_tzname(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if !(kwnames == nil && len(args) == 1) {
		args = _PyArg_UnpackKeywords(ts, args, builtinNargs(args, kwnames), nil, kwnames, &zoneinfo_ZoneInfo_tzname_parser,
			/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, make([]Value, 1))
		if args == nil {
			return NULL
		}
	}
	dt := args[0]
	return zoneinfo_ZoneInfo_tzname_impl(ts, self, cls, dt)
}

func zoneinfo_ZoneInfo_tzname_impl(ts *ThreadState, self Value, cls *TypeObject, dt Value) Value {
	state := zoneinfo_get_state_by_cls(ts, cls)
	tti := find_ttinfo(ts, state, PyZoneInfo_ZoneInfo_CAST(self), dt)
	if tti == nil {
		return NULL
	}
	return tti.tzname
}

func zoneinfo_fromutc(ts *ThreadState, obj_self, dt Value) Value {
	if !PyDateTime_Check(dt) {
		PyErr_SetString(ts, PyExc_TypeError,
			"fromutc: argument must be a datetime")
		return NULL
	}
	if !Is(GET_DT_TZINFO(dt), obj_self) {
		PyErr_SetString(ts, PyExc_ValueError,
			"fromutc: dt.tzinfo "+
				"is not self")
		return NULL
	}

	self := PyZoneInfo_ZoneInfo_CAST(obj_self)

	var timestamp int64
	if get_local_timestamp(ts, dt, &timestamp) != 0 {
		return NULL
	}
	num_trans := len(self.trans_list_utc)

	var tti *_ttinfo
	fold := 0

	if num_trans >= 1 && timestamp < self.trans_list_utc[0] {
		tti = self.ttinfo_before
	} else if num_trans == 0 ||
		timestamp > self.trans_list_utc[num_trans-1] {
		tti = find_tzrule_ttinfo_fromutc(&self.tzrule_after, timestamp,
			GET_YEAR(dt), &fold)

		// Immediately after the last manual transition, the fold/gap is
		// between self->trans_ttinfos[num_transitions - 1] and whatever
		// ttinfo applies immediately after the last transition, not between
		// the STD and DST rules in the tzrule_after, so we may need to
		// adjust the fold value.
		if num_trans != 0 {
			var tti_prev *_ttinfo
			if num_trans == 1 {
				tti_prev = self.ttinfo_before
			} else {
				tti_prev = self.trans_ttinfos[num_trans-2]
			}
			diff := tti_prev.utcoff_seconds - tti.utcoff_seconds
			if diff > 0 &&
				timestamp < (self.trans_list_utc[num_trans-1]+diff) {
				fold = 1
			}
		}
	} else {
		idx := zoneinfo_bisect(timestamp, self.trans_list_utc)
		var tti_prev *_ttinfo

		if idx >= 2 {
			tti_prev = self.trans_ttinfos[idx-2]
			tti = self.trans_ttinfos[idx-1]
		} else {
			tti_prev = self.ttinfo_before
			tti = self.trans_ttinfos[0]
		}

		// Detect fold
		shift := tti_prev.utcoff_seconds - tti.utcoff_seconds
		if shift > (timestamp - self.trans_list_utc[idx-1]) {
			fold = 1
		}
	}

	tmp := PyNumber_Add(ts, dt, tti.utcoff)
	if tmp.IsNULL() {
		return NULL
	}

	if fold != 0 {
		if PyDateTime_CheckExact(tmp) {
			PyDateTime_CAST(tmp).fold = 1
			dt = tmp
		} else {
			replace := PyObject_GetAttrString(ts, tmp, "replace")
			if replace.IsNULL() {
				return NULL
			}
			kwargs := newDict()
			if PyDict_SetItemString(ts, kwargs.value(), "fold", PyLong_FromLong(1)) != 0 {
				return NULL
			}
			dt = PyObject_Call(ts, replace, PyTuple_New(0), kwargs)
			if dt.IsNULL() {
				return NULL
			}
		}
	} else {
		dt = tmp
	}
	return dt
}

func zoneinfo_repr(ts *ThreadState, op Value) Value {
	self := PyZoneInfo_ZoneInfo_CAST(op)
	if !Is(self.key, Py_None) {
		return PyUnicode_FromFormat(ts, "%T(key=%R)", op, self.key)
	}
	return PyUnicode_FromFormat(ts, "%T.from_file(%U)", op, self.file_repr)
}

func zoneinfo_str(ts *ThreadState, op Value) Value {
	self := PyZoneInfo_ZoneInfo_CAST(op)
	if !Is(self.key, Py_None) {
		return self.key
	}
	return zoneinfo_repr(ts, op)
}

/* Pickles the ZoneInfo object by key and source.
 *
 * ZoneInfo objects are pickled by reference to the TZif file that they came
 * from, which means that the exact transitions may be different or the file
 * may not un-pickle if the data has changed on disk in the interim.
 *
 * It is necessary to include a bit indicating whether or not the object
 * was constructed from the cache, because from-cache objects will hit the
 * unpickling process's cache, whereas no-cache objects will bypass it.
 *
 * Objects constructed from ZoneInfo.from_file cannot be pickled.
 */
func zoneinfo_reduce(ts *ThreadState, obj_self Value) Value {
	self := PyZoneInfo_ZoneInfo_CAST(obj_self)
	if self.source == SOURCE_FILE {
		// Objects constructed from files cannot be pickled.
		pickle_error := PyImport_ImportModuleAttrString(ts, "pickle", "PicklingError")
		if pickle_error.IsNULL() {
			return NULL
		}
		if !PyType_Check(pickle_error) {
			// orochi: PyErr_Format of an exception that is not a class.
			PyErr_Format(ts, PyExc_SystemError,
				"_PyErr_SetObject: exception %R is not a BaseException subclass", pickle_error)
			return NULL
		}

		PyErr_Format(ts, asType(pickle_error),
			"Cannot pickle a ZoneInfo file from a file stream.")
		return NULL
	}

	from_cache := int64(0)
	if self.source == SOURCE_CACHE {
		from_cache = 1
	}
	constructor := PyObject_GetAttrString(ts, obj_self, "_unpickle")
	if constructor.IsNULL() {
		return NULL
	}

	return PyTuple_Pack(constructor, PyTuple_Pack(self.key, PyLong_FromLong(from_cache)))
}

/*[clinic input]
@classmethod
zoneinfo.ZoneInfo._unpickle

    cls: defining_class
    key: object
    from_cache: unsigned_char(bitwise=True)
    /

Private method used in unpickling.
[clinic start generated code]*/

const zoneinfo_ZoneInfo__unpickle__doc__ = "_unpickle($type, key, from_cache, /)\n" +
	"--\n" +
	"\n" +
	"Private method used in unpickling."

var zoneinfo_ZoneInfo__unpickle_parser = _PyArg_Parser{
	keywords: []string{"", ""},
	fname:    "_unpickle",
}

func zoneinfo_ZoneInfo__unpickle(ts *ThreadState, typ Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var argsbuf [2]Value
	nargs := builtinNargs(args, kwnames)
	var from_cache [1]byte

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &zoneinfo_ZoneInfo__unpickle_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	key := args[0]
	if !pyLong_AsNativeBytesUnsigned(ts, args[1], from_cache[:]) {
		return NULL
	}
	return zoneinfo_ZoneInfo__unpickle_impl(ts, asType(typ), cls, key, from_cache[0])
}

func zoneinfo_ZoneInfo__unpickle_impl(ts *ThreadState, typ, cls *TypeObject, key Value, from_cache byte) Value {
	if from_cache != 0 {
		return zoneinfo_ZoneInfo_impl(ts, typ, key)
	}
	state := zoneinfo_get_state_by_cls(ts, cls)
	return zoneinfo_new_instance(ts, state, typ, key)
}

/* It is relatively expensive to construct new timedelta objects, and in most
 * cases we're looking at a relatively small number of timedeltas, such as
 * integer number of hours, etc. We will keep a cache so that we construct
 * a minimal number of these.
 *
 * Possibly this should be replaced with an LRU cache so that it's not possible
 * for the memory usage to explode from this, but in order for this to be a
 * serious problem, one would need to deliberately craft a malicious time zone
 * file with many distinct offsets. As of tzdb 2019c, loading every single zone
 * fills the cache with ~450 timedeltas for a total size of ~12kB.
 */
func load_timedelta(ts *ThreadState, state *zoneinfo_state, seconds int64) Value {
	var rv Value
	pyoffset := PyLong_FromLong(seconds)
	if PyDict_GetItemRef(ts, state.TIMEDELTA_CACHE, pyoffset, &rv) == 0 {
		// orochi: the int cast is C's: Delta_FromDelta takes ints.
		tmp := capi.Delta_FromDelta(ts, 0, int(int32(seconds)), 0, true, capi.DeltaType)

		if !tmp.IsNULL() {
			PyDict_SetDefaultRef(ts, state.TIMEDELTA_CACHE, pyoffset, tmp, &rv)
		}
	}

	return rv
}

/* Constructor for _ttinfo object. */
func build_ttinfo(ts *ThreadState, state *zoneinfo_state, utcoffset, dstoffset int64, tzname Value, out *_ttinfo) int {
	out.utcoff = NULL
	out.dstoff = NULL
	out.tzname = NULL

	out.utcoff_seconds = utcoffset
	out.utcoff = load_timedelta(ts, state, utcoffset)
	if out.utcoff.IsNULL() {
		return -1
	}

	out.dstoff = load_timedelta(ts, state, dstoffset)
	if out.dstoff.IsNULL() {
		return -1
	}

	out.tzname = tzname

	return 0
}

/* Equality function for _ttinfo. */
func ttinfo_eq(ts *ThreadState, tti0, tti1 *_ttinfo) int {
	rv := PyObject_RichCompareBool(ts, tti0.utcoff, tti1.utcoff, Py_EQ)
	if rv < 1 {
		return rv
	}

	rv = PyObject_RichCompareBool(ts, tti0.dstoff, tti1.dstoff, Py_EQ)
	if rv < 1 {
		return rv
	}

	return PyObject_RichCompareBool(ts, tti0.tzname, tti1.tzname, Py_EQ)
}

/* Given a file-like object, this populates a ZoneInfo object
 *
 * The current version calls into a Python function to read the data from
 * file into Python objects, and this translates those Python objects into
 * C values and calculates derived values (e.g. dstoff) in C.
 *
 * This returns 0 on success and -1 on failure.
 *
 * The function will never return while `self` is partially initialized -
 * the object only needs to be freed / deallocated if this succeeds.
 */
func zoneinfo_load_data(ts *ThreadState, state *zoneinfo_state, self *PyZoneInfo_ZoneInfo, file_obj Value) int {
	data_tuple := zoneinfo_call_method(ts, state._common_mod, "load_data", file_obj)
	if data_tuple.IsNULL() {
		return -1
	}

	if !PyTuple_CheckExact(data_tuple) {
		PyErr_Format(ts, PyExc_TypeError, "Invalid data result type: %R",
			data_tuple)
		return -1
	}

	// Unpack the data tuple
	var data [6]Value
	for i := range data {
		data[i] = PyTuple_GetItem(ts, data_tuple, i)
		if data[i].IsNULL() {
			return -1
		}
	}
	trans_idx_list, trans_utc, utcoff_list, isdst_list, abbr, tz_str :=
		data[0], data[1], data[2], data[3], data[4], data[5]

	// Load the relevant sizes
	num_transitions := PyTuple_Size(ts, trans_utc)
	if num_transitions < 0 {
		return -1
	}

	num_ttinfos := PyTuple_Size(ts, utcoff_list)
	if num_ttinfos < 0 {
		return -1
	}

	// Load the transition indices and list
	self.trans_list_utc = make([]int64, num_transitions)
	trans_idx := make([]int, num_transitions)

	for i := range num_transitions {
		num := PyTuple_GetItem(ts, trans_utc, i)
		if num.IsNULL() {
			return -1
		}
		self.trans_list_utc[i] = PyLong_AsLongLong(ts, num)
		if self.trans_list_utc[i] == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}

		num = PyTuple_GetItem(ts, trans_idx_list, i)
		if num.IsNULL() {
			return -1
		}

		cur_trans_idx := PyLong_AsSsize_t(ts, num)
		if cur_trans_idx == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}

		trans_idx[i] = cur_trans_idx
		if uint(cur_trans_idx) >= uint(num_ttinfos) {
			PyErr_Format(ts,
				PyExc_ValueError,
				"Invalid transition index found while reading TZif: %zd",
				cur_trans_idx)

			return -1
		}
	}

	// Load UTC offsets and isdst (size num_ttinfos)
	utcoff := make([]int64, num_ttinfos)
	isdst := make([]bool, num_ttinfos)
	for i := range num_ttinfos {
		num := PyTuple_GetItem(ts, utcoff_list, i)
		if num.IsNULL() {
			return -1
		}

		utcoff[i] = PyLong_AsLong(ts, num)
		if utcoff[i] == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}

		num = PyTuple_GetItem(ts, isdst_list, i)
		if num.IsNULL() {
			return -1
		}

		isdst_with_error := PyObject_IsTrue(ts, num)
		if isdst_with_error == -1 {
			return -1
		}
		isdst[i] = isdst_with_error != 0
	}

	dstoff := make([]int64, num_ttinfos)

	// Derive dstoff and trans_list_wall from the information we've loaded
	utcoff_to_dstoff(trans_idx, utcoff, dstoff, isdst)

	ts_to_local(trans_idx, self.trans_list_utc, utcoff, &self.trans_list_wall)

	// Build _ttinfo objects from utcoff, dstoff and abbr
	self._ttinfos = make([]_ttinfo, num_ttinfos)
	for i := range num_ttinfos {
		tzname := PyTuple_GetItem(ts, abbr, i)
		if tzname.IsNULL() {
			return -1
		}

		if build_ttinfo(ts, state, utcoff[i], dstoff[i], tzname, &self._ttinfos[i]) != 0 {
			return -1
		}
	}

	// Build our mapping from transition to the ttinfo that applies
	self.trans_ttinfos = make([]*_ttinfo, num_transitions)
	for i, ttinfo_idx := range trans_idx {
		self.trans_ttinfos[i] = &self._ttinfos[ttinfo_idx]
	}

	// Set ttinfo_before to the first non-DST transition
	for i := range num_ttinfos {
		if !isdst[i] {
			self.ttinfo_before = &self._ttinfos[i]
			break
		}
	}

	// If there are only DST ttinfos, pick the first one, if there are no
	// ttinfos at all, set ttinfo_before to NULL
	if self.ttinfo_before == nil && num_ttinfos > 0 {
		self.ttinfo_before = &self._ttinfos[0]
	}

	has_tz_str := PyObject_IsTrue(ts, tz_str)
	if has_tz_str < 0 {
		return -1
	}

	if has_tz_str != 0 {
		if parse_tz_str(ts, state, tz_str, &self.tzrule_after) != 0 {
			return -1
		}
	} else {
		if num_ttinfos == 0 {
			PyErr_Format(ts, PyExc_ValueError, "No time zone information found.")
			return -1
		}

		var idx int
		if num_transitions == 0 {
			idx = num_ttinfos - 1
		} else {
			idx = trans_idx[num_transitions-1]
		}

		tti := &self._ttinfos[idx]
		if build_tzrule(ts, state, tti.tzname, NULL, tti.utcoff_seconds, 0, nil,
			nil, &self.tzrule_after) != 0 {
			return -1
		}

		// We've abused the build_tzrule constructor to construct an STD-only
		// rule mimicking whatever ttinfo we've picked up, but it's possible
		// that the one we've picked up is a DST zone, so we need to make sure
		// that the dstoff is set correctly in that case.
		if PyObject_IsTrue(ts, tti.dstoff) != 0 {
			tti_after := &self.tzrule_after.std
			tti_after.dstoff = tti.dstoff
		}
	}

	// Determine if this is a "fixed offset" zone, meaning that the output of
	// the utcoffset, dst and tzname functions does not depend on the specific
	// datetime passed.
	//
	// We make three simplifying assumptions here:
	//
	// 1. If tzrule_after is not std_only, it has transitions that might occur
	//    (it is possible to construct TZ strings that specify STD and DST but
	//    no transitions ever occur, such as AAA0BBB,0/0,J365/25).
	// 2. If self->_ttinfos contains more than one _ttinfo object, the objects
	//    represent different offsets.
	// 3. self->ttinfos contains no unused _ttinfos (in which case an otherwise
	//    fixed-offset zone with extra _ttinfos defined may appear to *not* be
	//    a fixed offset zone).
	//
	// Violations to these assumptions would be fairly exotic, and exotic
	// zones should almost certainly not be used with datetime.time (the
	// only thing that would be affected by this).
	if num_ttinfos > 1 || !self.tzrule_after.std_only {
		self.fixed_offset = false
	} else if num_ttinfos == 0 {
		self.fixed_offset = true
	} else {
		constant_offset := ttinfo_eq(ts, &self._ttinfos[0], &self.tzrule_after.std)
		if constant_offset < 0 {
			return -1
		}
		self.fixed_offset = constant_offset != 0
	}

	return 0
}

/* Function to calculate the local timestamp of a transition from the year. */
func (self *CalendarRule) year_to_timestamp(year int) int64 {
	// We want (year, month, day of month); we have year and month, but we
	// need to turn (week, day-of-week) into day-of-month
	//
	// Week 1 is the first week in which day `day` (where 0 = Sunday) appears.
	// Week 5 represents the last occurrence of day `day`, so we need to know
	// the first weekday of the month and the number of days in the month.
	first_day := (zoneinfo_ymd_to_ord(year, int(self.month), 1) + 6) % 7
	days_in_month := DAYS_IN_MONTH[self.month]
	if self.month == 2 && is_leap_year(year) {
		days_in_month += 1
	}

	// This equation seems magical, so I'll break it down:
	// 1. calendar says 0 = Monday, POSIX says 0 = Sunday so we need first_day
	//    + 1 to get 1 = Monday -> 7 = Sunday, which is still equivalent
	//    because this math is mod 7
	// 2. Get first day - desired day mod 7 (adjusting by 7 for negative
	//    numbers so that -1 % 7 = 6).
	// 3. Add 1 because month days are a 1-based index.
	month_day := (int(self.day) - (first_day + 1)) % 7
	if month_day < 0 {
		month_day += 7
	}
	month_day += 1

	// Now use a 0-based index version of `week` to calculate the w-th
	// occurrence of `day`
	month_day += (int(self.week) - 1) * 7

	// month_day will only be > days_in_month if w was 5, and `w` means "last
	// occurrence of `d`", so now we just check if we over-shot the end of the
	// month and if so knock off 1 week.
	if month_day > days_in_month {
		month_day -= 7
	}

	ordinal := int64(zoneinfo_ymd_to_ord(year, int(self.month), month_day) - EPOCHORDINAL)
	return ordinal*86400 + int64(self.hour)*3600 +
		int64(self.minute)*60 + int64(self.second)
}

/* Constructor for CalendarRule. */
func calendarrule_new(ts *ThreadState, month, week, day, hour, minute, second int, out *CalendarRule) int {
	// These bounds come from the POSIX standard, which describes an Mm.n.d
	// rule as:
	//
	//   The d'th day (0 <= d <= 6) of week n of month m of the year (1 <= n <=
	//   5, 1 <= m <= 12, where week 5 means "the last d day in month m" which
	//   may occur in either the fourth or the fifth week). Week 1 is the first
	//   week in which the d'th day occurs. Day zero is Sunday.
	if month < 1 || month > 12 {
		PyErr_Format(ts, PyExc_ValueError, "Month must be in [1, 12]")
		return -1
	}

	if week < 1 || week > 5 {
		PyErr_Format(ts, PyExc_ValueError, "Week must be in [1, 5]")
		return -1
	}

	if day < 0 || day > 6 {
		PyErr_Format(ts, PyExc_ValueError, "Day must be in [0, 6]")
		return -1
	}

	if hour < -167 || hour > 167 {
		PyErr_Format(ts, PyExc_ValueError, "Hour must be in [0, 167]")
		return -1
	}

	*out = CalendarRule{
		month:  uint8(month),
		week:   uint8(week),
		day:    uint8(day),
		hour:   int16(hour),
		minute: int8(minute),
		second: int8(second),
	}
	return 0
}

/* Function to calculate the local timestamp of a transition from the year.
 *
 * This translates the day of the year into a local timestamp - either a
 * 1-based Julian day, not including leap days, or the 0-based year-day,
 * including leap days.
 * */
func (self *DayRule) year_to_timestamp(year int) int64 {
	// ymd_to_ord calculates the number of days since 0001-01-01, but we want
	// to know the number of days since 1970-01-01, so we must subtract off
	// the equivalent of ymd_to_ord(1970, 1, 1).
	//
	// We subtract off an additional 1 day to account for January 1st (we want
	// the number of full days *before* the date of the transition - partial
	// days are accounted for in the hour, minute and second portions.
	days_before_year := int64(zoneinfo_ymd_to_ord(year, 1, 1) - EPOCHORDINAL - 1)

	// The Julian day specification skips over February 29th in leap years,
	// from the POSIX standard:
	//
	//   Leap days shall not be counted. That is, in all years-including leap
	//   years-February 28 is day 59 and March 1 is day 60. It is impossible to
	//   refer explicitly to the occasional February 29.
	//
	// This is actually more useful than you'd think - if you want a rule that
	// always transitions on a given calendar day (other than February 29th),
	// you would use a Julian day, e.g. J91 always refers to April 1st and J365
	// always refers to December 31st.
	day := self.day
	if self.julian != 0 && day >= 60 && is_leap_year(year) {
		day += 1
	}

	return (days_before_year+int64(day))*86400 + int64(self.hour)*3600 +
		int64(self.minute)*60 + int64(self.second)
}

/* Constructor for DayRule. */
func dayrule_new(ts *ThreadState, julian, day, hour, minute, second int, out *DayRule) int {
	// The POSIX standard specifies that Julian days must be in the range (1 <=
	// n <= 365) and that non-Julian (they call it "0-based Julian") days must
	// be in the range (0 <= n <= 365).
	if day < julian || day > 365 {
		PyErr_Format(ts, PyExc_ValueError, "day must be in [%d, 365], not: %d",
			julian, day)
		return -1
	}

	if hour < -167 || hour > 167 {
		PyErr_Format(ts, PyExc_ValueError, "Hour must be in [0, 167]")
		return -1
	}

	*out = DayRule{
		julian: uint8(julian),
		day:    uint16(day),
		hour:   int16(hour),
		minute: int8(minute),
		second: int8(second),
	}
	return 0
}

/* Calculate the start and end rules for a _tzrule in the given year. */
func tzrule_transitions(rule *_tzrule, year int, start, end *int64) {
	*start = rule.start.year_to_timestamp(year)
	*end = rule.end.year_to_timestamp(year)
}

/* Calculate the _ttinfo that applies at a given local time from a _tzrule.
 *
 * This takes a local timestamp and fold for disambiguation purposes; the year
 * could technically be calculated from the timestamp, but given that the
 * callers of this function already have the year information accessible from
 * the datetime struct, it is taken as an additional parameter to reduce
 * unnecessary calculation.
 * */
func find_tzrule_ttinfo(rule *_tzrule, timestamp int64, fold, year int) *_ttinfo {
	if rule.std_only {
		return &rule.std
	}

	var start, end int64
	var isdst bool

	tzrule_transitions(rule, year, &start, &end)

	// With fold = 0, the period (denominated in local time) with the smaller
	// offset starts at the end of the gap and ends at the end of the fold;
	// with fold = 1, it runs from the start of the gap to the beginning of the
	// fold.
	//
	// So in order to determine the DST boundaries we need to know both the
	// fold and whether DST is positive or negative (rare), and it turns out
	// that this boils down to fold XOR is_positive.
	if (fold != 0) == (rule.dst_diff >= 0) {
		end -= int64(rule.dst_diff)
	} else {
		start += int64(rule.dst_diff)
	}

	if start < end {
		isdst = (timestamp >= start) && (timestamp < end)
	} else {
		isdst = (timestamp < end) || (timestamp >= start)
	}

	if isdst {
		return &rule.dst
	}
	return &rule.std
}

/* Calculate the ttinfo and fold that applies for a _tzrule at an epoch time.
 *
 * This function can determine the _ttinfo that applies at a given epoch time,
 * (analogous to trans_list_utc), and whether or not the datetime is in a fold.
 * This is to be used in the .fromutc() function.
 *
 * The year is technically a redundant parameter, because it can be calculated
 * from the timestamp, but all callers of this function should have the year
 * in the datetime struct anyway, so taking it as a parameter saves unnecessary
 * calculation.
 **/
func find_tzrule_ttinfo_fromutc(rule *_tzrule, timestamp int64, year int, fold *int) *_ttinfo {
	if rule.std_only {
		*fold = 0
		return &rule.std
	}

	var start, end int64
	var isdst bool
	tzrule_transitions(rule, year, &start, &end)
	start -= rule.std.utcoff_seconds
	end -= rule.dst.utcoff_seconds

	if start < end {
		isdst = (timestamp >= start) && (timestamp < end)
	} else {
		isdst = (timestamp < end) || (timestamp >= start)
	}

	// For positive DST, the ambiguous period is one dst_diff after the end of
	// DST; for negative DST, the ambiguous period is one dst_diff before the
	// start of DST.
	var ambig_start, ambig_end int64
	if rule.dst_diff > 0 {
		ambig_start = end
		ambig_end = end + int64(rule.dst_diff)
	} else {
		ambig_start = start
		ambig_end = start - int64(rule.dst_diff)
	}

	*fold = 0
	if (timestamp >= ambig_start) && (timestamp < ambig_end) {
		*fold = 1
	}

	if isdst {
		return &rule.dst
	}
	return &rule.std
}

// zoneinfo_at returns the byte at p of the C string s: NUL past its end.
func zoneinfo_at(s string, p int) byte {
	if p < len(s) {
		return s[p]
	}
	return 0
}

/* Parse a TZ string in the format specified by the POSIX standard:
 *
 *  std offset[dst[offset],start[/time],end[/time]]
 *
 *  std and dst must be 3 or more characters long and must not contain a
 *  leading colon, embedded digits, commas, nor a plus or minus signs; The
 *  spaces between "std" and "offset" are only for display and are not actually
 *  present in the string.
 *
 *  The format of the offset is ``[+|-]hh[:mm[:ss]]``
 *
 * See the POSIX.1 spec: IEE Std 1003.1-2018 §8.3:
 *
 * https://pubs.opengroup.org/onlinepubs/9699919799/basedefs/V1_chap08.html
 */
func parse_tz_str(ts *ThreadState, state *zoneinfo_state, tz_str_obj Value, out *_tzrule) int {
	var std_abbr, dst_abbr Value
	var start, end TransitionRuleType
	// Initialize offsets to invalid value (> 24 hours)
	std_offset := int64(1 << 20)
	dst_offset := int64(1 << 20)

	tz_str, ok := PyBytes_AsString(ts, tz_str_obj)
	if !ok {
		return -1
	}
	// orochi: a C string ends at its first NUL.
	if i := strings.IndexByte(tz_str, 0); i >= 0 {
		tz_str = tz_str[:i]
	}
	p := 0

	// Read the `std` abbreviation, which must be at least 3 characters long.
	if parse_abbr(tz_str, &p, &std_abbr) != 0 {
		PyErr_Format(ts, PyExc_ValueError, "Invalid STD format in %R", tz_str_obj)
		return -1
	}

	// Now read the STD offset, which is required
	if parse_tz_delta(tz_str, &p, &std_offset) != 0 {
		PyErr_Format(ts, PyExc_ValueError, "Invalid STD offset in %R", tz_str_obj)
		return -1
	}

	// If the string ends here, there is no DST, otherwise we must parse the
	// DST abbreviation and start and end dates and times.
	if zoneinfo_at(tz_str, p) == 0 {
		goto complete
	}

	if parse_abbr(tz_str, &p, &dst_abbr) != 0 {
		PyErr_Format(ts, PyExc_ValueError, "Invalid DST format in %R", tz_str_obj)
		return -1
	}

	if zoneinfo_at(tz_str, p) == ',' {
		// From the POSIX standard:
		//
		// If no offset follows dst, the alternative time is assumed to be one
		// hour ahead of standard time.
		dst_offset = std_offset + 3600
	} else {
		if parse_tz_delta(tz_str, &p, &dst_offset) != 0 {
			PyErr_Format(ts, PyExc_ValueError, "Invalid DST offset in %R",
				tz_str_obj)
			return -1
		}
	}

	for _, transition := range [2]*TransitionRuleType{&start, &end} {
		if zoneinfo_at(tz_str, p) != ',' {
			PyErr_Format(ts, PyExc_ValueError,
				"Missing transition rules in TZ string: %R",
				tz_str_obj)
			return -1
		}
		p++

		if parse_transition_rule(ts, tz_str, &p, transition) != 0 {
			PyErr_Format(ts, PyExc_ValueError,
				"Malformed transition rule in TZ string: %R",
				tz_str_obj)
			return -1
		}
	}

	if zoneinfo_at(tz_str, p) != 0 {
		PyErr_Format(ts, PyExc_ValueError,
			"Extraneous characters at end of TZ string: %R",
			tz_str_obj)
		return -1
	}

complete:
	return build_tzrule(ts, state, std_abbr, dst_abbr, std_offset, dst_offset,
		start, end, out)
}

func zoneinfo_parse_digits(s string, p *int, min, max int, value *int) int {
	*value = 0
	for i := 0; i < max; i, *p = i+1, *p+1 {
		c := zoneinfo_at(s, *p)
		if !Py_ISDIGIT(c) {
			if i < min {
				return -1
			}
			return 0
		}
		*value *= 10
		*value += int(c - '0')
	}
	return 0
}

/* Parse the STD and DST abbreviations from a TZ string. */
func parse_abbr(s string, p *int, abbr *Value) int {
	ptr := *p
	var str_start, str_end int

	if zoneinfo_at(s, ptr) == '<' {
		ptr++
		str_start = ptr
		for {
			buff := zoneinfo_at(s, ptr)
			if buff == '>' {
				break
			}
			// From the POSIX standard:
			//
			//   In the quoted form, the first character shall be the less-than
			//   ( '<' ) character and the last character shall be the
			//   greater-than ( '>' ) character. All characters between these
			//   quoting characters shall be alphanumeric characters from the
			//   portable character set in the current locale, the plus-sign (
			//   '+' ) character, or the minus-sign ( '-' ) character. The std
			//   and dst fields in this case shall not include the quoting
			//   characters.
			if !Py_ISALPHA(buff) && !Py_ISDIGIT(buff) && buff != '+' &&
				buff != '-' {
				return -1
			}
			ptr++
		}
		str_end = ptr
		if str_end == str_start {
			return -1
		}
		ptr++
	} else {
		str_start = ptr
		// From the POSIX standard:
		//
		//   In the unquoted form, all characters in these fields shall be
		//   alphabetic characters from the portable character set in the
		//   current locale.
		for Py_ISALPHA(zoneinfo_at(s, ptr)) {
			ptr++
		}
		str_end = ptr
		if str_end == str_start {
			return -1
		}
	}

	*abbr = PyUnicode_FromString(s[str_start:str_end])

	*p = ptr
	return 0
}

/* Parse a UTC offset from a TZ str. */
func parse_tz_delta(s string, p *int, total_seconds *int64) int {
	// From the POSIX spec:
	//
	//   Indicates the value added to the local time to arrive at Coordinated
	//   Universal Time. The offset has the form:
	//
	//   hh[:mm[:ss]]
	//
	//   One or more digits may be used; the value is always interpreted as a
	//   decimal number.
	//
	// The POSIX spec says that the values for `hour` must be between 0 and 24
	// hours, but RFC 8536 §3.3.1 specifies that the hours part of the
	// transition times may be signed and range from -167 to 167.
	hours := 0
	minutes := 0
	seconds := 0

	if parse_transition_time(s, p, &hours, &minutes, &seconds) != 0 {
		return -1
	}

	if hours > 24 || hours < -24 {
		return -1
	}

	// Negative numbers correspond to *positive* offsets, from the spec:
	//
	//   If preceded by a '-', the timezone shall be east of the Prime
	//   Meridian; otherwise, it shall be west (which may be indicated by
	//   an optional preceding '+' ).
	*total_seconds = -int64((hours * 3600) + (minutes * 60) + seconds)
	return 0
}

/* Parse the date portion of a transition rule. */
func parse_transition_rule(ts *ThreadState, s string, p *int, out *TransitionRuleType) int {
	// The full transition rule indicates when to change back and forth between
	// STD and DST, and has the form:
	//
	//   date[/time],date[/time]
	//
	// This function parses an individual date[/time] section, and returns
	// the number of characters that contributed to the transition rule. This
	// does not include the ',' at the end of the first rule.
	//
	// The POSIX spec states that if *time* is not given, the default is 02:00.
	ptr := *p
	hour := 2
	minute := 0
	second := 0

	// Rules come in one of three flavors:
	//
	//   1. Jn: Julian day n, with no leap days.
	//   2. n: Day of year (0-based, with leap days)
	//   3. Mm.n.d: Specifying by month, week and day-of-week.

	if zoneinfo_at(s, ptr) == 'M' {
		var month, week, day int
		ptr++

		if zoneinfo_parse_digits(s, &ptr, 1, 2, &month) != 0 {
			return -1
		}
		if zoneinfo_at(s, ptr) != '.' {
			return -1
		}
		ptr++
		if zoneinfo_parse_digits(s, &ptr, 1, 1, &week) != 0 {
			return -1
		}
		if zoneinfo_at(s, ptr) != '.' {
			return -1
		}
		ptr++
		if zoneinfo_parse_digits(s, &ptr, 1, 1, &day) != 0 {
			return -1
		}

		if zoneinfo_at(s, ptr) == '/' {
			ptr++
			if parse_transition_time(s, &ptr, &hour, &minute, &second) != 0 {
				return -1
			}
		}

		rv := &CalendarRule{}
		if calendarrule_new(ts, month, week, day, hour, minute, second, rv) != 0 {
			return -1
		}

		*out = rv
	} else {
		julian := 0
		day := 0
		if zoneinfo_at(s, ptr) == 'J' {
			julian = 1
			ptr++
		}

		if zoneinfo_parse_digits(s, &ptr, 1, 3, &day) != 0 {
			return -1
		}

		if zoneinfo_at(s, ptr) == '/' {
			ptr++
			if parse_transition_time(s, &ptr, &hour, &minute, &second) != 0 {
				return -1
			}
		}

		rv := &DayRule{}
		if dayrule_new(ts, julian, day, hour, minute, second, rv) != 0 {
			return -1
		}
		*out = rv
	}

	*p = ptr
	return 0
}

/* Parse the time portion of a transition rule (e.g. following an /) */
func parse_transition_time(s string, p *int, hour, minute, second *int) int {
	// From the spec:
	//
	//   The time has the same format as offset except that no leading sign
	//   ( '-' or '+' ) is allowed.
	//
	// The format for the offset is:
	//
	//   h[h][:mm[:ss]]
	//
	// RFC 8536 also allows transition times to be signed and to range from
	// -167 to +167.
	ptr := *p
	sign := 1

	if c := zoneinfo_at(s, ptr); c == '-' || c == '+' {
		if c == '-' {
			sign = -1
		}
		ptr++
	}

	// The hour can be 1 to 3 numeric characters
	if zoneinfo_parse_digits(s, &ptr, 1, 3, hour) != 0 {
		return -1
	}
	*hour *= sign

	// Minutes and seconds always of the format ":dd"
	if zoneinfo_at(s, ptr) == ':' {
		ptr++
		if zoneinfo_parse_digits(s, &ptr, 2, 2, minute) != 0 {
			return -1
		}
		*minute *= sign

		if zoneinfo_at(s, ptr) == ':' {
			ptr++
			if zoneinfo_parse_digits(s, &ptr, 2, 2, second) != 0 {
				return -1
			}
			*second *= sign
		}
	}

	*p = ptr
	return 0
}

/* Constructor for a _tzrule.
 *
 * If `dst_abbr` is NULL, this will construct an "STD-only" _tzrule, in which
 * case `dst_offset` will be ignored and `start` and `end` are expected to be
 * NULL as well.
 *
 * Returns 0 on success.
 */
func build_tzrule(ts *ThreadState, state *zoneinfo_state, std_abbr, dst_abbr Value,
	std_offset, dst_offset int64, start, end TransitionRuleType, out *_tzrule) int {
	var rv _tzrule

	rv.start = start
	rv.end = end

	if build_ttinfo(ts, state, std_offset, 0, std_abbr, &rv.std) != 0 {
		return -1
	}

	if !dst_abbr.IsNULL() {
		rv.dst_diff = int(dst_offset - std_offset)
		if build_ttinfo(ts, state, dst_offset, int64(rv.dst_diff), dst_abbr, &rv.dst) != 0 {
			return -1
		}
	} else {
		rv.std_only = true
	}

	*out = rv

	return 0
}

/* Calculate DST offsets from transitions and UTC offsets
 *
 * This is necessary because each C `ttinfo` only contains the UTC offset,
 * time zone abbreviation and an isdst boolean - it does not include the
 * amount of the DST offset, but we need the amount for the dst() function.
 *
 * Thus function uses heuristics to infer what the offset should be, so it
 * is not guaranteed that this will work for all zones. If we cannot assign
 * a value for a given DST offset, we'll assume it's 1H rather than 0H, so
 * bool(dt.dst()) will always match ttinfo.isdst.
 */
func utcoff_to_dstoff(trans_idx []int, utcoffs, dstoffs []int64, isdsts []bool) {
	num_transitions := len(trans_idx)
	num_ttinfos := len(utcoffs)
	dst_count := 0
	dst_found := 0
	for range num_ttinfos {
		dst_count++
	}

	for i := 1; i < num_transitions; i++ {
		if dst_count == dst_found {
			break
		}

		idx := trans_idx[i]
		comp_idx := trans_idx[i-1]

		// Only look at DST offsets that have nto been assigned already
		if !isdsts[idx] || dstoffs[idx] != 0 {
			continue
		}

		dstoff := int64(0)
		utcoff := utcoffs[idx]

		if !isdsts[comp_idx] {
			dstoff = utcoff - utcoffs[comp_idx]
		}

		if dstoff == 0 && idx < (num_ttinfos-1) && i+1 < num_transitions {
			comp_idx = trans_idx[i+1]

			// If the following transition is also DST and we couldn't find
			// the DST offset by this point, we're going to have to skip it
			// and hope this transition gets assigned later
			if isdsts[comp_idx] {
				continue
			}

			dstoff = utcoff - utcoffs[comp_idx]
		}

		if dstoff != 0 {
			dst_found++
			dstoffs[idx] = dstoff
		}
	}

	if dst_found < dst_count {
		// If there are time zones we didn't find a value for, we'll end up
		// with dstoff = 0 for something where isdst=1. This is obviously
		// wrong - one hour will be a much better guess than 0.
		for idx := range num_ttinfos {
			if isdsts[idx] && dstoffs[idx] == 0 {
				dstoffs[idx] = 3600
			}
		}
	}
}

/* Calculate transitions in local time from UTC time and offsets.
 *
 * We want to know when each transition occurs, denominated in the number of
 * nominal wall-time seconds between 1970-01-01T00:00:00 and the transition in
 * *local time* (note: this is *not* equivalent to the output of
 * datetime.timestamp, which is the total number of seconds actual elapsed
 * since 1970-01-01T00:00:00Z in UTC).
 *
 * This is an ambiguous question because "local time" can be ambiguous - but it
 * is disambiguated by the `fold` parameter, so we allocate two arrays:
 *
 *  trans_local[0]: The wall-time transitions for fold=0
 *  trans_local[1]: The wall-time transitions for fold=1
 */
func ts_to_local(trans_idx []int, trans_utc []int64, utcoff []int64, trans_local *[2][]int64) {
	num_transitions := len(trans_idx)
	num_ttinfos := len(utcoff)
	if num_transitions == 0 {
		return
	}

	// Copy the UTC transitions into each array to be modified in place later
	for i := range 2 {
		trans_local[i] = append([]int64(nil), trans_utc...)
	}

	var offset_0, offset_1 int64
	if num_ttinfos > 1 {
		offset_0 = utcoff[0]
		offset_1 = utcoff[trans_idx[0]]

		if offset_1 > offset_0 {
			offset_0, offset_1 = offset_1, offset_0
		}
	} else {
		offset_0 = utcoff[0]
		offset_1 = utcoff[0]
	}

	trans_local[0][0] += offset_0
	trans_local[1][0] += offset_1

	for i := 1; i < num_transitions; i++ {
		offset_0 = utcoff[trans_idx[i-1]]
		offset_1 = utcoff[trans_idx[i]]

		if offset_1 > offset_0 {
			offset_1, offset_0 = offset_0, offset_1
		}

		trans_local[0][i] += offset_0
		trans_local[1][i] += offset_1
	}
}

/* Simple bisect_right binary search implementation */
func zoneinfo_bisect(value int64, arr []int64) int {
	lo := 0
	hi := len(arr)

	for lo < hi {
		m := (lo + hi) / 2
		if arr[m] > value {
			hi = m
		} else {
			lo = m + 1
		}
	}

	return hi
}

/* Find the ttinfo rules that apply at a given local datetime. */
func find_ttinfo(ts *ThreadState, state *zoneinfo_state, self *PyZoneInfo_ZoneInfo, dt Value) *_ttinfo {
	// datetime.time has a .tzinfo attribute that passes None as the dt
	// argument; it only really has meaning for fixed-offset zones.
	if Is(dt, Py_None) {
		if self.fixed_offset {
			return &self.tzrule_after.std
		}
		return &state.NO_TTINFO
	}

	var timestamp int64
	if get_local_timestamp(ts, dt, &timestamp) != 0 {
		return nil
	}

	var fold, year int
	if PyDateTime_Check(dt) {
		fold = DATE_GET_FOLD(dt)
		year = GET_YEAR(dt)
	} else {
		// orochi: C reads the fields of a datetime whatever dt is.
		year = zoneinfo_year_of(timestamp)
	}
	if fold != 0 {
		fold = 1
	}
	local_transitions := self.trans_list_wall[fold]
	num_trans := len(local_transitions)

	if num_trans != 0 && timestamp < local_transitions[0] {
		return self.ttinfo_before
	} else if num_trans == 0 || timestamp > local_transitions[num_trans-1] {
		return find_tzrule_ttinfo(&self.tzrule_after, timestamp, fold, year)
	}
	idx := zoneinfo_bisect(timestamp, local_transitions) - 1
	return self.trans_ttinfos[idx]
}

// zoneinfo_year_of returns the year of a local timestamp, held to the years
// of a datetime.
func zoneinfo_year_of(timestamp int64) int {
	ord := timestamp/86400 + EPOCHORDINAL
	if ord < 1 {
		return MINYEAR
	}
	if ord > int64(zoneinfo_ymd_to_ord(MAXYEAR, 12, 31)) {
		return MAXYEAR
	}
	var year, month, day int
	ord_to_ymd(int(ord), &year, &month, &day)
	return year
}

func is_leap_year(year int) bool {
	ayear := uint32(year)
	return ayear%4 == 0 && (ayear%100 != 0 || ayear%400 == 0)
}

/* Calculates ordinal datetime from year, month and day. */
func zoneinfo_ymd_to_ord(y, m, d int) int {
	y -= 1
	days_before_year := (y * 365) + (y / 4) - (y / 100) + (y / 400)
	yearday := DAYS_BEFORE_MONTH[m]
	if m > 2 && is_leap_year(y+1) {
		yearday += 1
	}

	return days_before_year + yearday + d
}

/* Calculate the number of seconds since 1970-01-01 in local time.
 *
 * This gets a datetime in the same "units" as self->trans_list_wall so that we
 * can easily determine which transitions a datetime falls between. See the
 * comment above ts_to_local for more information.
 * */
func get_local_timestamp(ts *ThreadState, dt Value, local_ts *int64) int {
	var hour, minute, second int
	var ord int
	if PyDateTime_CheckExact(dt) {
		y := GET_YEAR(dt)
		m := GET_MONTH(dt)
		d := GET_DAY(dt)
		hour = DATE_GET_HOUR(dt)
		minute = DATE_GET_MINUTE(dt)
		second = DATE_GET_SECOND(dt)

		ord = zoneinfo_ymd_to_ord(y, m, d)
	} else {
		num := zoneinfo_call_method(ts, dt, "toordinal")
		if num.IsNULL() {
			return -1
		}

		// orochi: C keeps each of the four in an int.
		ord = int(int32(PyLong_AsLong(ts, num)))
		if ord == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}

		for _, field := range [3]struct {
			name string
			out  *int
		}{{"hour", &hour}, {"minute", &minute}, {"second", &second}} {
			num = PyObject_GetAttrString(ts, dt, field.name)
			if num.IsNULL() {
				return -1
			}
			*field.out = int(int32(PyLong_AsLong(ts, num)))
			if *field.out == -1 && PyErr_Occurred(ts) != nil {
				return -1
			}
		}
	}

	*local_ts = int64(ord-EPOCHORDINAL)*86400 +
		int64(hour*3600+minute*60+second)

	return 0
}

/////
// Functions for cache handling

/* Constructor for StrongCacheNode */
func strong_cache_node_new(key, zone Value) *StrongCacheNode {
	return &StrongCacheNode{key: key, zone: zone}
}

/* Removes a node from the cache and update its neighbors.
 *
 * This is used both when ejecting a node from the cache and when moving it to
 * the front of the cache.
 */
func remove_from_strong_cache(state *zoneinfo_state, node *StrongCacheNode) {
	if state.ZONEINFO_STRONG_CACHE == node {
		state.ZONEINFO_STRONG_CACHE = node.next
	}

	if node.prev != nil {
		node.prev.next = node.next
	}

	if node.next != nil {
		node.next.prev = node.prev
	}

	node.next = nil
	node.prev = nil
}

/* Retrieves the node associated with a key, if it exists.
 *
 * This traverses the strong cache until it finds a matching key and returns a
 * pointer to the relevant node if found. Returns NULL if no node is found.
 *
 * root may be NULL, indicating an empty cache.
 */
func find_in_strong_cache(ts *ThreadState, root *StrongCacheNode, key Value) *StrongCacheNode {
	for node := root; node != nil; node = node.next {
		if Is(key, node.key) ||
			(PyUnicode_Check(key) && PyUnicode_Check(node.key) &&
				PyUnicode_Equal(ts, key, node.key) != 0) {
			return node
		}
	}

	return nil
}

/* Ejects a given key from the class's strong cache, if applicable.
 *
 * This function is used to enable the per-key functionality in clear_cache.
 */
func eject_from_strong_cache(ts *ThreadState, state *zoneinfo_state, typ *TypeObject, key Value) int {
	if typ != state.ZoneInfoType {
		return 0
	}

	cache := state.ZONEINFO_STRONG_CACHE
	node := find_in_strong_cache(ts, cache, key)
	if node != nil {
		remove_from_strong_cache(state, node)
	} else if PyErr_Occurred(ts) != nil {
		return -1
	}
	return 0
}

/* Moves a node to the front of the LRU cache.
 *
 * The strong cache is an LRU cache, so whenever a given node is accessed, if
 * it is not at the front of the cache, it needs to be moved there.
 */
func move_strong_cache_node_to_front(state *zoneinfo_state, root **StrongCacheNode, node *StrongCacheNode) {
	root_p := *root
	if root_p == node {
		return
	}

	remove_from_strong_cache(state, node)

	node.prev = nil
	node.next = root_p

	if root_p != nil {
		root_p.prev = node
	}

	*root = node
}

/* Retrieves a ZoneInfo from the strong cache if it's present.
 *
 * This function finds the ZoneInfo by key and if found will move the node to
 * the front of the LRU cache and return a new reference to it. It returns NULL
 * if the key is not in the cache.
 *
 * The strong cache is currently only implemented for the base class, so this
 * always returns a cache miss for subclasses.
 */
func zone_from_strong_cache(ts *ThreadState, state *zoneinfo_state, typ *TypeObject, key Value) Value {
	if typ != state.ZoneInfoType {
		return NULL // Strong cache currently only implemented for base class
	}

	cache := state.ZONEINFO_STRONG_CACHE
	node := find_in_strong_cache(ts, cache, key)

	if node != nil {
		root := &state.ZONEINFO_STRONG_CACHE
		move_strong_cache_node_to_front(state, root, node)
		return node.zone
	}

	return NULL // Cache miss
}

/* Inserts a new key into the strong LRU cache.
 *
 * This function is only to be used after a cache miss - it creates a new node
 * at the front of the cache and ejects any stale entries (keeping the size of
 * the cache to at most ZONEINFO_STRONG_CACHE_MAX_SIZE).
 */
func update_strong_cache(state *zoneinfo_state, typ *TypeObject, key, zone Value) {
	if typ != state.ZoneInfoType {
		return
	}

	new_node := strong_cache_node_new(key, zone)
	root := &state.ZONEINFO_STRONG_CACHE
	move_strong_cache_node_to_front(state, root, new_node)

	node := new_node.next
	for i := 1; i < ZONEINFO_STRONG_CACHE_MAX_SIZE; i++ {
		if node == nil {
			return
		}
		node = node.next
	}

	// Everything beyond this point needs to be freed
	if node != nil {
		if node.prev != nil {
			node.prev.next = nil
		}
	}
}

/* Clears all entries into a type's strong cache.
 *
 * Because the strong cache is not implemented for subclasses, this is a no-op
 * for everything except the base class.
 */
func clear_strong_cache(state *zoneinfo_state, typ *TypeObject) {
	if typ != state.ZoneInfoType {
		return
	}

	state.ZONEINFO_STRONG_CACHE = nil
}

func new_weak_cache(ts *ThreadState) Value {
	WeakValueDictionary := PyImport_ImportModuleAttrString(ts, "weakref", "WeakValueDictionary")
	if WeakValueDictionary.IsNULL() {
		return NULL
	}
	return PyObject_CallNoArgs(ts, WeakValueDictionary)
}

// This function is not idempotent and must be called on a new module object.
func initialize_caches(ts *ThreadState, state *zoneinfo_state) int {
	state.TIMEDELTA_CACHE = newDict().value()

	state.ZONEINFO_WEAK_CACHE = new_weak_cache(ts)
	if state.ZONEINFO_WEAK_CACHE.IsNULL() {
		return -1
	}

	return 0
}

func zoneinfo_init_subclass(ts *ThreadState, cls Value, args *TupleObject, kwargs *DictObject) Value {
	weak_cache := new_weak_cache(ts)
	if weak_cache.IsNULL() {
		return NULL
	}

	if PyObject_SetAttrString(ts, cls, "_weak_cache",
		weak_cache) < 0 {
		return NULL
	}
	return Py_None
}

// ///
// Specify the ZoneInfo type
var zoneinfo_methods = []PyMethodDef{
	{MlName: "clear_cache", MlMeth: methMethod(zoneinfo_ZoneInfo_clear_cache), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS | METH_CLASS, MlDoc: zoneinfo_ZoneInfo_clear_cache__doc__},
	{MlName: "no_cache", MlMeth: methMethod(zoneinfo_ZoneInfo_no_cache), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS | METH_CLASS, MlDoc: zoneinfo_ZoneInfo_no_cache__doc__},
	{MlName: "from_file", MlMeth: methMethod(zoneinfo_ZoneInfo_from_file), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS | METH_CLASS, MlDoc: zoneinfo_ZoneInfo_from_file__doc__},
	{MlName: "utcoffset", MlMeth: methMethod(zoneinfo_ZoneInfo_utcoffset), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: zoneinfo_ZoneInfo_utcoffset__doc__},
	{MlName: "dst", MlMeth: methMethod(zoneinfo_ZoneInfo_dst), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: zoneinfo_ZoneInfo_dst__doc__},
	{MlName: "tzname", MlMeth: methMethod(zoneinfo_ZoneInfo_tzname), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: zoneinfo_ZoneInfo_tzname__doc__},
	{MlName: "fromutc", MlMeth: methO(zoneinfo_fromutc), MlFlags: METH_O,
		MlDoc: "Given a datetime with local time in UTC, retrieve an adjusted " +
			"datetime in local time."},
	{MlName: "__reduce__", MlMeth: methNoargs(zoneinfo_reduce), MlFlags: METH_NOARGS,
		MlDoc: "Function for serialization with the pickle protocol."},
	{MlName: "_unpickle", MlMeth: methMethod(zoneinfo_ZoneInfo__unpickle), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS | METH_CLASS, MlDoc: zoneinfo_ZoneInfo__unpickle__doc__},
	{MlName: "__init_subclass__", MlMeth: methVarargsKw(zoneinfo_init_subclass), MlFlags: METH_VARARGS | METH_KEYWORDS | METH_CLASS,
		MlDoc: "Function to initialize subclasses."},
}

var zoneinfo_members = []PyMemberDef{
	{Name: "key", Get: func(ts *ThreadState, obj Value) Value {
		return PyZoneInfo_ZoneInfo_CAST(obj).key
	}, Flags: Py_READONLY, ReadOnly: true},
}

var zoneinfo_spec = asyncio_type_spec{
	name:           "zoneinfo.ZoneInfo",
	basicsize:      sizeofPyZoneInfo_ZoneInfo,
	flags:          Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
	layout:         layoutOfWeak(0, func(o *PyZoneInfo_ZoneInfo) **weakrefList { return &o.weakreflist }),
	base:           &PyDateTime_TZInfoType,
	weaklistoffset: offsetofPyZoneInfo_ZoneInfoWeakreflist,
	slots: func(t *TypeObject) {
		t.TpRepr = zoneinfo_repr
		t.TpStr = zoneinfo_str
		t.TpGetattro = PyObject_GenericGetAttr
		t.TpMethods = zoneinfo_methods
		t.TpMembers = zoneinfo_members
		t.TpNew = zoneinfo_ZoneInfo
	},
}

/////
// Specify the _zoneinfo module

func zoneinfomodule_exec(ts *ThreadState, m Value) int {
	// PyDateTime_IMPORT. orochi: the C API is capi; the import of the capsule
	// fails, as C's does, where _datetime is not available.
	if PyCapsule_Import(ts, PyDateTime_CAPSULE_NAME, 0) == nil {
		return -1
	}

	state := &zoneinfo_state{}
	PyModule_SetState(m, state)
	state.ZoneInfoType = asyncio_type_from_spec(ts, m, &zoneinfo_spec)
	if state.ZoneInfoType == nil {
		return -1
	}

	if PyModule_AddObjectRef(ts, m, "ZoneInfo", typeValue(state.ZoneInfoType)) < 0 {
		return -1
	}

	/* Populate imports */
	state._tzpath_find_tzfile = PyImport_ImportModuleAttrString(ts, "zoneinfo._tzpath", "find_tzfile")
	if state._tzpath_find_tzfile.IsNULL() {
		return -1
	}

	state.io_open = PyImport_ImportModuleAttrString(ts, "io", "open")
	if state.io_open.IsNULL() {
		return -1
	}

	state._common_mod = PyImport_ImportModule(ts, "zoneinfo._common")
	if state._common_mod.IsNULL() {
		return -1
	}

	state.NO_TTINFO.utcoff = Py_None
	state.NO_TTINFO.dstoff = Py_None
	state.NO_TTINFO.tzname = Py_None

	if initialize_caches(ts, state) != 0 {
		return -1
	}

	return 0
}

// PyInit__zoneinfo makes the _zoneinfo module.
func PyInit__zoneinfo(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &zoneinfomodule)
}

func init() {
	zoneinfomodule = PyModuleDef{
		MName:  "_zoneinfo",
		MDoc:   "C implementation of the zoneinfo module",
		MExec:  zoneinfomodule_exec,
		MSlots: perInterpreterGILModuleSlots,
		// zoneinfo, which the exec function imports, imports _zoneinfo.
		MExecLate: true,
	}
	PyImport_AppendInittab("_zoneinfo", PyInit__zoneinfo)
}
