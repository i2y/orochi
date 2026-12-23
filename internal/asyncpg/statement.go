// Translates asyncpg/protocol/prepared_stmt.pyx: what runs for each query and
// each row. The rest is in Python, in asyncpg/protocol/protocol.py, with the
// class PreparedStatementState that derives from the one here.

package asyncpg

import (
	"github.com/i2y/orochi/internal/vm"
)

// statementState is the base of PreparedStatementState.
type statementState struct {
	vm.Object
	name, query       Value // str
	settings          *connectionSettings
	rowDesc           Value // list, or None
	parametersDesc    Value // list, or None
	argsNum, colsNum  int16
	argsCodecs        []*codec // nil for None
	rowsCodecs        []*codec // nil for None
	desc              *recordDescriptor
	closed, prepared  bool
	refs              int32
	recordClass       Value // a class or None, checked when a row is read
	ignoreCustomCodec bool
	haveTextArgs      bool
	haveTextCols      bool
}

func statementNew(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
	var a [5]Value
	if !tupleArgs(ts, "__cinit__", []string{"name", "query", "settings", "record_class", "ignore_custom_codec"}, 5, args, kwds, a[:]) {
		return vm.NULL
	}
	if !strOrNone(ts, a[0]) || !strOrNone(ts, a[1]) {
		return vm.NULL
	}
	if !vm.PyObject_TypeCheck(a[2], stateOf(ts).settingsClass) {
		typeError(ts, "Cannot convert %s to asyncpg.protocol.protocol.ConnectionSettings", typeName(a[2]))
		return vm.NULL
	}
	if !vm.PyType_Check(a[3]) && !vm.Is(a[3], vm.Py_None) {
		typeError(ts, "Expected type, got %s", typeName(a[3]))
		return vm.NULL
	}
	ignore := vm.PyObject_IsTrue(ts, a[4])
	if ignore < 0 {
		return vm.NULL
	}
	v := vm.PyType_GenericAlloc(ts, t, 0)
	if v.IsNULL() {
		return vm.NULL
	}
	s := vm.ObjectOf[statementState](v)
	s.name, s.query, s.settings = a[0], a[1], vm.ObjectOf[connectionSettings](a[2])
	s.rowDesc, s.parametersDesc = vm.Py_None, vm.Py_None
	s.recordClass, s.ignoreCustomCodec, s.prepared = a[3], ignore > 0, true
	return v
}

// encodeBindMessage is _encode_bind_msg. seqno is the number of args in an
// executemany(), or -1.
func (s *statementState) encodeBindMessage(ts *TS, args Value, seqno int) *writeBuffer {
	st := stateOf(ts)
	n := -1
	if vm.PyTuple_CheckExact(args) || vm.PyList_CheckExact(args) || vm.PySequence_Check(args) {
		if n = vm.PyObject_Size(ts, args); n < 0 {
			return nil
		}
	}
	if n != int(s.argsNum) || n > 32767 {
		// The errors of the original, in Python.
		vm.PyObject_Vectorcall(ts, st.helpers.badArguments, []Value{args, vm.MakeInt(int64(s.argsNum)), vm.MakeInt(int64(seqno))}, nil)
		if vm.PyErr_Occurred(ts) == nil {
			raiseError(ts, strInternalClientError, "Bind: wrong number of arguments")
		}
		return nil
	}
	if n != len(s.argsCodecs) {
		raiseError(ts, strInternalClientError, "Bind: the statement has no codecs for its arguments")
		return nil
	}
	buf := newWriteBuffer(ts)
	if s.haveTextArgs {
		buf.int16(s.argsNum)
		for _, c := range s.argsCodecs {
			buf.int16(int16(c.format))
		}
	} else {
		// All arguments are in binary format
		buf.int32(0x00010001)
	}
	buf.int16(s.argsNum)
	for i, c := range s.argsCodecs {
		arg := item(ts, args, int64(i))
		if arg.IsNULL() {
			return nil
		}
		if vm.Is(arg, vm.Py_None) {
			buf.int32(-1)
			continue
		}
		if !c.encode(ts, s.settings, buf, arg) {
			if exc, caught := catch(ts, vm.PyExc_Exception); caught {
				vm.PyObject_Vectorcall(ts, st.helpers.badArgument, []Value{exc, vm.MakeInt(int64(i)), vm.MakeInt(int64(seqno)), arg}, nil)
				if vm.PyErr_Occurred(ts) == nil {
					vm.PyErr_SetRaisedException(ts, exc)
				}
			}
			return nil
		}
	}
	if s.haveTextCols {
		buf.int16(s.colsNum)
		for _, c := range s.rowsCodecs {
			buf.int16(int16(c.format))
		}
	} else {
		// All columns are in binary format
		buf.int32(0x00010001)
	}
	return buf
}

// decodeRow is _decode_row.
func (s *statementState) decodeRow(ts *TS, data []byte) Value {
	buf := frBuffer{data}
	n, ok := buf.int16(ts)
	if !ok {
		return vm.NULL
	}
	if n != s.colsNum {
		return protocolError(ts, "the number of columns in the result row (%d) is different from what was described (%d)", int(n), int(s.colsNum))
	}
	if s.desc == nil || int(max(n, 0)) != len(s.rowsCodecs) {
		raiseError(ts, strInternalClientError, "the statement has no codecs for its columns")
		return vm.NULL
	}
	codecs := s.rowsCodecs
	class := stateOf(ts).recordClass
	if !vm.Is(s.recordClass, vm.TypeValue(class)) {
		if !vm.PyType_Check(s.recordClass) {
			typeError(ts, "RecordDescriptor.make_record(): first argument must be a type")
			return vm.NULL
		}
		if class = vm.AsType(s.recordClass); !checkRecordClass(ts, class) {
			return vm.NULL
		}
	}
	r := newRecord(ts, class, s.desc, len(codecs))
	if r == nil {
		return vm.NULL
	}
	for i, c := range codecs {
		size, ok := buf.int32(ts)
		if !ok {
			return vm.NULL
		}
		if size == -1 {
			r.items[i] = vm.Py_None
			continue
		}
		b := buf.read(ts, int(size))
		if b == nil {
			return vm.NULL
		}
		// The size of the buffer is that of the reported field length, so that
		// codecs can rely on readAll.
		value := frBuffer{b}
		v := c.decode(ts, s.settings, &value)
		if v.IsNULL() || !atEnd(ts, &value) {
			return vm.NULL
		}
		r.items[i] = v
	}
	if !atEnd(ts, &buf) {
		return vm.NULL
	}
	return vm.ValueOf(r)
}

func atEnd(ts *TS, buf *frBuffer) bool {
	if len(buf.b) != 0 {
		vm.PyErr_Format(ts, vm.PyExc_BufferError, "unexpected trailing %d bytes in buffer", len(buf.b))
		return false
	}
	return true
}

// setArgsDesc is _set_args_desc, for the body of a ParameterDescription.
func (s *statementState) setArgsDesc(ts *TS, data string) bool {
	r := messageReader{b: bytesOf(data)}
	n, ok := r.int16(ts)
	if !ok {
		return false
	}
	var oids []Value
	for i := int16(0); i < n; i++ {
		oid, ok := r.int32(ts)
		if !ok {
			return false
		}
		oids = append(oids, vm.MakeInt(int64(uint32(oid))))
	}
	s.parametersDesc = vm.PyList_FromSlice(oids)
	s.argsNum = int16(len(oids))
	return true
}

// setRowDesc is _set_row_desc, for the body of a RowDescription.
func (s *statementState) setRowDesc(ts *TS, data string) bool {
	r := messageReader{b: bytesOf(data)}
	n, ok := r.int16(ts)
	if !ok {
		return false
	}
	var rows []Value
	for i := int16(0); i < n; i++ {
		name, ok := r.zstring(ts)
		if !ok {
			return false
		}
		// The table, the number of the column, the type, its size, its
		// modifier and the format.
		b := r.read(ts, 4+2+4+2+4+2)
		if b == nil {
			return false
		}
		rows = append(rows, vm.PyTuple_Pack(vm.PyBytes_FromStringAndSize(name), vm.MakeInt(int64(uint32(int32At(b)))), vm.MakeInt(int64(int16At(b[4:]))),
			vm.MakeInt(int64(uint32(int32At(b[6:])))), vm.MakeInt(int64(int16At(b[10:]))), vm.MakeInt(int64(int32At(b[12:]))), vm.MakeInt(int64(int16At(b[16:])))))
	}
	s.rowDesc = vm.PyList_FromSlice(rows)
	s.colsNum = int16(len(rows))
	return true
}

func codecList(ts *TS, v Value) ([]*codec, bool) {
	list := []*codec{}
	ok := forEach(ts, v, func(_ int, v Value) bool {
		c, ok := asCodec(ts, v)
		if ok && c == nil {
			typeError(ts, "a Codec expected")
			return false
		}
		list = append(list, c)
		return ok
	})
	return list, ok
}

func statementSlots(t *vm.TypeObject) {
	t.TpNew = statementNew
	t.TpMethods = []vm.PyMethodDef{
		withArgs("_encode_bind_msg", []string{"args", "seqno"}, 1, func(ts *TS, self Value, a []Value) Value {
			seqno := int32(-1)
			if !a[1].IsNULL() {
				var ok bool
				if seqno, ok = asInt32(ts, a[1]); !ok {
					return vm.NULL
				}
			}
			buf := vm.ObjectOf[statementState](self).encodeBindMessage(ts, a[0], int(seqno))
			if buf == nil {
				return vm.NULL
			}
			return vm.ValueOf(buf)
		}),
		oneArg("_set_args_desc", func(ts *TS, self, arg Value) Value {
			data, ok := vm.PyBytes_AsString(ts, arg)
			if !ok || !vm.ObjectOf[statementState](self).setArgsDesc(ts, data) {
				return vm.NULL
			}
			return vm.Py_None
		}),
		oneArg("_set_row_desc", func(ts *TS, self, arg Value) Value {
			data, ok := vm.PyBytes_AsString(ts, arg)
			if !ok || !vm.ObjectOf[statementState](self).setRowDesc(ts, data) {
				return vm.NULL
			}
			return vm.Py_None
		}),
		oneArg("_set_args_codecs", func(ts *TS, self, arg Value) Value {
			s := vm.ObjectOf[statementState](self)
			list, ok := codecList(ts, arg)
			if !ok {
				return vm.NULL
			}
			// The original asks "codec.type not in {}", which is always true.
			s.argsCodecs, s.haveTextArgs = list, len(list) > 0
			return vm.Py_None
		}),
		withArgs("_set_rows_codecs", []string{"codecs", "mapping", "names"}, 3, func(ts *TS, self Value, a []Value) Value {
			s := vm.ObjectOf[statementState](self)
			list, ok := codecList(ts, a[0])
			if !ok {
				return vm.NULL
			}
			keys := vm.PySequence_Tuple(ts, a[2])
			if keys.IsNULL() {
				return vm.NULL
			}
			s.rowsCodecs, s.desc = list, newDescriptor(ts, a[1], keys)
			for _, c := range list {
				if c.format != formatBinary {
					s.haveTextCols = true
				}
			}
			return vm.Py_None
		}),
		noargs("attach", func(_ *TS, self Value) Value {
			vm.ObjectOf[statementState](self).refs++
			return vm.Py_None
		}),
		noargs("detach", func(_ *TS, self Value) Value {
			vm.ObjectOf[statementState](self).refs--
			return vm.Py_None
		}),
		noargs("mark_closed", func(_ *TS, self Value) Value {
			vm.ObjectOf[statementState](self).closed = true
			return vm.Py_None
		}),
		noargs("_mark_unprepared", func(_ *TS, self Value) Value {
			vm.ObjectOf[statementState](self).prepared = false
			return vm.Py_None
		}),
		withArgs("_encode_row", []string{"buf", "row"}, 2, encodeCopyRow),
	}
	boolean := func(name string, f func(s *statementState) bool) vm.PyGetSetDef {
		return getter(name, func(_ *TS, s *statementState) Value { return vm.PyBool_FromLong(f(s)) })
	}
	t.TpGetset = []vm.PyGetSetDef{
		getter("name", func(_ *TS, s *statementState) Value { return s.name }),
		getter("query", func(_ *TS, s *statementState) Value { return s.query }),
		boolean("closed", func(s *statementState) bool { return s.closed }),
		boolean("prepared", func(s *statementState) bool { return s.prepared }),
		getter("refs", func(_ *TS, s *statementState) Value { return vm.MakeInt(int64(s.refs)) }),
		getter("record_class", func(_ *TS, s *statementState) Value { return s.recordClass }),
		boolean("ignore_custom_codec", func(s *statementState) bool { return s.ignoreCustomCodec }),
		getter("_settings", func(_ *TS, s *statementState) Value { return vm.ValueOf(s.settings) }),
		getter("_row_desc", func(_ *TS, s *statementState) Value { return s.rowDesc }),
		getter("_parameters_desc", func(_ *TS, s *statementState) Value { return s.parametersDesc }),
		getter("_args_num", func(_ *TS, s *statementState) Value { return vm.MakeInt(int64(s.argsNum)) }),
		getter("_cols_num", func(_ *TS, s *statementState) Value { return vm.MakeInt(int64(s.colsNum)) }),
		boolean("_have_args_codecs", func(s *statementState) bool { return s.argsCodecs != nil }),
		boolean("_have_cols_desc", func(s *statementState) bool { return s.desc != nil }),
		getter("_rows_codecs", func(_ *TS, s *statementState) Value {
			if len(s.rowsCodecs) == 0 {
				return vm.Py_None
			}
			items := make([]Value, len(s.rowsCodecs))
			for i, c := range s.rowsCodecs {
				items[i] = vm.ValueOf(c)
			}
			return vm.PyTuple_FromSlice(items)
		}),
	}
}

// encodeCopyRow writes a row of a binary COPY to buf and returns the length of
// buf: the body of the loops of BaseProtocol.copy_in.
func encodeCopyRow(ts *TS, self Value, a []Value) Value {
	s := vm.ObjectOf[statementState](self)
	if !vm.Py_IS_TYPE(a[0], stateOf(ts).writeBufferClass) {
		typeError(ts, "a WriteBuffer expected")
		return vm.NULL
	}
	buf := vm.ObjectOf[writeBuffer](a[0])
	if !buf.writable(ts) {
		return vm.NULL
	}
	buf.int16(int16(len(s.rowsCodecs))) // Tuple header
	for i, c := range s.rowsCodecs {
		v := item(ts, a[1], int64(i))
		if v.IsNULL() {
			return vm.NULL
		}
		if vm.Is(v, vm.Py_None) {
			buf.int32(-1)
		} else if !c.encode(ts, s.settings, buf, v) {
			return vm.NULL
		}
	}
	return vm.MakeInt(int64(len(buf.buf)))
}
