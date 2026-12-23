// Translates jiter's src/python.rs, the conversion of src/value.rs to Python
// objects, and from_json of pydantic-core's src/lib.rs.

package pydantic

import (
	"unsafe"

	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

// pythonParse has the options of a parse to Python objects (PythonParse).
// orochi: the crate's catch_duplicate_keys and float_mode are left out;
// pydantic-core never sets them.
type pythonParse struct {
	allowInfNan bool
	cacheMode   stringCacheMode
	partialMode partialMode
}

// interruptOf returns the function that lets cancel and the memory limit end
// the parse of a text of size bytes: it returns true with an exception set. A
// short text gets none, as the parser would not call it.
func interruptOf(ts *TS, size int) func() bool {
	if size <= jiter.InterruptEvery {
		return nil
	}
	return func() bool { return vm.X_Py_CheckVisits(ts, jiter.InterruptEvery) }
}

// errRaised is the error of a parse that ended with a Python exception set.
var errRaised = jiter.Error{Type: jiter.Interrupted}

// parse is python_parse: it returns the object of the JSON text data. An
// error of the type jiter.Interrupted says that a Python exception is set.
func (o pythonParse) parse(ts *TS, data []byte) (Value, *jiter.Error) {
	state := jsonParseStateOf(ts)
	p := pythonParser{ts: ts, state: state, items: state.items}
	state.items = nil
	p.Reset(data)
	p.AllowInfNan = o.allowInfNan
	p.Partial = jiter.PartialMode(o.partialMode)
	p.Interrupt = interruptOf(ts, len(data))
	p.cacheKeys = o.cacheMode != cacheStringsNone
	p.cacheValues = o.cacheMode == cacheStringsAll

	v, err := p.parse()
	clear(p.items)
	if cap(p.items) <= 1024 {
		state.items = p.items[:0]
	}
	if err != nil {
		return vm.NULL, err
	}
	return v, nil
}

// pythonParser is PythonParser.
type pythonParser struct {
	jiter.Parser
	ts                     *TS
	state                  *jsonParseState
	cacheKeys, cacheValues bool
	// items is a stack: the items of the lists that are not closed yet.
	items []Value
}

func (p *pythonParser) parse() (Value, *jiter.Error) {
	peek, err := p.Peek()
	if err != nil {
		return vm.NULL, err
	}
	v, err := p.takeValue(peek, 0)
	if err != nil {
		return vm.NULL, err
	}
	if !p.Partial.IsActive() {
		if err := p.Finish(); err != nil {
			return vm.NULL, err
		}
	}
	return v, nil
}

func (p *pythonParser) str(s jiter.String, cache bool) (Value, *jiter.Error) {
	var v Value
	if cache {
		v = p.state.strings.cachedStr(p.ts, s.View(), s.ASCII)
	} else {
		v = newStrUTF8(p.ts, s.View(), s.ASCII)
	}
	if v.IsNULL() {
		return v, &errRaised
	}
	return v, nil
}

// takeValue is py_take_value for a value that lies in depth lists and dicts.
func (p *pythonParser) takeValue(peek jiter.Peek, depth int) (Value, *jiter.Error) {
	switch peek {
	case '"':
		s, err := p.ConsumeString()
		if err != nil {
			return vm.NULL, err
		}
		return p.str(s, p.cacheValues)
	case '{':
		return p.takeObject(depth)
	case '[':
		return p.takeArray(depth)
	case 't':
		return vm.Py_True, p.ConsumeTrue()
	case 'f':
		return vm.Py_False, p.ConsumeFalse()
	case 'n':
		return vm.Py_None, p.ConsumeNull()
	}
	n, err := p.ConsumeNumber(peek)
	if err != nil {
		return vm.NULL, err
	}
	switch n.Kind {
	case jiter.Int:
		return vm.PyLong_FromLongLong(n.Int()), nil
	case jiter.Float:
		return vm.PyFloat_FromDouble(n.Float()), nil
	}
	return vm.PyLong_FromBig(n.BigInt()), nil
}

func (p *pythonParser) allows(err *jiter.Error) bool {
	return p.Partial.IsActive() && err.AllowedIfPartial()
}

func (p *pythonParser) takeArray(depth int) (Value, *jiter.Error) {
	peek, err := p.ArrayFirst()
	if err != nil && !p.allows(err) {
		return vm.NULL, err
	}
	base := len(p.items)
	if peek != jiter.None && depth >= jiter.RecursionLimit {
		return vm.NULL, &jiter.Error{Type: jiter.RecursionLimitExceeded, Index: p.Index}
	}
	for peek != jiter.None {
		var v Value
		v, err = p.takeValue(peek, depth+1)
		if err != nil {
			break
		}
		p.items = append(p.items, v)
		peek, err = p.ArrayStep()
	}
	if err != nil && !p.allows(err) {
		return vm.NULL, err
	}
	top := p.items[base:]
	list := vm.PyList_New(len(top))
	copy(list.ObItem, top)
	clear(top)
	p.items = p.items[:base]
	return vm.ValueOf(list), nil
}

func (p *pythonParser) takeObject(depth int) (Value, *jiter.Error) {
	dict := vm.PyDict_New()
	key, ok, err := p.ObjectFirst()
	for ok && err == nil {
		var k, v Value
		if k, err = p.str(key, p.cacheKeys); err != nil {
			break
		}
		var peek jiter.Peek
		if peek, err = p.Peek(); err != nil {
			break
		}
		if depth >= jiter.RecursionLimit {
			return vm.NULL, &jiter.Error{Type: jiter.RecursionLimitExceeded, Index: p.Index}
		}
		if v, err = p.takeValue(peek, depth+1); err != nil {
			break
		}
		if vm.PyDict_SetItem(p.ts, dict, k, v) < 0 {
			return vm.NULL, &errRaised
		}
		key, ok, err = p.ObjectStep()
	}
	if err != nil && !p.allows(err) {
		return vm.NULL, err
	}
	return dict, nil
}

// jsonToPython is into_pyobject of a JsonValue: the object of a value of a
// JSON tree, or NULL with an exception set. A tree is at most 201 levels deep.
func jsonToPython(ts *TS, v *jiter.Value) Value {
	switch v.Kind() {
	case jiter.Bool:
		return vm.PyBool_FromLong(v.Bool())
	case jiter.Int:
		return vm.PyLong_FromLongLong(v.Int())
	case jiter.BigInt:
		return vm.PyLong_FromBig(v.BigInt())
	case jiter.Float:
		return vm.PyFloat_FromDouble(v.Float())
	case jiter.Str:
		return jsonStr(ts, v, cacheStringsNone)
	case jiter.Array:
		if vm.X_Py_CheckVisit(ts) {
			return vm.NULL
		}
		items := v.Array()
		list := vm.PyList_New(len(items))
		for i := range items {
			item := jsonToPython(ts, &items[i])
			if item.IsNULL() {
				return item
			}
			list.ObItem[i] = item
		}
		return vm.ValueOf(list)
	case jiter.Object:
		if vm.X_Py_CheckVisit(ts) {
			return vm.NULL
		}
		dict := vm.PyDict_New()
		members := v.Object()
		for i := range members {
			m := &members[i]
			value := jsonToPython(ts, &m.Value)
			if value.IsNULL() {
				return value
			}
			key := newStrUTF8(ts, m.Key, false)
			if key.IsNULL() || vm.PyDict_SetItem(ts, dict, key, value) < 0 {
				return vm.NULL
			}
		}
		return dict
	}
	return vm.Py_None
}

/* ----- from_json */

var fromJSONSignature = signature{
	function:    "from_json",
	positional:  []string{"data"},
	required:    1,
	keywordOnly: []string{"allow_inf_nan", "cache_strings", "allow_partial"},
}

func init() {
	registerFunction(&vm.PyMethodDef{
		MlName:  "from_json",
		MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
		MlMeth:  vm.MethFastcallKw(fromJSON),
		MlDoc:   "from_json(data, *, allow_inf_nan=True, cache_strings=..., allow_partial=...)\n--\n\n",
	})
}

func fromJSON(ts *TS, _ Value, args []Value, kwnames *vm.TupleObject) Value {
	var a [4]Value
	if !fromJSONSignature.parse(ts, args, kwnames, a[:]) {
		return vm.NULL
	}
	o := pythonParse{}
	var ok bool
	if o.allowInfNan, ok = argBool(ts, a[1], "allow_inf_nan", true); !ok {
		return vm.NULL
	}
	if !a[2].IsNULL() {
		if o.cacheMode, ok = extractStringCacheMode(ts, a[2]); !ok {
			argumentError(ts, "cache_strings")
			return vm.NULL
		}
	}
	if o.partialMode, ok = argPartialMode(ts, a[3], "allow_partial"); !ok {
		return vm.NULL
	}
	data, _, verr := jsonBytes(ts, pythonInput(a[0]))
	if verr != nil {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "Expected bytes, bytearray or str")
		return vm.NULL
	}
	v, err := o.parse(ts, data)
	if err != nil {
		if err.Type != jiter.Interrupted {
			setError(ts, vm.PyExc_ValueError, err.Description(data))
		}
		return vm.NULL
	}
	return v
}

// argPartialMode converts an argument allow_partial whose default is
// PartialMode::Off.
func argPartialMode(ts *TS, v Value, name string) (partialMode, bool) {
	if v.IsNULL() {
		return partialOff, true
	}
	mode, ok := extractPartialMode(ts, v)
	if !ok {
		return 0, argumentError(ts, name)
	}
	return mode, true
}

/* ----- the JSON text of an input */

// jsonBytes is validate_json_bytes of src/validators/json.rs: the JSON text
// that in is, in UTF-8, and how exactly in is one. The caller does not change
// the bytes: they are those of a bytes object or a str where they can.
func jsonBytes(ts *TS, in input) ([]byte, exactness, *valError) {
	if in.js != nil {
		if in.js.Kind() == jiter.Str {
			return bytesOf(in.js.Str()), exactnessStrict, nil
		}
		return nil, 0, newValError(errJsonType(), in)
	}
	strMatch := exactnessLax
	if in.kind == inputStrings {
		strMatch = exactnessStrict
	} else {
		switch {
		case vm.PyBytes_CheckExact(in.py):
			return bytesOf(vm.PyBytes_AS_STRING(in.py)), exactnessExact, nil
		case vm.PyBytes_Check(in.py):
			return bytesOf(vm.PyBytes_AS_STRING(in.py)), exactnessStrict, nil
		case vm.PyByteArray_Check(in.py):
			// A copy: Python code that runs while the text or its tree is in
			// use can change the bytearray.
			return append([]byte(nil), vm.PyByteArray_AsString(in.py)...), exactnessLax, nil
		}
	}
	if !vm.PyUnicode_Check(in.py) {
		return nil, 0, newValError(errJsonType(), in)
	}
	s, ok := strUTF8(ts, in.py)
	if !ok {
		vm.X_PyErr_Clear(ts)
		return nil, 0, newValErrorValue(errStringUnicode(), inputValue{py: in.py})
	}
	return bytesOf(s), strMatch, nil
}

// bytesOf returns the bytes of s, which must not be changed.
func bytesOf(s string) []byte { return unsafe.Slice(unsafe.StringData(s), len(s)) }

// mapJSONErr is map_json_err: the error json_invalid for the text data that in
// is. When Python raised an exception, it is that.
func mapJSONErr(in input, err *jiter.Error, data []byte) *valError {
	if err.Type == jiter.Interrupted {
		return errInternal
	}
	return newValError(errJsonInvalid(err.Description(data)), in)
}

// parseJSON parses the JSON text data, which in is, for a validator.
func parseJSON(ts *TS, in input, data []byte, partial partialMode) (*jiter.Value, *valError) {
	v, err := jiter.Parse(data, jiter.Config{AllowInfNan: true, Partial: jiter.PartialMode(partial), Interrupt: interruptOf(ts, len(data))})
	if err != nil {
		return nil, mapJSONErr(in, err, data)
	}
	return &v, nil
}
