// Translates asyncpg/pgproto/pgproto.pyx, and codecs/context.pyx: what the
// module asyncpg.pgproto.pgproto has. asyncpg/protocol/protocol.pyx is the
// module asyncpg.protocol._protocol here.

package asyncpg

import (
	"maps"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

type pgprotoState struct {
	writeBufferClass, readBufferClass *vm.TypeObject
	bufferErrorClass                  *vm.TypeObject
	contextClass, uuidClass           *vm.TypeObject

	types     Value // the module asyncpg.pgproto.types
	bitString Value // its BitString

	uuidModule, stdUUID, safeUnknown Value

	decimal                                    Value
	ipAddress, ipInterface, ipNetwork          Value
	dateFromOrdinal                            Value
	epoch, epochUTC                            Value
	infinityDate, negativeInfinityDate         Value
	infinityDatetime, negativeInfinityDatetime Value
}

type protocolState struct {
	coreCodecs map[codecKey]*codec

	codecClass, dataCodecsClass, settingsClass *vm.TypeObject
	statementClass, protocolClass              *vm.TypeObject

	exceptions, apgTypes                           Value // modules
	abcIterable, abcSized, abcMapping, abcSequence Value

	// helpers are functions of asyncpg/protocol/protocol.py.
	helpers struct{ badArguments, badArgument Value }
}

// importer gets objects from modules, and remembers a failure.
type importer struct {
	ts     *TS
	failed bool
}

func (im *importer) module(name string) Value {
	if im.failed {
		return vm.NULL
	}
	m := vm.PyImport_ImportModule(im.ts, name)
	im.failed = m.IsNULL()
	return m
}

func (im *importer) attr(o Value, name string) Value {
	if im.failed {
		return vm.NULL
	}
	v := vm.PyObject_GetAttrString(im.ts, o, name)
	im.failed = v.IsNULL()
	return v
}

func contextSlots(t *vm.TypeObject) {
	t.TpNew = func(ts *TS, t *vm.TypeObject, _ *vm.TupleObject, _ *vm.DictObject) Value {
		return vm.PyType_GenericAlloc(ts, t, 0)
	}
	notImplemented := func(name string) vm.PyMethodDef {
		return noargs(name, func(ts *TS, _ Value) Value {
			vm.PyErr_SetNone(ts, vm.PyExc_NotImplementedError)
			return vm.NULL
		})
	}
	t.TpMethods = []vm.PyMethodDef{notImplemented("get_text_codec"), notImplemented("get_json_decoder"), notImplemented("get_json_encoder")}
}

func pgprotoExec(ts *TS, m Value) int {
	st := ensureState(ts)
	im := importer{ts: ts}
	types := im.module("asyncpg.pgproto.types")
	datetime := im.module("datetime")
	decimal := im.module("decimal")
	functools := im.module("functools")
	ipaddress := im.module("ipaddress")
	uuid := im.module("uuid")
	st.types, st.bitString = types, im.attr(types, "BitString")
	st.uuidModule, st.stdUUID = uuid, im.attr(uuid, "UUID")
	st.safeUnknown = im.attr(im.attr(uuid, "SafeUUID"), "unknown")
	st.decimal = im.attr(decimal, "Decimal")
	st.ipAddress, st.ipInterface, st.ipNetwork = im.attr(ipaddress, "ip_address"), im.attr(ipaddress, "ip_interface"), im.attr(ipaddress, "ip_network")
	st.dateFromOrdinal = im.attr(im.attr(datetime, "date"), "fromordinal")
	timedelta := im.attr(datetime, "timedelta")
	if im.failed {
		return -1
	}
	st.epoch = vm.PyDateTime_FromDateAndTime(ts, 2000, 1, 1, 0, 0, 0, 0, vm.Py_None)
	st.epochUTC = vm.PyDateTime_FromDateAndTime(ts, 2000, 1, 1, 0, 0, 0, 0, vm.CONST_UTC())
	st.infinityDatetime = vm.PyDateTime_FromDateAndTime(ts, 9999, 12, 31, 23, 59, 59, 999999, vm.Py_None)
	st.negativeInfinityDatetime = vm.PyDateTime_FromDateAndTime(ts, 1, 1, 1, 0, 0, 0, 0, vm.Py_None)
	st.infinityDate = vm.PyDate_FromDate(ts, 9999, 12, 31)
	st.negativeInfinityDate = vm.PyDate_FromDate(ts, 1, 1, 1)

	if st.writeBufferClass == nil {
		doc := vm.PyDict_New()
		if vm.PyDict_SetItemString(ts, doc, "__module__", str(pgprotoName)) < 0 {
			return -1
		}
		exc := vm.PyErr_NewException(ts, pgprotoName+".BufferError", vm.TypeValue(vm.PyExc_Exception), vm.ObjectOf[vm.DictObject](doc))
		if exc.IsNULL() {
			return -1
		}
		st.bufferErrorClass = vm.AsType(exc)
		if st.contextClass = makeClass(ts, &classSpec{module: pgprotoName, name: "CodecContext", subclass: true, layout: vm.LayoutOf[vm.Object](0), slots: contextSlots}); st.contextClass == nil {
			return -1
		}
		if st.readBufferClass = makeClass(ts, &classSpec{module: pgprotoName, name: "ReadBuffer", layout: vm.LayoutOf[readBuffer](0), slots: readBufferSlots}); st.readBufferClass == nil {
			return -1
		}
		if st.uuidClass = makeUUIDClass(ts, st.stdUUID); st.uuidClass == nil {
			return -1
		}
		if st.writeBufferClass = makeClass(ts, &classSpec{module: pgprotoName, name: "WriteBuffer", layout: vm.LayoutOf[writeBuffer](0), slots: writeBufferSlots}); st.writeBufferClass == nil {
			return -1
		}
	}
	if !setAttrs(ts, m, map[string]Value{
		"BufferError": vm.TypeValue(st.bufferErrorClass), "WriteBuffer": vm.TypeValue(st.writeBufferClass),
		"ReadBuffer": vm.TypeValue(st.readBufferClass), "CodecContext": vm.TypeValue(st.contextClass),
		"UUID": vm.TypeValue(st.uuidClass), "pg_UUID": vm.TypeValue(st.uuidClass), "std_UUID": st.stdUUID,
		"_Dec": st.decimal, "_ipaddr": st.ipAddress, "_ipiface": st.ipInterface, "_ipnet": st.ipNetwork,
		"datetime": datetime, "decimal": decimal, "functools": functools, "ipaddress": ipaddress, "uuid": uuid,
		"pgproto_types": types, "timedelta": timedelta, "utc": vm.CONST_UTC(), "date_from_ordinal": st.dateFromOrdinal,
		"pg_epoch_datetime": st.epoch, "pg_epoch_datetime_utc": st.epochUTC, "pg_epoch_date": vm.PyDate_FromDate(ts, 2000, 1, 1),
		"infinity_datetime": st.infinityDatetime, "negative_infinity_datetime": st.negativeInfinityDatetime,
		"infinity_date": st.infinityDate, "negative_infinity_date": st.negativeInfinityDate,
	}) {
		return -1
	}
	return 0
}

func protocolExec(ts *TS, m Value) int {
	st := ensureState(ts)
	im := importer{ts: ts}
	// They make the classes that the ones here need.
	im.module(pgprotoName)
	im.module(recordName)
	st.exceptions, st.apgTypes = im.module("asyncpg.exceptions"), im.module("asyncpg.types")
	abc := im.module("collections.abc")
	st.abcIterable, st.abcSized = im.attr(abc, "Iterable"), im.attr(abc, "Sized")
	st.abcMapping, st.abcSequence = im.attr(abc, "Mapping"), im.attr(abc, "Sequence")
	if im.failed {
		return -1
	}
	if st.contextClass == nil || st.recordClass == nil {
		vm.PyErr_SetString(ts, vm.PyExc_ImportError, "asyncpg.pgproto.pgproto is not the module of the interpreter")
		return -1
	}
	if st.protocolClass == nil {
		st.coreCodecs = map[codecKey]*codec{}
		for _, c := range []struct {
			place **vm.TypeObject
			spec  classSpec
		}{
			{&st.codecClass, classSpec{name: "Codec", hidden: true, layout: vm.LayoutOf[codec](0), slots: codecSlots}},
			{&st.dataCodecsClass, classSpec{name: "DataCodecConfig", subclass: true, layout: vm.LayoutOf[dataCodecs](0), slots: dataCodecsSlots}},
			{&st.settingsClass, classSpec{name: "ConnectionSettings", subclass: true, base: st.contextClass, layout: vm.LayoutOf[connectionSettings](0), slots: settingsSlots}},
			{&st.statementClass, classSpec{name: "PreparedStatementState", subclass: true, layout: vm.LayoutOf[statementState](0), slots: statementSlots}},
			{&st.protocolClass, classSpec{name: "CoreProtocol", subclass: true, layout: vm.LayoutOf[coreProtocol](0), slots: coreProtocolSlots}},
		} {
			c.spec.module = publicName
			t := makeClass(ts, &c.spec)
			if t == nil {
				return -1
			}
			*c.place = t
		}
	}
	names := vm.PyDict_New()
	oids := slices.SortedFunc(maps.Keys(builtinTypeNames), func(a, b uint32) int {
		return strings.Compare(builtinTypeNames[a], builtinTypeNames[b])
	})
	for _, oid := range oids {
		name := builtinTypeNames[oid]
		if vm.PyDict_SetItem(ts, names, vm.MakeInt(int64(oid)), str(name)) < 0 {
			return -1
		}
	}
	if !setAttrs(ts, m, map[string]Value{
		"Codec": vm.TypeValue(st.codecClass), "DataCodecConfig": vm.TypeValue(st.dataCodecsClass),
		"ConnectionSettings": vm.TypeValue(st.settingsClass), "PreparedStatementState": vm.TypeValue(st.statementClass),
		"CoreProtocol": vm.TypeValue(st.protocolClass), "BUILTIN_TYPE_OID_MAP": names,
	}) {
		return -1
	}
	return vm.PyModule_AddFunctions(ts, m, []vm.PyMethodDef{
		withArgs("_create_record", []string{"mapping", "elems"}, 2, createRecord),
		withArgs("_new_derived_codec", []string{"kind", "oid", "name", "schema", "element_codec", "element_delimiter"}, 6, newDerivedCodec),
		withArgs("_new_composite_codec", []string{"oid", "name", "schema", "format", "element_codecs", "element_type_oids", "element_names"}, 7, newCompositeCodec),
		withArgs("_new_python_codec", []string{"oid", "name", "schema", "kind", "encoder", "decoder", "core_codec", "base_codec", "format", "xformat"}, 10, newPythonCodec),
		withArgs("_copy_codec", []string{"codec", "oid", "name", "schema", "kind"}, 5, copyCodec),
		withArgs("_get_core_codec", []string{"oid", "format", "xformat"}, 3, func(ts *TS, _ Value, a []Value) Value {
			oid, ok := asUint32(ts, a[0])
			if !ok {
				return vm.NULL
			}
			format, ok := asInt32(ts, a[1])
			if !ok {
				return vm.NULL
			}
			xformat, ok := asInt32(ts, a[2])
			return codecOrNone(getCoreCodec(ts, oid, format, xformat), ok)
		}),
		withArgs("_get_extra_codec", []string{"name", "format"}, 2, func(ts *TS, _ Value, a []Value) Value {
			format, ok := asInt32(ts, a[1])
			return codecOrNone(getExtraCodec(ts, a[0], format), ok)
		}),
		withArgs("_set_helpers", []string{"bad_arguments", "bad_argument"}, 2, func(ts *TS, _ Value, a []Value) Value {
			h := &stateOf(ts).helpers
			h.badArguments, h.badArgument = a[0], a[1]
			return vm.Py_None
		}),
	})
}
