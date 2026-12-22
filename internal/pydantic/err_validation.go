// The class ValidationError and what raises it. Translates
// src/errors/validation_exception.rs.

package pydantic

import (
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

// errorReport is what a ValidationError holds, and a SchemaError for a schema
// that has errors.
type errorReport struct {
	title     Value
	lines     []lineError // their inputs are objects, not JSON values
	inputType inputKind
	hideInput bool
}

// validationErrorObject is ValidationError. It does not change.
type validationErrorObject struct {
	vm.BaseExceptionObject
	errorReport
}

// lineErrorObject is PyLineError, a line of the list that
// from_exception_data gives to the class.
type lineErrorObject struct {
	vm.Object
	line lineError
}

func init() {
	registerClass(classPyLineError, &classSpec{
		name:   "PyLineError",
		module: "builtins",
		layout: vm.LayoutOf[lineErrorObject](0),
		doc:    "`PyLineError` are the public version of `ValLineError`, as help and used in `ValidationError`s",
	})
	registerClass(classValidationError, &classSpec{
		name:          "ValidationError",
		base:          func(*TS) *vm.TypeObject { return vm.PyExc_ValueError },
		subclass:      true,
		basicsize:     112,
		layout:        vm.ExceptionLayoutOf[validationErrorObject](),
		textSignature: `(title, line_errors, input_type="python", hide_input=False)`,
		slots: func(t *vm.TypeObject) {
			t.TpNew = newValidationErrorObject
			t.TpRepr = validationErrorStr
			t.TpStr = validationErrorStr
			t.TpMethods = []vm.PyMethodDef{
				{MlName: "from_exception_data", MlMeth: vm.MethFastcallKw(fromExceptionData),
					MlFlags: vm.METH_CLASS | vm.METH_FASTCALL | vm.METH_KEYWORDS,
					MlDoc:   "from_exception_data($cls, title, line_errors, input_type=\"python\", hide_input=False)\n--\n\n"},
				noargs("error_count", func(_ *TS, self Value) Value {
					return vm.PyLong_FromLong(int64(len(reportOf(self).lines)))
				}),
				{MlName: "errors", MlMeth: vm.MethFastcallKw(validationErrorErrors),
					MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
					MlDoc:   "errors($self, *, include_url=True, include_context=True, include_input=True)\n--\n\n"},
				{MlName: "json", MlMeth: vm.MethFastcallKw(validationErrorJSON),
					MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
					MlDoc:   "json($self, *, indent=None, include_url=True, include_context=True, include_input=True)\n--\n\n"},
				noargs("__reduce__", validationErrorReduce),
			}
			t.TpGetset = []vm.PyGetSetDef{
				getter("title", func(e *validationErrorObject) Value { return e.title }),
			}
		},
	})
}

// reportOf returns the report of a ValidationError.
func reportOf(self Value) *errorReport { return &vm.ObjectOf[validationErrorObject](self).errorReport }

/* ----- how it is made */

var (
	validationErrorNew = signature{
		function:   "ValidationError.__new__",
		positional: []string{"title", "line_errors", "input_type", "hide_input"},
		required:   2,
	}
	fromExceptionDataArgs = signature{
		function:   "ValidationError.from_exception_data",
		positional: []string{"title", "line_errors", "input_type", "hide_input"},
		required:   2,
	}
)

func newValidationErrorObject(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
	var a [4]Value
	if !validationErrorNew.parseTuple(ts, args, kwds, a[:]) {
		return vm.NULL
	}
	lines, ok := lineErrorsFromPython(ts, a[1])
	if !ok {
		argumentError(ts, "line_errors")
		return vm.NULL
	}
	inputType, hideInput, ok := reportOptions(ts, a[2], a[3])
	if !ok {
		return vm.NULL
	}
	kind, ok := inputTypeFromString(ts, inputType)
	if !ok {
		return vm.NULL
	}
	return makeValidationError(ts, t, &errorReport{title: a[0], lines: lines, inputType: kind, hideInput: hideInput})
}

// reportOptions converts the arguments input_type and hide_input.
func reportOptions(ts *TS, inputType, hideInput Value) (string, bool, bool) {
	name := "python"
	if !inputType.IsNULL() {
		var ok bool
		if name, ok = argStr(ts, inputType, "input_type"); !ok {
			return "", false, false
		}
	}
	hide, ok := argBool(ts, hideInput, "hide_input", false)
	return name, hide, ok
}

func makeValidationError(ts *TS, t *vm.TypeObject, report *errorReport) Value {
	self := newException(ts, t)
	if !self.IsNULL() {
		vm.ObjectOf[validationErrorObject](self).errorReport = *report
	}
	return self
}

// lineErrorsFromPython is Vec<PyLineError>'s extract.
func lineErrorsFromPython(ts *TS, v Value) ([]lineError, bool) {
	if vm.PyUnicode_Check(v) {
		setError(ts, vm.PyExc_TypeError, "Can't extract `str` to `Vec`")
		return nil, false
	}
	if !vm.PySequence_Check(v) {
		notInstance(ts, v, "Sequence")
		return nil, false
	}
	it := vm.PyObject_GetIter(ts, v)
	if it.IsNULL() {
		return nil, false
	}
	var lines []lineError
	for {
		item := vm.PyIter_Next(ts, it)
		if item.IsNULL() {
			return lines, vm.PyErr_Occurred(ts) == nil
		}
		if !isInstanceOf(ts, item, classPyLineError) {
			notInstance(ts, item, "PyLineError")
			return nil, false
		}
		lines = append(lines, vm.ObjectOf[lineErrorObject](item).line)
	}
}

// fromExceptionData is ValidationError.from_exception_data.
func fromExceptionData(ts *TS, cls Value, args []Value, kwnames *vm.TupleObject) Value {
	var a [4]Value
	if !fromExceptionDataArgs.parse(ts, args, kwnames, a[:]) {
		return vm.NULL
	}
	if !vm.PyList_Check(a[1]) {
		notInstance(ts, a[1], "list")
		argumentError(ts, "line_errors")
		return vm.NULL
	}
	inputType, hideInput, ok := reportOptions(ts, a[2], a[3])
	if !ok {
		return vm.NULL
	}
	// The repr of an item of a location can change the list.
	data := vm.ObjectOf[vm.ListObject](a[1])
	lines := vm.ValueOf(vm.PyList_New(0))
	for i := 0; i < len(data.ObItem); i++ {
		if vm.X_Py_CheckVisit(ts) {
			return vm.NULL
		}
		line, ok := lineErrorFromPython(ts, data.ObItem[i])
		if !ok {
			return vm.NULL
		}
		v := vm.PyType_GenericAlloc(ts, class(ts, classPyLineError), 0)
		if v.IsNULL() {
			return vm.NULL
		}
		vm.ObjectOf[lineErrorObject](v).line = line
		if vm.PyList_Append(ts, lines, v) < 0 {
			return vm.NULL
		}
	}
	kind, ok := inputTypeFromString(ts, inputType)
	if !ok {
		return vm.NULL
	}
	// cls can be a subclass with a __new__ and an __init__ of its own.
	return vm.PyObject_CallFunctionObjArgs(ts, cls, a[0], lines, inputTypeNames[kind].value(ts),
		vm.PyBool_FromLong(hideInput))
}

var (
	strInput = newInterned("input")
	strLoc   = newInterned("loc")
	strMsg   = newInterned("msg")
	strUrl   = newInterned("url")
)

// lineErrorFromPython is PyLineError's try_from: a line from its dict.
func lineErrorFromPython(ts *TS, v Value) (lineError, bool) {
	fail := func() (lineError, bool) { return lineError{}, false }
	if !vm.PyDict_Check(v) {
		notInstance(ts, v, "dict")
		return fail()
	}
	typ, ok := schemaReq(ts, v, strType)
	if !ok {
		return fail()
	}
	var line lineError
	switch {
	case vm.PyUnicode_Check(typ):
		// The crate looks at ctx before it looks at the name.
		context, ok := schemaGet(ts, v, strCtx)
		if !ok {
			return fail()
		}
		if !context.IsNULL() && !vm.PyDict_Check(context) {
			notInstance(ts, context, "dict")
			return fail()
		}
		name, ok := strUTF8(ts, typ)
		if !ok {
			return fail()
		}
		if line.typ, ok = errorTypeFromPython(ts, name, context); !ok {
			return fail()
		}
	case isInstanceOf(ts, typ, classPydanticCustomError):
		e := vm.ObjectOf[customErrorObject](typ)
		line.typ = errCustomError(e.errorType, e.messageTemplate, e.context)
	default:
		setError(ts, vm.PyExc_TypeError, "`type` should be a `str` or `PydanticCustomError`")
		return fail()
	}
	loc, ok := schemaGet(ts, v, strLoc)
	if !ok {
		return fail()
	}
	if line.loc, ok = locationFromPython(ts, loc); !ok {
		return fail()
	}
	input, ok := schemaGet(ts, v, strInput)
	line.input.py = orNone(input)
	return line, ok
}

// inputTypeNames are the names of the InputTypes in Python.
var inputTypeNames = [...]internedString{
	inputPython:  strPython,
	inputJSON:    strJson,
	inputStrings: strString,
}

// inputTypeFromString is InputType's try_from.
func inputTypeFromString(ts *TS, name string) (inputKind, bool) {
	for kind, s := range inputTypeNames {
		if s.String() == name {
			return inputKind(kind), true
		}
	}
	setError(ts, vm.PyExc_ValueError, "Invalid error mode: "+name)
	return 0, false
}

// newErrorReport returns the report for the lines of e, in the location outer
// when that is not nil. It returns nil with an exception set on failure. It
// takes the lines: e must not be used any more.
func newErrorReport(ts *TS, title Value, inputType inputKind, e *valError, outer *locItem, hideInput bool) *errorReport {
	// orochi: lines with the same JSON value as their input, such as those of
	// the missing fields of one object, share the object that is made of it.
	// The crate makes one for each, which takes the number of errors times the
	// size of the input.
	var lastJSON *jiter.Value
	var last Value
	var made map[*jiter.Value]Value
	for i := range e.lines {
		line := &e.lines[i]
		if outer != nil {
			line.withOuterLocation(*outer)
		}
		js := line.input.js
		if js == nil {
			continue
		}
		if js != lastJSON {
			if lastJSON != nil && !isJSONScalar(lastJSON) {
				if made == nil {
					made = map[*jiter.Value]Value{}
				}
				made[lastJSON] = last
			}
			v, ok := made[js]
			if !ok {
				if v = line.input.toPython(ts); v.IsNULL() {
					return nil
				}
			}
			lastJSON, last = js, v
		}
		line.input = inputValue{py: last}
	}
	return &errorReport{title: title, lines: e.lines, inputType: inputType, hideInput: hideInput}
}

// isJSONScalar reports whether v is neither an array nor an object.
func isJSONScalar(v *jiter.Value) bool { return v.Kind() != jiter.Array && v.Kind() != jiter.Object }

// raiseValError is ValidationError::from_val_error: it raises the exception
// for the error e of a validation, a ValidationError when e has lines. outer
// is an item before all locations, or nil; cause says that the exceptions of
// the user's functions become the __cause__ (validation_error_cause). It takes
// e, and returns NULL.
func raiseValError(ts *TS, title Value, inputType inputKind, e *valError, outer *locItem, hideInput, cause bool) Value {
	switch e.kind {
	case omitErr:
		raiseSchemaError(ts, "Uncaught Omit error, please check your usage of `default` validators.")
	case useDefaultErr:
		raiseSchemaError(ts, "Uncaught `PydanticUseDefault` exception: the error was raised in a field validator and no default value is available for that field.")
	case lineErrors:
		report := newErrorReport(ts, title, inputType, e, outer, hideInput)
		if report == nil {
			return vm.NULL
		}
		exc := makeValidationError(ts, class(ts, classValidationError), report)
		if exc.IsNULL() {
			return vm.NULL
		}
		if cause {
			addCause(ts, exc, report.lines)
			if vm.X_Py_CheckVisit(ts) {
				return vm.NULL
			}
		}
		// Not PyErr_SetObject: a ValidationError has no __context__, as PyO3
		// restores a finished exception in this way.
		vm.PyErr_SetRaisedException(ts, exc)
	}
	return vm.NULL
}

// addCause is maybe_add_cause: it makes a group of the exceptions in lines the
// __cause__ of exc.
func addCause(ts *TS, exc Value, lines []lineError) {
	errs := vm.ValueOf(vm.PyList_New(0))
	for i := range lines {
		line := &lines[i]
		if k := line.typ.kind; k != kindValueError && k != kindAssertionError {
			continue
		}
		userError := line.typ.data.fields[0]
		if userError.kind != ctxObject {
			continue
		}
		note := "\nPydantic: cause of loc: root"
		if len(line.loc) != 0 {
			var b strings.Builder
			line.loc.writeTo(&b)
			note = "\nPydantic: cause of loc: " + strings.TrimSpace(b.String())
		}
		r := vm.PyObject_CallMethodOneArg(ts, userError.v, strAddNote.value(ts), vm.PyUnicode_FromString(note))
		if r.IsNULL() || vm.PyList_Append(ts, errs, userError.v) < 0 {
			vm.X_PyErr_Clear(ts)
		}
	}
	if len(vm.ObjectOf[vm.ListObject](errs).ObItem) == 0 {
		return
	}
	group := vm.PyObject_CallFunctionObjArgs(ts, vm.TypeValue(vm.PyExc_BaseExceptionGroup),
		vm.PyUnicode_FromString("Pydantic User Code Exceptions"), errs)
	if group.IsNULL() {
		// An error in the call takes the place of the group, as in PyO3.
		group = vm.PyErr_GetRaisedException(ts)
	}
	vm.PyException_SetCause(exc, group)
}

// toValError is into_val_error: the lines as the error of a validator.
func (r *errorReport) toValError() *valError {
	lines := make([]lineError, len(r.lines))
	copy(lines, r.lines)
	for i := range lines {
		// An item that is added to the location must not get into the array
		// that r has too.
		lines[i].loc = lines[i].loc[:len(lines[i].loc):len(lines[i].loc)]
	}
	return newValErrorLines(lines)
}

/* ----- links to the documentation */

// errorURLs is what the crate has in URL_ENV_VAR and URL_PREFIX.
type errorURLs struct {
	knowEnv    bool
	includeURL bool
	prefix     string // "" when it is not known yet
}

var errorURLsSlot = vm.NewInterpSlot[errorURLs]()

func errorURLsOf(ts *TS) *errorURLs {
	u := errorURLsSlot.Get(ts)
	if u == nil {
		u = &errorURLs{}
		errorURLsSlot.Set(ts, u)
	}
	return u
}

// includeURLEnv is include_url_env: whether str() of an error has links. The
// environment is read once.
func includeURLEnv(ts *TS) bool {
	u := errorURLsOf(ts)
	if u.knowEnv {
		return u.includeURL
	}
	include := true
	if omit, ok := vm.Py_GetEnv(ts, "PYDANTIC_ERRORS_OMIT_URL"); ok {
		if vm.PyErr_WarnEx(ts, vm.PyExc_DeprecationWarning,
			"PYDANTIC_ERRORS_OMIT_URL is deprecated, use PYDANTIC_ERRORS_INCLUDE_URL instead", 1) < 0 {
			vm.X_PyErr_Clear(ts)
		}
		include = omit == ""
	} else if v, ok := vm.Py_GetEnv(ts, "PYDANTIC_ERRORS_INCLUDE_URL"); ok {
		include = v == "1" || strings.ToLower(v) == "true"
	}
	u.knowEnv, u.includeURL = true, include
	return include
}

// urlPrefix is get_url_prefix: what comes before the name of an error type in
// a link, or "" when there are to be no links.
func urlPrefix(ts *TS, include bool) string {
	if !include {
		return ""
	}
	u := errorURLsOf(ts)
	if u.prefix == "" {
		version := "latest"
		if v := pydanticVersion(ts); v != "" {
			// orochi: the crate panics when the version has no dot.
			if parts := strings.SplitN(v, ".", 3); len(parts) >= 2 {
				version = parts[0] + "." + parts[1]
			}
		}
		u.prefix = "https://errors.pydantic.dev/" + version + "/v/"
	}
	return u.prefix
}

// pydanticVersion is get_pydantic_version: pydantic.__version__, or "" when
// there is none.
func pydanticVersion(ts *TS) string {
	v := vm.PyImport_ImportModuleAttrString(ts, "pydantic", "__version__")
	if !v.IsNULL() {
		if s, ok := extractStr(ts, v); ok {
			return s
		}
	}
	vm.X_PyErr_Clear(ts)
	return ""
}

/* ----- the errors as text */

func validationErrorStr(ts *TS, self Value) Value {
	r := reportOf(self)
	return r.display(ts, "", r.hideInput)
}

// display is ValidationError::display. prefix replaces the first line when it
// is not "".
func (r *errorReport) display(ts *TS, prefix string, hideInput bool) Value {
	url := urlPrefix(ts, includeURLEnv(ts))
	var b strings.Builder
	if prefix != "" {
		b.WriteString(prefix)
	} else {
		// orochi: the crate panics when the title is not a str that has a
		// UTF-8 form.
		title, ok := extractStr(ts, r.title)
		if !ok {
			return vm.NULL
		}
		b.WriteString(strconv.Itoa(len(r.lines)))
		b.WriteString(" validation error")
		if len(r.lines) != 1 {
			b.WriteByte('s')
		}
		b.WriteString(" for ")
		b.WriteString(title)
	}
	b.WriteByte('\n')
	checked := 0
	for i := range r.lines {
		if vm.X_Py_CheckVisit(ts) {
			return vm.NULL
		}
		if b.Len() > 2*checked {
			if checked = b.Len(); !vm.X_PyMem_Fits(checked) {
				return vm.PyErr_NoMemory(ts)
			}
		}
		if i != 0 {
			b.WriteByte('\n')
		}
		r.lines[i].pretty(ts, &b, r.inputType, url, hideInput)
	}
	return vm.PyUnicode_FromString(b.String())
}

// pretty is PyLineError::pretty.
func (l *lineError) pretty(ts *TS, b *strings.Builder, inputType inputKind, urlPrefix string, hideInput bool) {
	if len(l.loc) != 0 {
		l.loc.writeTo(b)
		b.WriteByte('\n')
	}
	message, ok := l.typ.renderMessage(ts, inputType == inputPython)
	if !ok {
		message = "(error rendering message: " + takeErrorText(ts) + ")"
	}
	typ := l.typ.typeString()
	b.WriteString("  ")
	b.WriteString(message)
	b.WriteString(" [type=")
	b.WriteString(typ)
	// A default factory that was not called has no input.
	if !hideInput && l.typ.kind != kindDefaultFactoryNotCalled {
		b.WriteString(", input_value=")
		b.WriteString(truncateText(safeRepr(ts, l.input.py), 50))
		b.WriteString(", input_type=")
		b.WriteString(typeName(ts, l.input.py))
	}
	b.WriteByte(']')
	// The types of the user's own errors are in no documentation.
	if urlPrefix != "" && l.typ.kind != kindCustomError {
		b.WriteString("\n    For further information visit ")
		b.WriteString(urlPrefix)
		b.WriteString(typ)
	}
}

/* ----- the errors as data */

var errorsArgs = signature{
	function:    "ValidationError.errors",
	keywordOnly: []string{"include_url", "include_context", "include_input"},
}

// boolArgs converts bool arguments, which are true when they are not given.
func boolArgs(ts *TS, names []string, args []Value) (out [3]bool, ok bool) {
	for i, name := range names {
		if out[i], ok = argBool(ts, args[i], name, true); !ok {
			return out, false
		}
	}
	return out, true
}

func validationErrorErrors(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
	var a [3]Value
	if !errorsArgs.parse(ts, args, kwnames, a[:]) {
		return vm.NULL
	}
	include, ok := boolArgs(ts, errorsArgs.keywordOnly, a[:])
	if !ok {
		return vm.NULL
	}
	return reportOf(self).list(ts, include[0], include[1], include[2])
}

// list is ValidationError::errors.
func (r *errorReport) list(ts *TS, includeURL, includeContext, includeInput bool) Value {
	url := urlPrefix(ts, includeURL)
	list := vm.ValueOf(vm.PyList_New(0))
	for i := range r.lines {
		if vm.X_Py_CheckVisit(ts) {
			return vm.NULL
		}
		d := r.lines[i].asDict(ts, r.inputType, url, includeContext, includeInput)
		if d.IsNULL() || vm.PyList_Append(ts, list, d) < 0 {
			return vm.NULL
		}
	}
	return list
}

// asDict is PyLineError::as_dict.
func (l *lineError) asDict(ts *TS, inputType inputKind, urlPrefix string, includeContext, includeInput bool) Value {
	d := vm.PyDict_New()
	set := func(key internedString, v Value) bool {
		return !v.IsNULL() && vm.PyDict_SetItem(ts, d, key.value(ts), v) == 0
	}
	if !set(strType, l.typ.typeValue(ts)) || !set(strLoc, l.loc.toPython()) {
		return vm.NULL
	}
	message, ok := l.typ.renderMessage(ts, inputType == inputPython)
	if !ok || !set(strMsg, vm.PyUnicode_FromString(message)) {
		return vm.NULL
	}
	if includeInput && !set(strInput, l.input.py) {
		return vm.NULL
	}
	if includeContext {
		context := l.typ.contextDict(ts)
		if context.IsNULL() || !vm.Is(context, vm.Py_None) && !set(strCtx, context) {
			return vm.NULL
		}
	}
	if urlPrefix != "" && l.typ.kind != kindCustomError &&
		!set(strUrl, vm.PyUnicode_FromString(urlPrefix+l.typ.typeString())) {
		return vm.NULL
	}
	return d
}

func validationErrorReduce(ts *TS, self Value) Value {
	callable := vm.PyObject_GetAttr(ts, self, strFromExceptionData.value(ts))
	if callable.IsNULL() {
		return vm.NULL
	}
	r := reportOf(self)
	errors := r.list(ts, includeURLEnv(ts), true, true)
	if errors.IsNULL() {
		return vm.NULL
	}
	// A custom type cannot be found by its name when the error is unpickled,
	// so its line gets the exception.
	for i := range r.lines {
		typ := r.lines[i].typ
		if typ.kind != kindCustomError {
			continue
		}
		e := makeCustomError(ts, class(ts, classPydanticCustomError),
			typ.data.fields[0].text, typ.data.fields[1].text, typ.data.context)
		if e.IsNULL() ||
			vm.PyDict_SetItem(ts, vm.ObjectOf[vm.ListObject](errors).ObItem[i], strType.value(ts), e) < 0 {
			return vm.NULL
		}
	}
	args := vm.PyTuple_Pack(r.title, errors, inputTypeNames[r.inputType].value(ts), vm.PyBool_FromLong(r.hideInput))
	return vm.PyTuple_Pack(callable, args)
}

var strFromExceptionData = newInterned("from_exception_data")

/* ----- the errors as JSON */

var jsonArgs = signature{
	function:    "ValidationError.json",
	keywordOnly: []string{"indent", "include_url", "include_context", "include_input"},
}

func validationErrorJSON(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
	var a [4]Value
	if !jsonArgs.parse(ts, args, kwnames, a[:]) {
		return vm.NULL
	}
	indent, ok := argOptUsize(ts, a[0], "indent")
	if !ok {
		return vm.NULL
	}
	include, ok := boolArgs(ts, jsonArgs.keywordOnly[1:], a[1:])
	if !ok {
		return vm.NULL
	}
	r := reportOf(self)
	if indent > maxIndent {
		return vm.PyErr_NoMemory(ts)
	}
	run := newSerRun(ts)
	if run == nil {
		return vm.NULL
	}
	defer run.release(ts)
	w := &run.w
	w.indent = indent
	run.st.config.infNan = infNanConstants
	run.st.extra.mode = serModeJSON
	run.st.extra.serializeUnknown = true
	url := urlPrefix(ts, include[0])
	array := w.beginArray(len(r.lines))
	for i := range r.lines {
		if vm.X_Py_CheckVisit(ts) {
			return vm.NULL
		}
		array = w.beginValue(array)
		if !r.lines[i].writeJSON(ts, w, &run.st, r.inputType, url, include[1], include[2]) {
			setError(ts, vm.PyExc_ValueError, "Error serializing ValidationError to JSON: "+serErrorMessage(ts, w))
			return vm.NULL
		}
		w.endValue()
	}
	w.endArray(array)
	text, ok := w.bytes(ts)
	if !ok {
		return vm.NULL
	}
	return vm.PyUnicode_FromString(text)
}

// writeJSON is PyLineErrorSerializer: it writes the line as asDict has it, but
// also the link of a custom error. The failure is in w or an exception.
func (l *lineError) writeJSON(ts *TS, w *jsonWriter, st *serState, inputType inputKind, urlPrefix string, includeContext, includeInput bool) bool {
	object := w.beginObject(-1)
	text := func(key internedString, s string) {
		object = w.key(object, key.String())
		w.str(s)
		w.endValue()
	}
	infer := func(key internedString, v Value) bool {
		object = w.key(object, key.String())
		if !inferSerialize(ts, v, w, st) {
			return false
		}
		w.endValue()
		return true
	}
	typ := l.typ.typeString()
	text(strType, typ)
	object = w.key(object, strLoc.String())
	loc := w.beginArray(len(l.loc))
	for i := len(l.loc) - 1; i >= 0; i-- {
		loc = w.beginValue(loc)
		if item := &l.loc[i]; item.isInt {
			w.int64(item.index)
		} else {
			w.str(item.text)
		}
		w.endValue()
	}
	w.endArray(loc)
	w.endValue()
	message, ok := l.typ.renderMessage(ts, inputType == inputPython)
	if !ok {
		return false
	}
	text(strMsg, message)
	if includeInput && !infer(strInput, l.input.py) {
		return false
	}
	if includeContext {
		context := l.typ.contextDict(ts)
		if context.IsNULL() || !vm.Is(context, vm.Py_None) && !infer(strCtx, context) {
			return false
		}
	}
	if urlPrefix != "" {
		text(strUrl, urlPrefix+typ)
	}
	w.endObject(object)
	return true
}
