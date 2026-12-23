// Translates asyncpg/protocol/codecs/base.pyx, codecs/pgproto.pyx, codecs/record.pyx
// and settings.pyx: the parts that run for each value. What declares the types
// of a connection is in Python, in asyncpg/protocol/protocol.py, with the
// classes DataCodecConfig and ConnectionSettings that derive from the ones here.
//
// orochi: the core codecs are a Go table, and each interpreter makes the Codec
// object of one when it is asked for. The original looks for the codec of the
// exchange format 'tuple' of the type n at the place of the type 2*n; here the
// two have different keys.

package asyncpg

import (
	"github.com/i2y/orochi/internal/vm"
)

type codecType int32

const (
	codecUndefined codecType = iota
	codecC
	codecPy
	codecArray
	codecComposite
	codecRange
	codecMultirange
)

const (
	formatAny    = -1
	formatText   = 0
	formatBinary = 1

	xformatObject = 1
	xformatTuple  = 2
)

// codec is Codec.
type codec struct {
	vm.Object
	oid                uint32
	name, schema, kind Value // str, or None
	typ                codecType
	format, xformat    int32
	encoder            encodeFunc // c_encoder
	decoder            decodeFunc // c_decoder
	base               *codec
	pyEncoder          Value // NULL for None
	pyDecoder          Value

	// arrays, ranges, multiranges
	elem  *codec
	delim uint32
	// composites
	elemOIDs   []uint32
	elemNames  Value
	elemCodecs []*codec
	desc       *recordDescriptor
}

func newCodec(ts *TS, oid uint32, typ codecType, format int32, name, schema, kind Value) *codec {
	return &codec{Object: vm.Object{ObType: stateOf(ts).codecClass}, oid: oid, typ: typ, format: format, xformat: xformatObject,
		name: name, schema: schema, kind: kind, elemNames: vm.NULL}
}

func (c *codec) copy() *codec {
	d := *c
	d.Object = vm.Object{ObType: c.ObType}
	return &d
}

func (c *codec) hasEncoder() bool {
	switch {
	case c.encoder != nil || !c.pyEncoder.IsNULL():
		return true
	case c.elem != nil:
		return c.elem.hasEncoder()
	case c.typ == codecComposite:
		for _, e := range c.elemCodecs {
			if !e.hasEncoder() {
				return false
			}
		}
		return true
	}
	return false
}

func (c *codec) hasDecoder() bool {
	switch {
	case c.decoder != nil || !c.pyDecoder.IsNULL():
		return true
	case c.elem != nil:
		return c.elem.hasDecoder()
	case c.typ == codecComposite:
		for _, e := range c.elemCodecs {
			if !e.hasDecoder() {
				return false
			}
		}
		return true
	}
	return false
}

// encode writes obj and its length to buf.
func (c *codec) encode(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value) bool {
	if c.typ == codecC {
		if c.encoder == nil {
			raiseError(ts, strInternalClientError, "no encoder for OID %d", int64(c.oid))
			return false
		}
		return c.encoder(ts, st, buf, obj)
	}
	if vm.Py_EnterRecursiveCall(ts, " while encoding a value") != 0 {
		return false
	}
	defer vm.Py_LeaveRecursiveCall(ts)
	switch c.typ {
	case codecArray:
		if c.format == formatBinary {
			return arrayEncode(ts, st, buf, obj, c.elem.oid, c.elem.encode)
		}
		return textArrayEncode(ts, st, buf, obj, c.elem.encode, c.delim)
	case codecRange:
		return rangeEncode(ts, st, buf, obj, c.elem)
	case codecMultirange:
		return multirangeEncode(ts, st, buf, obj, c.elem)
	case codecComposite:
		return c.encodeComposite(ts, st, buf, obj)
	}
	return c.encodeInPython(ts, st, buf, obj)
}

func (c *codec) decode(ts *TS, st *connectionSettings, buf *frBuffer) Value {
	if c.typ == codecC {
		if c.decoder == nil {
			raiseError(ts, strInternalClientError, "no decoder for OID %d", int64(c.oid))
			return vm.NULL
		}
		return c.decoder(ts, st, buf)
	}
	if vm.Py_EnterRecursiveCall(ts, " while decoding a value") != 0 {
		return vm.NULL
	}
	defer vm.Py_LeaveRecursiveCall(ts)
	switch c.typ {
	case codecArray:
		if c.format == formatBinary {
			return arrayDecode(ts, st, buf, c.elem.decode)
		}
		return textArrayDecode(ts, st, buf, c.elem.decode, c.delim)
	case codecRange:
		return rangeDecode(ts, st, buf, c.elem)
	case codecMultirange:
		return multirangeDecode(ts, st, buf, c.elem)
	case codecComposite:
		return c.decodeComposite(ts, st, buf)
	}
	return c.decodeInPython(ts, st, buf)
}

func (c *codec) encodeInPython(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value) bool {
	data := vm.PyObject_CallOneArg(ts, orNone(c.pyEncoder), obj)
	switch {
	case data.IsNULL():
		return false
	case c.xformat == xformatObject && c.format == formatBinary:
		return byteaEncode(ts, st, buf, data)
	case c.xformat == xformatObject:
		return textEncode(ts, st, buf, data)
	case c.base != nil:
		return c.base.encode(ts, st, buf, data)
	case c.encoder != nil:
		return c.encoder(ts, st, buf, data)
	}
	raiseError(ts, strInternalClientError, "no encoder for OID %d", int64(c.oid))
	return false
}

func (c *codec) decodeInPython(ts *TS, st *connectionSettings, buf *frBuffer) Value {
	var data Value
	switch {
	case c.xformat == xformatObject && c.format == formatBinary:
		data = byteaDecode(ts, st, buf)
	case c.xformat == xformatObject:
		data = textDecode(ts, st, buf)
	case c.base != nil:
		data = c.base.decode(ts, st, buf)
	case c.decoder != nil:
		data = c.decoder(ts, st, buf)
	default:
		raiseError(ts, strInternalClientError, "no decoder for OID %d", int64(c.oid))
	}
	if data.IsNULL() {
		return vm.NULL
	}
	return vm.PyObject_CallOneArg(ts, orNone(c.pyDecoder), data)
}

/* ----- composite types */

// isInstance is isinstance(obj, abc). A tuple, a list or a Record is not a
// Mapping, and it is not asked.
func (c *codec) isMapping(ts *TS, obj Value) int {
	if vm.PyTuple_CheckExact(obj) || vm.PyList_CheckExact(obj) || vm.Py_IS_TYPE(obj, stateOf(ts).recordClass) {
		return 0
	}
	return vm.PyObject_IsInstance(ts, obj, stateOf(ts).abcMapping)
}

func (c *codec) encodeComposite(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value) bool {
	switch c.isMapping(ts, obj) {
	case -1:
		return false
	case 1:
		// Input is dict-like, form a tuple
		if obj = c.tupleOfMapping(ts, obj); obj.IsNULL() {
			return false
		}
	}
	count := vm.PyObject_Size(ts, obj)
	if count < 0 {
		return false
	}
	if count > maxInt32 {
		valueError(ts, "too many elements in composite type record")
		return false
	}
	mark := buf.lengthMark()
	buf.int32(int32(count))
	return forEach(ts, obj, func(i int, v Value) bool {
		if i >= len(c.elemOIDs) {
			vm.PyErr_SetString(ts, vm.PyExc_IndexError, "tuple index out of range")
			return false
		}
		buf.int32(int32(c.elemOIDs[i]))
		if vm.Is(v, vm.Py_None) {
			buf.int32(-1)
			return true
		}
		return c.elemCodecs[i].encode(ts, st, buf, v)
	}) && buf.setLength(ts, mark)
}

func (c *codec) tupleOfMapping(ts *TS, obj Value) Value {
	items := make([]Value, len(c.elemOIDs))
	for i := range items {
		items[i] = vm.Py_None
	}
	ok := forEach(ts, obj, func(_ int, field Value) bool {
		index := vm.PyObject_GetItem(ts, c.elemNames, field)
		if index.IsNULL() {
			exc, caught := catch(ts, vm.PyExc_KeyError)
			if caught {
				valueError(ts, "%R is not a valid element of composite type %S", field, c.name)
				raiseWithin(ts, exc, vm.Py_None)
			}
			return false
		}
		i, ok := asSsize(ts, index)
		if !ok {
			return false
		}
		v := vm.PyObject_GetItem(ts, obj, field)
		if v.IsNULL() {
			return false
		}
		if i < 0 || i >= len(items) {
			vm.PyErr_SetString(ts, vm.PyExc_IndexError, "tuple assignment index out of range")
			return false
		}
		items[i] = v
		return true
	})
	if !ok {
		return vm.NULL
	}
	return vm.PyTuple_FromSlice(items)
}

func (c *codec) decodeComposite(ts *TS, st *connectionSettings, buf *frBuffer) Value {
	n, ok := buf.int32(ts)
	if !ok {
		return vm.NULL
	}
	if count := int64(uint32(n)); count != int64(len(c.elemOIDs)) {
		raiseErrorWith(ts, strOutdatedSchemaCacheError, vm.PyUnicode_FromFormat(ts, "unexpected number of attributes of composite type: %d, expected %d", uint32(count), len(c.elemOIDs)),
			keyword{strSchema, c.schema}, keyword{strDataType, c.name})
		return vm.NULL
	}
	r := newRecord(ts, stateOf(ts).recordClass, c.desc, len(c.elemOIDs))
	if r == nil {
		return vm.NULL
	}
	for i, oid := range c.elemOIDs {
		t, ok := buf.int32(ts)
		if !ok {
			return vm.NULL
		}
		if uint32(t) != oid {
			raiseErrorWith(ts, strOutdatedSchemaCacheError, vm.PyUnicode_FromFormat(ts, "unexpected data type of composite type attribute %d: %R, expected %R", i, typeNameOf(uint32(t)), typeNameOf(oid)),
				keyword{strSchema, c.schema}, keyword{strDataType, c.name}, keyword{strPosition, vm.MakeInt(int64(i))})
			return vm.NULL
		}
		size, ok := buf.int32(ts)
		if !ok {
			return vm.NULL
		}
		v := vm.Py_None
		if size != -1 {
			b := buf.read(ts, int(size))
			if b == nil {
				return vm.NULL
			}
			if v = c.elemCodecs[i].decode(ts, st, &frBuffer{b}); v.IsNULL() {
				return vm.NULL
			}
		}
		r.items[i] = v
	}
	return vm.ValueOf(r)
}

// typeNameOf is BUILTIN_TYPE_OID_MAP.get(oid, oid).
func typeNameOf(oid uint32) Value {
	if name, ok := builtinTypeNames[oid]; ok {
		return str(name)
	}
	return vm.MakeInt(int64(oid))
}

func anonymousRecordDecode(ts *TS, st *connectionSettings, buf *frBuffer) Value {
	if vm.Py_EnterRecursiveCall(ts, " while decoding a record") != 0 {
		return vm.NULL
	}
	defer vm.Py_LeaveRecursiveCall(ts)
	n, ok := buf.int32(ts)
	if !ok {
		return vm.NULL
	}
	count := int(uint32(n))
	if !buf.holds(ts, int64(count), 8) {
		return vm.NULL
	}
	items := make([]Value, 0, count)
	for i := range count {
		t, ok := buf.int32(ts)
		if !ok || vm.X_Py_CheckVisit(ts) {
			return vm.NULL
		}
		size, ok := buf.int32(ts)
		if !ok {
			return vm.NULL
		}
		v := vm.Py_None
		if size != -1 {
			c, ok := st.data.codec(ts, uint32(t), formatAny, false)
			if !ok {
				return vm.NULL
			}
			if c == nil || !c.hasDecoder() {
				raiseError(ts, strInternalClientError, "no decoder for composite type element in position %d of type OID %d", i, int64(uint32(t)))
				return vm.NULL
			}
			b := buf.read(ts, int(size))
			if b == nil {
				return vm.NULL
			}
			if v = c.decode(ts, st, &frBuffer{b}); v.IsNULL() {
				return vm.NULL
			}
		}
		items = append(items, v)
	}
	return vm.PyTuple_FromSlice(items)
}

func anonymousRecordEncode(ts *TS, _ *connectionSettings, _ *writeBuffer, _ Value) bool {
	raiseErrorWith(ts, strUnsupportedClientFeatureError, str("input of anonymous composite types is not supported"),
		keyword{strHint, str("Consider declaring an explicit composite type and using it to cast the argument.")},
		keyword{strDetail, str("PostgreSQL does not implement anonymous composite type input.")})
	return false
}

// forEach calls f for the items of obj until it returns false.
func forEach(ts *TS, obj Value, f func(i int, v Value) bool) bool {
	if vm.PyList_CheckExact(obj) {
		list := vm.ObjectOf[vm.ListObject](obj)
		// The list can change while Python code runs.
		for i := 0; i < len(list.ObItem); i++ {
			if vm.X_Py_CheckVisit(ts) || !f(i, list.ObItem[i]) {
				return false
			}
		}
		return true
	}
	if vm.PyTuple_CheckExact(obj) {
		for i, v := range vm.ObjectOf[vm.TupleObject](obj).ObItem {
			if vm.X_Py_CheckVisit(ts) || !f(i, v) {
				return false
			}
		}
		return true
	}
	it := vm.PyObject_GetIter(ts, obj)
	if it.IsNULL() {
		return false
	}
	for i := 0; ; i++ {
		v := vm.PyIter_Next(ts, it)
		if v.IsNULL() {
			return vm.PyErr_Occurred(ts) == nil
		}
		if vm.X_Py_CheckVisit(ts) || !f(i, v) {
			return false
		}
	}
}

/* ----- the core codecs */

// codecKey is the key of a codec in the tables.
type codecKey struct {
	oid             uint32
	format, xformat int32
}

type coreCodec struct {
	encode encodeFunc
	decode decodeFunc
}

var coreCodecs = map[codecKey]coreCodec{}

func init() {
	binary := func(encode encodeFunc, decode decodeFunc, oids ...uint32) {
		for _, oid := range oids {
			coreCodecs[codecKey{oid, formatBinary, xformatObject}] = coreCodec{encode, decode}
		}
	}
	text := func(encode encodeFunc, decode decodeFunc, oids ...uint32) {
		for _, oid := range oids {
			coreCodecs[codecKey{oid, formatText, xformatObject}] = coreCodec{encode, decode}
		}
	}
	tuple := func(encode encodeFunc, decode decodeFunc, oid uint32) {
		coreCodecs[codecKey{oid, formatBinary, xformatTuple}] = coreCodec{encode, decode}
	}

	binary(bitsEncode, bitsDecode, oidBit, oidVarbit)
	binary(byteaEncode, byteaDecode, oidBytea, oidChar, oidPgMcvList)

	binary(dateEncode, dateDecode, oidDate)
	tuple(dateEncodeTuple, dateDecodeTuple, oidDate)
	binary(timeEncode, timeDecode, oidTime)
	tuple(int64TupleEncode("time"), int64TupleDecode, oidTime)
	binary(timetzEncode, timetzDecode, oidTimetz)
	tuple(timetzEncodeTuple, timetzDecodeTuple, oidTimetz)
	binary(timestampEncode, timestampDecode, oidTimestamp)
	tuple(int64TupleEncode("timestamp"), int64TupleDecode, oidTimestamp)
	binary(timestamptzEncode, timestamptzDecode, oidTimestamptz)
	tuple(int64TupleEncode("timestamp"), int64TupleDecode, oidTimestamptz)
	binary(intervalEncode, intervalDecode, oidInterval)
	tuple(intervalEncodeTuple, intervalDecodeTuple, oidInterval)
	// For obsolete abstime/reltime/tinterval, we do not bother to interpret the
	// value, and simply return and pass it as text.
	text(textEncode, textDecode, oidAbstime, oidReltime, oidTinterval)

	binary(float4Encode, float4Decode, oidFloat4)
	binary(float8Encode, float8Decode, oidFloat8)

	binary(twoPointsEncode, boxDecode, oidBox)
	binary(lineEncode, lineDecode, oidLine)
	binary(twoPointsEncode, lsegDecode, oidLseg)
	binary(pointEncode, pointDecode, oidPoint)
	binary(pathEncode, pathDecode, oidPath)
	binary(polyEncode, polyDecode, oidPolygon)
	binary(circleEncode, circleDecode, oidCircle)

	binary(textEncode, textDecode, oidJSON)
	binary(versionedTextEncode, versionedTextDecode("JSONB"), oidJSONB)
	binary(versionedTextEncode, versionedTextDecode("jsonpath"), oidJSONPath)

	binary(boolEncode, boolDecode, oidBool)
	binary(int2Encode, int2Decode, oidInt2)
	binary(int4Encode, int4Decode, oidInt4)
	binary(int8Encode, int8Decode, oidInt8)

	// Void type is returned by SELECT void_returning_function()
	binary(voidEncode, voidDecode, oidVoid)
	// Unknown type, always decoded as text
	text(textEncode, textDecode, oidUnknown)
	// OID and friends
	binary(uint4Encode, uint4Decode, oidOID, oidXid, oidCid)
	binary(uint8Encode, uint8Decode, oidXid8, oidOid8)
	// reg* types -- these are really system catalog OIDs, but allow the catalog
	// object name as an input.
	text(textEncode, textDecode, oidRegproc, oidRegprocedure, oidRegoper, oidRegoperator, oidRegclass, oidRegtype,
		oidRegconfig, oidRegdictionary, oidRegnamespace, oidRegrole, oidRefcursor, oidRegcollation, oidRegdatabase)
	// cstring type is used by Postgres' I/O functions
	binary(textEncode, textDecode, oidCstring)
	text(nil, textDecode, oidAnyenum)
	// various system pseudotypes with no I/O
	binary(nil, nil, oidAny, oidTrigger, oidEventTrigger, oidLanguageHandler, oidFdwHandler, oidTsmHandler, oidInternal,
		oidOpaque, oidAnyelement, oidAnynonarray, oidAnycompatible, oidAnycompatiblearray, oidAnycompatiblenonarray,
		oidAnycompatiblerange, oidAnycompatiblemultirange, oidAnyrange, oidAnymultirange, oidAnyarray, oidPgDdlCommand,
		oidIndexAmHandler, oidTableAmHandler)
	// ACL specification string
	text(textEncode, textDecode, oidAclitem)
	// Postgres' serialized expression tree type
	text(nil, textDecode, oidPgNodeTree)
	// pg_lsn type -- a pointer to a location in the XLOG.
	binary(int8Encode, int8Decode, oidPgLsn)
	text(textEncode, textDecode, oidSmgr, oidPgDependencies, oidPgNdistinct)
	// These two are internal to BRIN index support.
	binary(nil, byteaDecode, oidPgBrinBloomSummary, oidPgBrinMinmaxMultiSummary)

	binary(textEncode, textDecode, oidName, oidBpchar, oidVarchar, oidText, oidXML)
	text(textEncode, textDecode, oidName, oidBpchar, oidVarchar, oidText, oidXML)
	binary(tidEncode, tidDecode, oidTid)
	binary(snapshotEncode, snapshotDecode, oidTxidSnapshot, oidPgSnapshot)
	text(textEncode, textDecode, oidTsquery, oidTsvector)
	text(nil, textDecode, oidGtsvector)
	binary(uuidEncode, uuidDecode, oidUUID)
	text(numericEncodeText, numericDecodeText, oidNumeric)
	binary(numericEncodeBinary, numericDecodeBinary, oidNumeric)
	binary(cidrEncode, netDecode(true), oidCidr)
	binary(inetEncode, netDecode(false), oidInet)
	text(textEncode, textDecode, oidMacaddr, oidMacaddr8, oidMoney)

	// oid[] and text[] are registered as core codecs to make type introspection
	// query work
	binary(func(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value) bool {
		return arrayEncode(ts, st, buf, obj, oidOID, uint4Encode)
	}, func(ts *TS, st *connectionSettings, buf *frBuffer) Value {
		return arrayDecode(ts, st, buf, uint4Decode)
	}, oidArrayOID)
	binary(func(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value) bool {
		return arrayEncode(ts, st, buf, obj, oidText, textEncode)
	}, func(ts *TS, st *connectionSettings, buf *frBuffer) Value {
		return arrayDecode(ts, st, buf, textDecode)
	}, oidArrayText)

	binary(anonymousRecordEncode, anonymousRecordDecode, oidRecord)
}

// getCoreCodec is get_core_codec. It returns nil when there is none.
func getCoreCodec(ts *TS, oid uint32, format, xformat int32) *codec {
	st := stateOf(ts)
	key := codecKey{oid, format, xformat}
	if c := st.coreCodecs[key]; c != nil {
		return c
	}
	core, ok := coreCodecs[key]
	if !ok {
		return nil
	}
	kind := strScalar
	if oid == oidArrayOID || oid == oidArrayText {
		kind = strArray
	}
	c := newCodec(ts, oid, codecC, format, str(builtinTypeNames[oid]), strPgCatalog.value(ts), kind.value(ts))
	c.xformat, c.encoder, c.decoder = xformat, core.encode, core.decode
	st.coreCodecs[key] = c
	return c
}

// getExtraCodec is get_extra_codec: the codec of a contrib type.
func getExtraCodec(ts *TS, name Value, format int32) *codec {
	if format != formatBinary || !vm.PyUnicode_Check(name) || !vm.PyUnicode_EqualToUTF8(name, "pg_contrib.hstore") {
		return nil
	}
	c := newCodec(ts, 0, codecC, format, name, vm.Py_None, strScalar.value(ts))
	c.encoder, c.decoder = hstoreEncode, hstoreDecode
	return c
}

/* ----- DataCodecConfig */

// dataCodecs is the base of DataCodecConfig. The keys of the two dicts are
// tuples of an OID and a format.
type dataCodecs struct {
	vm.Object
	derived Value // dict: _derived_type_codecs
	custom  Value // dict: _custom_type_codecs
}

func lookupCodec(ts *TS, dict Value, oid uint32, format int32) (*codec, bool) {
	if !vm.PyDict_CheckExact(dict) || vm.PyDict_GET_SIZE(vm.ObjectOf[vm.DictObject](dict)) == 0 {
		return nil, true
	}
	var v Value
	switch vm.PyDict_GetItemRef(ts, dict, vm.PyTuple_Pack(vm.MakeInt(int64(oid)), vm.MakeInt(int64(format))), &v) {
	case -1:
		return nil, false
	case 0:
		return nil, true
	}
	return asCodec(ts, v)
}

// asCodec returns v, a Codec or None.
func asCodec(ts *TS, v Value) (*codec, bool) {
	if vm.Is(v, vm.Py_None) {
		return nil, true
	}
	if !vm.Py_IS_TYPE(v, stateOf(ts).codecClass) {
		typeError(ts, "Cannot convert %s to asyncpg.protocol.protocol.Codec", typeName(v))
		return nil, false
	}
	return vm.ObjectOf[codec](v), true
}

// codec is get_codec: nil when there is none. ok is false when an exception is
// set.
func (d *dataCodecs) codec(ts *TS, oid uint32, format int32, ignoreCustom bool) (c *codec, ok bool) {
	if format == formatAny {
		if c, ok = d.codec(ts, oid, formatBinary, ignoreCustom); c != nil || !ok {
			return c, ok
		}
		return d.codec(ts, oid, formatText, ignoreCustom)
	}
	if !ignoreCustom {
		if c, ok = lookupCodec(ts, d.custom, oid, formatBinary); !ok {
			return nil, false
		}
		if c == nil {
			if c, ok = lookupCodec(ts, d.custom, oid, formatText); !ok {
				return nil, false
			}
		}
		if c != nil {
			if c.format != format {
				// The codec for this OID has been overridden by
				// set_{builtin}_type_codec with a different format. We must
				// respect that and not return a core codec.
				return nil, true
			}
			return c, true
		}
	}
	if c = getCoreCodec(ts, oid, format, xformatObject); c != nil {
		return c, true
	}
	return lookupCodec(ts, d.derived, oid, format)
}

func dataCodecsSlots(t *vm.TypeObject) {
	t.TpNew = func(ts *TS, t *vm.TypeObject, _ *vm.TupleObject, _ *vm.DictObject) Value {
		v := vm.PyType_GenericAlloc(ts, t, 0)
		if !v.IsNULL() {
			d := vm.ObjectOf[dataCodecs](v)
			d.derived, d.custom = vm.PyDict_New(), vm.PyDict_New()
		}
		return v
	}
	t.TpMethods = []vm.PyMethodDef{
		withArgs("get_codec", []string{"oid", "format", "ignore_custom_codec"}, 2, func(ts *TS, self Value, a []Value) Value {
			return getCodec(ts, vm.ObjectOf[dataCodecs](self), a)
		}),
	}
	t.TpGetset = []vm.PyGetSetDef{
		getter("_derived_type_codecs", func(_ *TS, d *dataCodecs) Value { return d.derived }),
		getter("_custom_type_codecs", func(_ *TS, d *dataCodecs) Value { return d.custom }),
	}
}

// getCodec is get_codec for Python code, with the arguments a.
func getCodec(ts *TS, d *dataCodecs, a []Value) Value {
	oid, ok := asUint32(ts, a[0])
	if !ok {
		return vm.NULL
	}
	format := int32(formatAny)
	if !a[1].IsNULL() {
		if format, ok = asInt32(ts, a[1]); !ok {
			return vm.NULL
		}
	}
	ignore := false
	if !a[2].IsNULL() {
		switch vm.PyObject_IsTrue(ts, a[2]) {
		case -1:
			return vm.NULL
		case 1:
			ignore = true
		}
	}
	c, ok := d.codec(ts, oid, format, ignore)
	return codecOrNone(c, ok)
}

func codecOrNone(c *codec, ok bool) Value {
	switch {
	case !ok:
		return vm.NULL
	case c == nil:
		return vm.Py_None
	}
	return vm.ValueOf(c)
}

/* ----- ConnectionSettings */

// connectionSettings is the base of ConnectionSettings.
type connectionSettings struct {
	vm.Object
	encoding Value // str
	isUTF8   bool
	settings Value // dict
	codec    Value // a CodecInfo
	data     *dataCodecs
}

func settingsSlots(t *vm.TypeObject) {
	t.TpNew = func(ts *TS, t *vm.TypeObject, _ *vm.TupleObject, _ *vm.DictObject) Value {
		v := vm.PyType_GenericAlloc(ts, t, 0)
		if v.IsNULL() {
			return vm.NULL
		}
		st := vm.ObjectOf[connectionSettings](v)
		st.encoding, st.isUTF8, st.settings, st.codec = str(utf8Name), true, vm.PyDict_New(), vm.Py_None
		st.data = &dataCodecs{Object: vm.Object{ObType: stateOf(ts).dataCodecsClass}, derived: vm.PyDict_New(), custom: vm.PyDict_New()}
		return v
	}
	t.TpMethods = []vm.PyMethodDef{
		withArgs("_set_text_codec", []string{"codec", "encoding"}, 2, func(ts *TS, self Value, a []Value) Value {
			if !vm.PyUnicode_Check(a[1]) {
				typeError(ts, "Expected str, got %s", typeName(a[1]))
				return vm.NULL
			}
			st := vm.ObjectOf[connectionSettings](self)
			st.codec, st.encoding, st.isUTF8 = a[0], a[1], vm.PyUnicode_EqualToUTF8(a[1], utf8Name)
			return vm.Py_None
		}),
		noargs("get_text_codec", func(_ *TS, self Value) Value { return vm.ObjectOf[connectionSettings](self).codec }),
		withArgs("get_data_codec", []string{"oid", "format", "ignore_custom_codec"}, 1, func(ts *TS, self Value, a []Value) Value {
			return getCodec(ts, vm.ObjectOf[connectionSettings](self).data, a)
		}),
	}
	t.TpGetset = []vm.PyGetSetDef{
		getter("_encoding", func(_ *TS, st *connectionSettings) Value { return st.encoding }),
		getter("_settings", func(_ *TS, st *connectionSettings) Value { return st.settings }),
		{Name: "_data_codecs", Get: func(_ *TS, self Value, _ any) Value {
			return vm.ValueOf(vm.ObjectOf[connectionSettings](self).data)
		}, Set: func(ts *TS, self, v Value, _ any) int {
			if v.IsNULL() || !vm.PyObject_TypeCheck(v, stateOf(ts).dataCodecsClass) {
				typeError(ts, "a DataCodecConfig expected")
				return -1
			}
			vm.ObjectOf[connectionSettings](self).data = vm.ObjectOf[dataCodecs](v)
			return 0
		}},
	}
}

/* ----- the class Codec */

func codecSlots(t *vm.TypeObject) {
	t.TpRepr = func(ts *TS, self Value) Value {
		c := vm.ObjectOf[codec](self)
		elem := str("NA")
		if c.elem != nil {
			elem = vm.MakeInt(int64(c.elem.oid))
		}
		core := 0
		if getCoreCodec(ts, c.oid, formatBinary, xformatObject) != nil || getCoreCodec(ts, c.oid, formatText, xformatObject) != nil {
			core = 1
		}
		return vm.PyUnicode_FromFormat(ts, "<Codec oid=%d elem_oid=%S core=%d>", int64(c.oid), elem, core)
	}
	boolean := func(name string, f func(c *codec) bool) vm.PyMethodDef {
		return noargs(name, func(_ *TS, self Value) Value { return vm.PyBool_FromLong(f(vm.ObjectOf[codec](self))) })
	}
	t.TpMethods = []vm.PyMethodDef{
		boolean("has_encoder", (*codec).hasEncoder),
		boolean("has_decoder", (*codec).hasDecoder),
		boolean("is_binary", func(c *codec) bool { return c.format == formatBinary }),
	}
	t.TpGetset = []vm.PyGetSetDef{
		getter("oid", func(_ *TS, c *codec) Value { return vm.MakeInt(int64(c.oid)) }),
		getter("name", func(_ *TS, c *codec) Value { return c.name }),
		getter("schema", func(_ *TS, c *codec) Value { return c.schema }),
		getter("kind", func(_ *TS, c *codec) Value { return c.kind }),
		getter("format", func(_ *TS, c *codec) Value { return vm.MakeInt(int64(c.format)) }),
	}
}

// strOrNone says whether v is a str or None: the type of a cdef argument.
func strOrNone(ts *TS, v Value) bool {
	if vm.PyUnicode_CheckExact(v) || vm.Is(v, vm.Py_None) {
		return true
	}
	typeError(ts, "Expected str, got %s", typeName(v))
	return false
}

// newDerivedCodec makes the codec of an array, a range or a multirange type:
// (kind, oid, name, schema, element_codec, element_delimiter).
func newDerivedCodec(ts *TS, _ Value, a []Value) Value {
	oid, ok := asUint32(ts, a[1])
	if !ok || !strOrNone(ts, a[2]) || !strOrNone(ts, a[3]) {
		return vm.NULL
	}
	elem, ok := asCodec(ts, a[4])
	if !ok {
		return vm.NULL
	}
	if elem == nil {
		typeError(ts, "a Codec expected")
		return vm.NULL
	}
	var typ codecType
	switch textOf(a[0]) {
	case "array":
		typ = codecArray
	case "range":
		typ = codecRange
	case "multirange":
		typ = codecMultirange
	default:
		valueError(ts, "unknown kind of codec")
		return vm.NULL
	}
	if typ != codecArray && elem.format != formatBinary {
		raiseError(ts, strUnsupportedClientFeatureError, `cannot decode type "%S"."%S": text encoding of range types is not supported`, a[3], a[2])
		return vm.NULL
	}
	c := newCodec(ts, oid, typ, elem.format, a[2], a[3], a[0])
	c.elem = elem
	if typ == codecArray {
		if vm.PyUnicode_Check(a[5]) {
			if text := vm.PyUnicode_AsUCS4Copy(ts, a[5]); len(text) >= 1 && text[0] != 0 {
				c.delim = text[0]
				return vm.ValueOf(c)
			}
		}
		typeError(ts, "a delimiter expected")
		return vm.NULL
	}
	return vm.ValueOf(c)
}

// newCompositeCodec is new_composite_codec: (oid, name, schema, format,
// element_codecs, element_type_oids, element_names).
func newCompositeCodec(ts *TS, _ Value, a []Value) Value {
	oid, ok := asUint32(ts, a[0])
	if !ok || !strOrNone(ts, a[1]) || !strOrNone(ts, a[2]) {
		return vm.NULL
	}
	format, ok := asInt32(ts, a[3])
	if !ok {
		return vm.NULL
	}
	if format != formatBinary {
		raiseError(ts, strUnsupportedClientFeatureError, `cannot decode type "%S"."%S": text encoding of composite types is not supported`, a[2], a[1])
		return vm.NULL
	}
	c := newCodec(ts, oid, codecComposite, format, a[1], a[2], strComposite.value(ts))
	if !forEach(ts, a[4], func(_ int, v Value) bool {
		e, ok := asCodec(ts, v)
		if ok && e == nil {
			typeError(ts, "a Codec expected")
			return false
		}
		c.elemCodecs = append(c.elemCodecs, e)
		return ok
	}) || !forEach(ts, a[5], func(_ int, v Value) bool {
		n, ok := asUint32(ts, v)
		c.elemOIDs = append(c.elemOIDs, n)
		return ok
	}) {
		return vm.NULL
	}
	if len(c.elemCodecs) != len(c.elemOIDs) {
		valueError(ts, "the numbers of codecs and of types differ")
		return vm.NULL
	}
	keys := vm.PySequence_Tuple(ts, a[6])
	if keys.IsNULL() {
		return vm.NULL
	}
	c.elemNames, c.desc = a[6], newDescriptor(ts, a[6], keys)
	return vm.ValueOf(c)
}

// newPythonCodec is new_python_codec: (oid, name, schema, kind, encoder,
// decoder, core_codec, base_codec, format, xformat).
func newPythonCodec(ts *TS, _ Value, a []Value) Value {
	oid, ok := asUint32(ts, a[0])
	if !ok || !strOrNone(ts, a[1]) || !strOrNone(ts, a[2]) || !strOrNone(ts, a[3]) {
		return vm.NULL
	}
	core, ok := asCodec(ts, a[6])
	if !ok {
		return vm.NULL
	}
	base, ok := asCodec(ts, a[7])
	if !ok {
		return vm.NULL
	}
	format, ok := asInt32(ts, a[8])
	if !ok {
		return vm.NULL
	}
	xformat, ok := asInt32(ts, a[9])
	if !ok {
		return vm.NULL
	}
	c := newCodec(ts, oid, codecPy, format, a[1], a[2], a[3])
	c.xformat, c.base = xformat, base
	if !vm.Is(a[4], vm.Py_None) {
		c.pyEncoder = a[4]
	}
	if !vm.Is(a[5], vm.Py_None) {
		c.pyDecoder = a[5]
	}
	if core != nil {
		c.encoder, c.decoder = core.encoder, core.decoder
	}
	return vm.ValueOf(c)
}

// copyCodec is codec.copy() with another identity: (codec, oid, name, schema,
// kind).
func copyCodec(ts *TS, _ Value, a []Value) Value {
	c, ok := asCodec(ts, a[0])
	if !ok {
		return vm.NULL
	}
	if c == nil {
		typeError(ts, "a Codec expected")
		return vm.NULL
	}
	oid, ok := asUint32(ts, a[1])
	if !ok || !strOrNone(ts, a[2]) || !strOrNone(ts, a[3]) || !strOrNone(ts, a[4]) {
		return vm.NULL
	}
	c = c.copy()
	c.oid, c.name, c.schema, c.kind = oid, a[2], a[3], a[4]
	return vm.ValueOf(c)
}
