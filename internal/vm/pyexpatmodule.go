// Translates Modules/pyexpat.c of CPython 3.15.3 with
// Modules/clinic/pyexpat.c.h: the built-in module pyexpat (ParserCreate,
// ErrorString, the xmlparser type with its methods, handler attributes and
// attribute getters, pyexpat.errors, pyexpat.model, the constants,
// EXPAT_VERSION and version_info, expat_CAPI and xml.parsers.expat.ExpatError),
// over internal/expat, a Go translation of the expat 2.11.0 that CPython
// vendors.
//
// orochi: how this differs from CPython:
//   - XML_Parser is *expat.Parser of internal/expat. XML_Char is a byte
//     (UTF-8) in both. A const XML_Char * of C is an expat xmlString, a
//     []byte without a NUL terminator: conv_string_to_unicode decodes the
//     slice, and where C passes NULL pyexpat passes nil.
//   - The xmlparser object is a static type (registerStaticType), shared by
//     all interpreters, with CPython's name, slots, flags and docstring; see
//     zlibmodule.go's header for what static types mean here. Its handler
//     attributes, which init_handler_descrs adds to the type's dict in C, are
//     entries of its TpGetset whose closure is the handler number.
//   - The module state (the type, ExpatError and the interned "read") is
//     one per interpreter, made when first needed, as zlibmodule.go does.
//   - The expat callbacks have no thread state argument, as in C: they run
//     on the thread that has the GIL (pyexpatTS), which is the one that
//     parses, or one that sets a handler attribute or buffer_text and
//     flushes the character buffer while another one is in a handler.
//   - XML_ParserFree, xmlparse_dealloc, xmlparse_clear and the GC
//     traversal are left out: Go's collector frees the parser, its
//     handlers and expat's state. A subparser keeps its parent alive
//     through its parent Value, as C does with the strong reference.
//   - XML_SetHashSalt16Bytes is expat.Parser.SetHashSalt with the same
//     16 bytes of _Py_HashSecret.expat.hashsalt16.
//   - The allocation of expat (PyMem_Malloc through the memory suite)
//     is Go's, which does not fail: the no-memory branches stay where
//     the translation can still reach them.
//   - A long parse without a handler runs no Python code. So the parser calls
//     expat_interrupted now and then, which raises what the bounds of the
//     Run ask for (_PyIter_CheckBounds) and ends the parse.
//   - Parse() and ParseFile() raise their RuntimeError in every function that
//     runs for the parser, also in the decoder of an unknown encoding and
//     when in_callback is 0 again after a call of a handler inside another.
//   - The buffer of buffer_text grows with the text, up to buffer_size.
//   - expat_CAPI is a *pyexpatCAPI, struct PyExpat_CAPI with the names of
//     Include/pyexpat.h, whose members are Go functions over
//     internal/expat; _elementtree uses them through the capsule as C
//     does. A handler or a callback of C (a function pointer with a
//     void *userData) is a func with userData as its first argument, as
//     internal/expat has them. ParserCreate_MM has no memory suite (Go's
//     allocation is not replaceable) and takes the separator as an
//     XMLString (nil for NULL); DefaultUnknownEncodingHandler takes the
//     thread state of the caller in place of encodingHandlerData, which
//     C leaves NULL and which finds the interpreter through the GIL.

package vm

import (
	"runtime"
	"strings"

	"github.com/i2y/orochi/internal/expat"
)

// Handler indices of enum HandlerTypes, in C's order.
const (
	xhStartElement = iota
	xhEndElement
	xhProcessingInstruction
	xhCharacterData
	xhUnparsedEntityDecl
	xhNotationDecl
	xhStartNamespaceDecl
	xhEndNamespaceDecl
	xhComment
	xhStartCdataSection
	xhEndCdataSection
	xhDefault
	xhDefaultHandlerExpand
	xhNotStandalone
	xhExternalEntityRef
	xhStartDoctypeDecl
	xhEndDoctypeDecl
	xhEntityDecl
	xhXmlDecl
	xhElementDecl
	xhAttlistDecl
	xhSkippedEntity
	xhNumHandlers
)

// pyexpatHandlerNames is handler_info[].name, in the same order.
var pyexpatHandlerNames = [xhNumHandlers]string{
	"StartElementHandler",
	"EndElementHandler",
	"ProcessingInstructionHandler",
	"CharacterDataHandler",
	"UnparsedEntityDeclHandler",
	"NotationDeclHandler",
	"StartNamespaceDeclHandler",
	"EndNamespaceDeclHandler",
	"CommentHandler",
	"StartCdataSectionHandler",
	"EndCdataSectionHandler",
	"DefaultHandler",
	"DefaultHandlerExpand",
	"NotStandaloneHandler",
	"ExternalEntityRefHandler",
	"StartDoctypeDeclHandler",
	"EndDoctypeDeclHandler",
	"EntityDeclHandler",
	"XmlDeclHandler",
	"ElementDeclHandler",
	"AttlistDeclHandler",
	"SkippedEntityHandler",
}

// pyexpatState is pyexpat_state (orochi: one per interpreter; see the
// header).
type pyexpatState struct {
	xmlParseType *TypeObject
	error        Value
	strRead      Value
}

// xmlparseobject is xmlparseobject of pyexpat.c.
type xmlparseobject struct {
	Object
	itself                 *expat.Parser
	parent                 Value
	orderedAttributes      int
	specifiedAttributes    int
	inCallback             int
	nsPrefixes             int
	buffer                 []byte // nil if not enabled; as long as the text needed so far, up to bufferSize
	bufferSize             int    // in XML_Char units
	bufferUsed             int
	reparseDeferralEnabled bool
	intern                 Value
	handlers               [xhNumHandlers]Value
	interp                 *Interpreter // orochi: see the header
}

func xmlparseobject_CAST(op Value) *xmlparseobject { return cast[xmlparseobject](op.O) }

const characterDataBufferSize = 8192
const maxChunkSize = 1 << 20
const parseFileBufSize = 2048

// pyexpat_get_state is pyexpat_get_state on the interpreter of ts: the
// state is the interpreter's, made the first time (see the header).
func pyexpat_get_state(ts *ThreadState) *pyexpatState {
	if state := pyexpatStates.Get(ts); state != nil {
		return state
	}
	state := &pyexpatState{xmlParseType: &xmlparseType}
	state.error = PyErr_NewException(ts, "xml.parsers.expat.ExpatError", NULL, nil)
	if state.error.IsNULL() {
		// orochi: C makes the state when the module is imported; here a method
		// of a static type can be the first to need it. The caller fails with
		// the exception that making the class raised, and the next one tries
		// again.
		return nil
	}
	state.strRead = PyUnicode_InternFromString(ts, "read").value()

	if prev := pyexpatStates.Get(ts); prev != nil {
		// Another thread made the state first.
		return prev
	}
	pyexpatStates.Set(ts, state)
	return state
}

// pyexpatStates holds the state of each interpreter's pyexpat module
// (orochi: see the header).
var pyexpatStates = NewInterpSlot[pyexpatState]()

// pyexpat_set_xml_error is set_xml_error: build and raise an ExpatError with the
// code, lineno and offset attributes.
func pyexpat_set_xml_error(ts *ThreadState, state *pyexpatState, code expat.XMLError, lineno, column uint64, errmsg string) {
	var arg Value
	if errmsg == "" {
		arg = PyUnicode_FromString(expat.XMLErrorString(code) + ": line " +
			itoa64(lineno) + ", column " + itoa64(column))
	} else {
		arg = PyUnicode_FromString(errmsg)
	}
	if arg.IsNULL() {
		return
	}
	res := PyObject_CallOneArg(ts, state.error, arg)
	if res.IsNULL() {
		return
	}
	ok := true
	if v := PyLong_FromLong(int64(code)); !v.IsNULL() {
		ok = PyObject_SetAttr(ts, res, _Py_ID.code.value(), v) != -1
	} else {
		ok = false
	}
	if ok {
		if v := PyLong_FromSize_t(uint(lineno)); !v.IsNULL() {
			ok = PyObject_SetAttr(ts, res, _Py_ID.lineno.value(), v) != -1
		} else {
			ok = false
		}
	}
	if ok {
		if v := PyLong_FromSize_t(uint(column)); !v.IsNULL() {
			ok = PyObject_SetAttr(ts, res, _Py_ID.offset.value(), v) != -1
		} else {
			ok = false
		}
	}
	if ok {
		PyErr_SetObject(ts, asType(state.error), res)
	}
}

func itoa64(v uint64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// pyexpatSetError is set_error: the formatted message with the parser's
// current line and column.
func pyexpatSetError(ts *ThreadState, state *pyexpatState, self *xmlparseobject, code expat.XMLError) Value {
	pyexpat_set_xml_error(ts, state, code, self.itself.GetCurrentLineNumber(), self.itself.GetCurrentColumnNumber(), "")
	return NULL
}

func pyexpatSetInvalidArg(ts *ThreadState, state *pyexpatState, self *xmlparseobject, errmsg string) Value {
	pyexpat_set_xml_error(ts, state, expat.XML_ERROR_INVALID_ARGUMENT, self.itself.GetCurrentLineNumber(), self.itself.GetCurrentColumnNumber(), errmsg)
	return NULL
}

func pyexpatHaveHandler(self *xmlparseobject, typ int) bool {
	return !self.handlers[typ].IsNULL()
}

// convStringToUnicode is conv_string_to_unicode: decode UTF-8 strictly;
// a nil xmlString is None.
func convStringToUnicode(ts *ThreadState, s expat.XMLString) Value {
	if s == nil {
		return Py_None
	}
	return PyUnicode_DecodeUTF8(ts, string(s), cstr("strict"))
}

func convStringLenToUnicode(ts *ThreadState, s []byte) Value {
	if s == nil {
		return Py_None
	}
	return PyUnicode_DecodeUTF8(ts, string(s), cstr("strict"))
}

// errorExternalEntityRefHandler always fails the external entity: the
// replacement of flag_error for ExternalEntityRef.
func errorExternalEntityRefHandler(parser *expat.Parser, context, base, systemID, publicID expat.XMLString) int {
	return 0
}

// noopCharacterDataHandler drops character data (pyexpat.c's noop).
func noopCharacterDataHandler(userData any, data []byte) {}

// pyexpatFlagError is flag_error: clear every handler so that parsing stops
// being interesting, with the external entity ref handler replaced.
func pyexpatFlagError(self *xmlparseobject) {
	pyexpatClearHandlers(self, false)
	self.itself.SetExternalEntityRefHandler(errorExternalEntityRefHandler)
}

// pyexpatHandlerLines is the __LINE__ that pyexpat.c passes to
// call_with_frame for each kind of handler, in handler_info's order: the
// line of the call itself, or, for a VOID_HANDLER, INT_HANDLER or
// RC_HANDLER, which makes the call, the line that the compiler gives
// __LINE__ in an invocation spanning several lines: its first line with
// GCC, which builds CPython on linux, and its last one with Clang, which
// builds it on macOS. The traceback of an exception of a handler shows it
// as a line of pyexpat.c.
var pyexpatHandlerLines = [xhNumHandlers][2]int{ // {GCC, Clang}
	{524, 524}, // StartElement
	{621, 623}, // EndElement
	{625, 629}, // ProcessingInstruction
	{384, 384}, // CharacterData
	{631, 641}, // UnparsedEntityDecl
	{776, 784}, // NotationDecl
	{786, 791}, // StartNamespaceDecl
	{793, 796}, // EndNamespaceDecl
	{798, 800}, // Comment
	{802, 804}, // StartCdataSection
	{806, 808}, // EndCdataSection
	{810, 812}, // Default
	{814, 816}, // DefaultHandlerExpand
	{819, 821}, // NotStandalone
	{823, 835}, // ExternalEntityRef
	{839, 845}, // StartDoctypeDecl
	{847, 847}, // EndDoctypeDecl
	{643, 658}, // EntityDecl
	{660, 668}, // XmlDecl
	{739, 739}, // ElementDecl
	{754, 765}, // AttlistDecl
	{768, 773}, // SkippedEntity
}

// pyexpatCompiler is the column of pyexpatHandlerLines of the compiler
// that builds CPython on this platform: GCC on linux, Clang elsewhere.
var pyexpatCompiler = func() int {
	if runtime.GOOS == "linux" {
		return 0
	}
	return 1
}()

// pyexpatFile is __FILE__ of pyexpat.c as CPython's build, which compiles
// the file by its path relative to the source directory, has it.
const pyexpatFile = "./Modules/pyexpat.c"

// pyexpatCallWithFrame is call_with_frame: call the handler of kind typ;
// on failure add the frame of pyexpat.c's function to the traceback and
// stop the parser. C passes the function's name and __LINE__; here they
// are the handler's name without "Handler" (DefaultHandlerExpand has no
// such suffix) and pyexpatHandlerLines.
func pyexpatCallWithFrame(ts *ThreadState, typ int, args *TupleObject, self *xmlparseobject) Value {
	res := PyObject_Call(ts, self.handlers[typ], args, nil)
	if res.IsNULL() {
		_PyTraceback_Add(ts, strings.TrimSuffix(pyexpatHandlerNames[typ], "Handler"),
			pyexpatFile, pyexpatHandlerLines[typ][pyexpatCompiler])
		self.itself.StopParser(false)
	}
	return res
}

// pyexpatStringIntern is string_intern: intern the converted string in the
// interning dictionary when there is one.
func pyexpatStringIntern(ts *ThreadState, self *xmlparseobject, s expat.XMLString) Value {
	result := convStringToUnicode(ts, s)
	if result.IsNULL() {
		return result
	}
	if self.intern.IsNULL() {
		return result
	}
	var value Value
	if PyDict_GetItemRef(ts, self.intern, result, &value) == 0 &&
		PyDict_SetItem(ts, self.intern, result, result) == 0 {
		return result
	}
	// CPython's fallback: value is the interned copy already in the
	// dictionary, or NULL on error.
	return value
}

/* ----------------------------------------------------- */
/* Callback trampolines (pyexpat.c's my_*Handler).       */

// pyexpatTS returns the thread state the parser's callbacks run on (see
// the header).
func pyexpatTS(self *xmlparseobject) *ThreadState { return gilHolder(self.interp) }

// gilHolder returns the thread state of the interpreter that has the GIL, for
// a callback without a thread state argument that runs with the GIL: C's
// _PyThreadState_GET().
func gilHolder(interp *Interpreter) *ThreadState { return interp.ceval.gil.lastHolder.Load() }

// expat_interrupted is the interrupt handler of the parsers (see the header).
// expat calls it once in 64 KiB of tokens, which count 4096 steps.
func expat_interrupted(interp *Interpreter) bool {
	ts := gilHolder(interp)
	return PyErr_Occurred(ts) != nil || _PyIter_CheckBounds(ts, 4096) != 0
}

// pyexpatCallCharacterHandler is call_character_handler.
func pyexpatCallCharacterHandler(self *xmlparseobject, data []byte) int {
	ts := pyexpatTS(self)
	if !pyexpatHaveHandler(self, xhCharacterData) {
		return -1
	}
	temp := convStringLenToUnicode(ts, data)
	if temp.IsNULL() {
		pyexpatFlagError(self)
		self.itself.SetCharacterDataHandler(noopCharacterDataHandler)
		return -1
	}
	args := PyTuple_New(1)
	args.ObItem[0] = temp
	if !pyexpatHaveHandler(self, xhCharacterData) {
		return 0
	}
	self.inCallback = 1
	rv := pyexpatCallWithFrame(ts, xhCharacterData, args, self)
	if rv.IsNULL() {
		self.inCallback = 0
		pyexpatFlagError(self)
		self.itself.SetCharacterDataHandler(noopCharacterDataHandler)
		return -1
	}
	/* Releasing the result can run arbitrary code, which must still be
	   treated as being within the callback by the handler setter. */
	self.inCallback = 0
	return 0
}

// pyexpatFlushCharacterBuffer is flush_character_buffer.
func pyexpatFlushCharacterBuffer(self *xmlparseobject) int {
	if self.buffer == nil || self.bufferUsed == 0 {
		return 0
	}
	length := self.bufferUsed
	/* The callback may change buffering or install a new handler, which
	   also flushes. Do not expose the same pending data a second time. */
	self.bufferUsed = 0
	return pyexpatCallCharacterHandler(self, self.buffer[:length])
}

// myCharacterDataHandler is my_CharacterDataHandler: buffer_text
// accumulation before reporting.
func myCharacterDataHandler(userData any, data []byte) {
	self := userData.(*xmlparseobject)
	ts := pyexpatTS(self)
	if PyErr_Occurred(ts) != nil {
		return
	}
	if self.buffer != nil && len(data) > self.bufferSize-self.bufferUsed {
		if pyexpatFlushCharacterBuffer(self) < 0 {
			return
		}
		/* The callback may replace the handler or disable buffering. */
		if !pyexpatHaveHandler(self, xhCharacterData) {
			return
		}
	}
	if self.buffer == nil || len(data) > self.bufferSize-self.bufferUsed {
		pyexpatCallCharacterHandler(self, data)
	} else {
		if n := self.bufferUsed + len(data); n > len(self.buffer) {
			// orochi: C allocates buffer_size bytes at once, which the system
			// gives it only when they are written to.
			buffer := make([]byte, min(max(2*len(self.buffer), n, 256), self.bufferSize))
			copy(buffer, self.buffer[:self.bufferUsed])
			self.buffer = buffer
		}
		copy(self.buffer[self.bufferUsed:], data)
		self.bufferUsed += len(data)
	}
}

// myStartElementHandler is my_StartElementHandler.
func myStartElementHandler(userData any, name expat.XMLString, atts []expat.XMLString) {
	self := userData.(*xmlparseobject)
	if !pyexpatHaveHandler(self, xhStartElement) {
		return
	}
	ts := pyexpatTS(self)
	if PyErr_Occurred(ts) != nil {
		return
	}
	if pyexpatFlushCharacterBuffer(self) < 0 {
		return
	}
	// max is the number of slots filled in atts[]; max/2 the number
	// of attributes.
	var max int
	if self.specifiedAttributes != 0 {
		max = self.itself.GetSpecifiedAttributeCount()
	} else {
		max = 0
		for atts[max] != nil {
			max += 2
		}
	}
	/* Intern-dictionary comparisons can change the mode mid-loop. */
	orderedAttributes := self.orderedAttributes
	var container Value
	if orderedAttributes != 0 {
		container = PyList_New(max).value()
	} else {
		container = PyDict_New()
	}
	if container.IsNULL() {
		pyexpatFlagError(self)
		return
	}
	for i := 0; i < max; i += 2 {
		n := pyexpatStringIntern(ts, self, atts[i])
		if n.IsNULL() {
			pyexpatFlagError(self)
			return
		}
		v := convStringToUnicode(ts, atts[i+1])
		if v.IsNULL() {
			pyexpatFlagError(self)
			return
		}
		if orderedAttributes != 0 {
			asList(container).ObItem[i] = n
			asList(container).ObItem[i+1] = v
		} else if PyDict_SetItem(ts, container, n, v) != 0 {
			pyexpatFlagError(self)
			return
		}
	}
	nameObj := pyexpatStringIntern(ts, self, name)
	if nameObj.IsNULL() {
		return
	}
	args := PyTuple_New(2)
	args.ObItem[0] = nameObj
	args.ObItem[1] = container
	if !pyexpatHaveHandler(self, xhStartElement) {
		return
	}
	self.inCallback = 1
	rv := pyexpatCallWithFrame(ts, xhStartElement, args, self)
	self.inCallback = 0
	if rv.IsNULL() {
		pyexpatFlagError(self)
		return
	}
}

// pyexpatBuildArgs is Py_BuildValue of the handlers' format strings: the
// tuple of items, or nil (with the exception of the conversion that
// failed set) if one of them is NULL.
func pyexpatBuildArgs(items []Value) *TupleObject {
	for _, item := range items {
		if item.IsNULL() {
			return nil
		}
	}
	args := PyTuple_New(len(items))
	copy(args.ObItem, items)
	return args
}

// pyexpatInvalidHandlerRV adds the note that tells which handler returned
// a value that cannot be converted, to the exception that is set.
func pyexpatInvalidHandlerRV(ts *ThreadState, name string) {
	exc := PyErr_GetRaisedException(ts)
	note := PyUnicode_FromString("invalid '" + name + "' event handler return value")
	if !note.IsNULL() && _PyException_AddNote(ts, exc, note) >= 0 {
		PyErr_SetRaisedException(ts, exc)
		return
	}
	PyErr_Clear(ts)
	PyErr_SetRaisedException(ts, exc)
}

// pyexpatRCHandler is RC_HANDLER of pyexpat.c: flush the character buffer,
// build the arguments, call the Python handler and, for an INT_HANDLER,
// convert its result to the C int that is returned (conv is nil for a
// VOID_HANDLER).
func pyexpatRCHandler(self *xmlparseobject, typ int, buildArgs func(ts *ThreadState) []Value, conv func(ts *ThreadState, rv Value) int) int {
	rc := 0
	if !pyexpatHaveHandler(self, typ) {
		return rc
	}
	ts := pyexpatTS(self)
	if PyErr_Occurred(ts) != nil {
		return rc
	}
	if pyexpatFlushCharacterBuffer(self) < 0 {
		return rc
	}
	args := pyexpatBuildArgs(buildArgs(ts))
	if args == nil {
		pyexpatFlagError(self)
		return rc
	}
	if !pyexpatHaveHandler(self, typ) {
		return rc
	}
	self.inCallback = 1
	rv := pyexpatCallWithFrame(ts, typ, args, self)
	if rv.IsNULL() {
		self.inCallback = 0
		pyexpatFlagError(self)
		return rc
	}
	if conv != nil {
		rc = conv(ts, rv)
	}
	/* Releasing the result can run arbitrary code, which must still be
	   treated as being within the callback by the handler setter. */
	self.inCallback = 0
	if PyErr_Occurred(ts) != nil {
		pyexpatInvalidHandlerRV(ts, strings.TrimSuffix(pyexpatHandlerNames[typ], "Handler"))
	}
	return rc
}

// pyexpatVoidHandler is VOID_HANDLER of pyexpat.c.
func pyexpatVoidHandler(self *xmlparseobject, typ int, buildArgs func(ts *ThreadState) []Value) {
	pyexpatRCHandler(self, typ, buildArgs, nil)
}

// pyexpatIntHandler is INT_HANDLER of pyexpat.c, and the RC_HANDLER of
// ExternalEntityRef: the result of the handler is converted by
// PyLong_AsLong.
func pyexpatIntHandler(self *xmlparseobject, typ int, buildArgs func(ts *ThreadState) []Value) int {
	return pyexpatRCHandler(self, typ, buildArgs, func(ts *ThreadState, rv Value) int {
		return int(PyLong_AsLong(ts, rv))
	})
}

func tuple1(v Value) []Value { return []Value{v} }

func myEndElementHandler(userData any, name expat.XMLString) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhEndElement, func(ts *ThreadState) []Value {
		return tuple1(pyexpatStringIntern(ts, self, name))
	})
}

func myProcessingInstructionHandler(userData any, target, data expat.XMLString) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhProcessingInstruction, func(ts *ThreadState) []Value {
		return []Value{pyexpatStringIntern(ts, self, target), convStringToUnicode(ts, data)}
	})
}

func myUnparsedEntityDeclHandler(userData any, entityName, base, systemID, publicID, notationName expat.XMLString) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhUnparsedEntityDecl, func(ts *ThreadState) []Value {
		return []Value{
			pyexpatStringIntern(ts, self, entityName), pyexpatStringIntern(ts, self, base),
			pyexpatStringIntern(ts, self, systemID), pyexpatStringIntern(ts, self, publicID),
			pyexpatStringIntern(ts, self, notationName),
		}
	})
}

func myEntityDeclHandler(userData any, entityName expat.XMLString, isParameterEntity int, value []byte, base, systemID, publicID, notationName expat.XMLString) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhEntityDecl, func(ts *ThreadState) []Value {
		return []Value{
			pyexpatStringIntern(ts, self, entityName),
			PyLong_FromLong(int64(isParameterEntity)),
			convStringLenToUnicode(ts, value),
			pyexpatStringIntern(ts, self, base),
			pyexpatStringIntern(ts, self, systemID),
			pyexpatStringIntern(ts, self, publicID),
			pyexpatStringIntern(ts, self, notationName),
		}
	})
}

func myXmlDeclHandler(userData any, version, encoding expat.XMLString, standalone int) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhXmlDecl, func(ts *ThreadState) []Value {
		return []Value{
			convStringToUnicode(ts, version),
			convStringToUnicode(ts, encoding),
			PyLong_FromLong(int64(standalone)),
		}
	})
}

// pyexpatConvContentModel is conv_content_model: the (type, quant, name,
// children) tuples of the content model tree.
func pyexpatConvContentModel(ts *ThreadState, model *expat.XMLContent) Value {
	if model == nil {
		return NULL
	}
	if _Py_EnterRecursiveCall(ts, " in conv_content_model") != 0 {
		return NULL
	}
	defer _Py_LeaveRecursiveCall(ts)
	children := PyTuple_New(model.Numchildren)
	for i := 0; i < model.Numchildren; i++ {
		child := pyexpatConvContentModel(ts, model.Children[i])
		if child.IsNULL() {
			return NULL
		}
		children.ObItem[i] = child
	}
	// In C the name is NULL unless the type is XML_CTYPE_NAME; the Go
	// string cannot tell, so the type decides.
	var name Value
	if model.Type == expat.XML_CTYPE_NAME {
		name = convStringToUnicode(ts, expat.XMLString(model.Name))
	} else {
		name = Py_None
	}
	args := PyTuple_New(4)
	args.ObItem[0] = PyLong_FromLong(int64(model.Type))
	args.ObItem[1] = PyLong_FromLong(int64(model.Quant))
	args.ObItem[2] = name
	args.ObItem[3] = children.value()
	return args.value()
}

// myElementDeclHandler is my_ElementDeclHandler; C frees the content
// model after the call, which Go's collector owns instead.
func myElementDeclHandler(userData any, name expat.XMLString, model *expat.XMLContent) {
	self := userData.(*xmlparseobject)
	if !pyexpatHaveHandler(self, xhElementDecl) {
		return
	}
	ts := pyexpatTS(self)
	if PyErr_Occurred(ts) != nil {
		return
	}
	if pyexpatFlushCharacterBuffer(self) < 0 {
		return
	}
	modelObj := pyexpatConvContentModel(ts, model)
	if modelObj.IsNULL() {
		pyexpatFlagError(self)
		return
	}
	nameObj := pyexpatStringIntern(ts, self, name)
	if nameObj.IsNULL() {
		pyexpatFlagError(self)
		return
	}
	args := PyTuple_New(2)
	args.ObItem[0] = nameObj
	args.ObItem[1] = modelObj
	if !pyexpatHaveHandler(self, xhElementDecl) {
		return
	}
	self.inCallback = 1
	rv := pyexpatCallWithFrame(ts, xhElementDecl, args, self)
	self.inCallback = 0
	if rv.IsNULL() {
		pyexpatFlagError(self)
		return
	}
}

func myAttlistDeclHandler(userData any, elname, attname, attType, dflt expat.XMLString, isrequired int) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhAttlistDecl, func(ts *ThreadState) []Value {
		return []Value{
			pyexpatStringIntern(ts, self, elname), pyexpatStringIntern(ts, self, attname),
			convStringToUnicode(ts, attType), convStringToUnicode(ts, dflt),
			PyLong_FromLong(int64(isrequired)),
		}
	})
}

func mySkippedEntityHandler(userData any, entityName expat.XMLString, isParameterEntity int) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhSkippedEntity, func(ts *ThreadState) []Value {
		return []Value{
			pyexpatStringIntern(ts, self, entityName), PyLong_FromLong(int64(isParameterEntity)),
		}
	})
}

func myNotationDeclHandler(userData any, notationName, base, systemID, publicID expat.XMLString) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhNotationDecl, func(ts *ThreadState) []Value {
		return []Value{
			pyexpatStringIntern(ts, self, notationName), pyexpatStringIntern(ts, self, base),
			pyexpatStringIntern(ts, self, systemID), pyexpatStringIntern(ts, self, publicID),
		}
	})
}

func myStartNamespaceDeclHandler(userData any, prefix, uri expat.XMLString) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhStartNamespaceDecl, func(ts *ThreadState) []Value {
		return []Value{pyexpatStringIntern(ts, self, prefix), pyexpatStringIntern(ts, self, uri)}
	})
}

func myEndNamespaceDeclHandler(userData any, prefix expat.XMLString) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhEndNamespaceDecl, func(ts *ThreadState) []Value {
		return tuple1(pyexpatStringIntern(ts, self, prefix))
	})
}

func myCommentHandler(userData any, data expat.XMLString) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhComment, func(ts *ThreadState) []Value {
		return tuple1(convStringToUnicode(ts, data))
	})
}

func myStartCdataSectionHandler(userData any) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhStartCdataSection, func(ts *ThreadState) []Value {
		return []Value{}
	})
}

func myEndCdataSectionHandler(userData any) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhEndCdataSection, func(ts *ThreadState) []Value {
		return []Value{}
	})
}

func myDefaultHandler(userData any, data []byte) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhDefault, func(ts *ThreadState) []Value {
		return tuple1(convStringLenToUnicode(ts, data))
	})
}

func myDefaultHandlerExpand(userData any, data []byte) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhDefaultHandlerExpand, func(ts *ThreadState) []Value {
		return tuple1(convStringLenToUnicode(ts, data))
	})
}

func myNotStandaloneHandler(userData any) int {
	self := userData.(*xmlparseobject)
	return pyexpatIntHandler(self, xhNotStandalone, func(ts *ThreadState) []Value {
		return []Value{}
	})
}

func myExternalEntityRefHandler(parser *expat.Parser, context, base, systemID, publicID expat.XMLString) int {
	// RC_HANDLER with GETUSERDATA of XML_GetUserData(parser): the
	// xmlparser object of the parser the callback is for, which is
	// the subparser's for a child parse.
	self := parser.GetUserData().(*xmlparseobject)
	return pyexpatIntHandler(self, xhExternalEntityRef, func(ts *ThreadState) []Value {
		return []Value{
			convStringToUnicode(ts, context),
			pyexpatStringIntern(ts, self, base),
			pyexpatStringIntern(ts, self, systemID),
			pyexpatStringIntern(ts, self, publicID),
		}
	})
}

func myStartDoctypeDeclHandler(userData any, doctypeName, sysid, pubid expat.XMLString, hasInternalSubset int) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhStartDoctypeDecl, func(ts *ThreadState) []Value {
		return []Value{
			pyexpatStringIntern(ts, self, doctypeName), pyexpatStringIntern(ts, self, sysid),
			pyexpatStringIntern(ts, self, pubid), PyLong_FromLong(int64(hasInternalSubset)),
		}
	})
}

func myEndDoctypeDeclHandler(userData any) {
	self := userData.(*xmlparseobject)
	pyexpatVoidHandler(self, xhEndDoctypeDecl, func(ts *ThreadState) []Value {
		return []Value{}
	})
}

// pyexpatSetExpatHandler registers or clears the expat-level handler for
// the handler number, as the CALL_XML_HANDLER_SETTER of handler_info
// does.
func pyexpatSetExpatHandler(self *xmlparseobject, handlernum int, on bool) {
	p := self.itself
	switch handlernum {
	case xhStartElement:
		if on {
			p.SetStartElementHandler(myStartElementHandler)
		} else {
			p.SetStartElementHandler(nil)
		}
	case xhEndElement:
		if on {
			p.SetEndElementHandler(myEndElementHandler)
		} else {
			p.SetEndElementHandler(nil)
		}
	case xhProcessingInstruction:
		if on {
			p.SetProcessingInstructionHandler(myProcessingInstructionHandler)
		} else {
			p.SetProcessingInstructionHandler(nil)
		}
	case xhCharacterData:
		if on {
			p.SetCharacterDataHandler(myCharacterDataHandler)
		} else {
			p.SetCharacterDataHandler(nil)
		}
	case xhUnparsedEntityDecl:
		if on {
			p.SetUnparsedEntityDeclHandler(myUnparsedEntityDeclHandler)
		} else {
			p.SetUnparsedEntityDeclHandler(nil)
		}
	case xhNotationDecl:
		if on {
			p.SetNotationDeclHandler(myNotationDeclHandler)
		} else {
			p.SetNotationDeclHandler(nil)
		}
	case xhStartNamespaceDecl:
		if on {
			p.SetStartNamespaceDeclHandler(myStartNamespaceDeclHandler)
		} else {
			p.SetStartNamespaceDeclHandler(nil)
		}
	case xhEndNamespaceDecl:
		if on {
			p.SetEndNamespaceDeclHandler(myEndNamespaceDeclHandler)
		} else {
			p.SetEndNamespaceDeclHandler(nil)
		}
	case xhComment:
		if on {
			p.SetCommentHandler(myCommentHandler)
		} else {
			p.SetCommentHandler(nil)
		}
	case xhStartCdataSection:
		if on {
			p.SetStartCdataSectionHandler(myStartCdataSectionHandler)
		} else {
			p.SetStartCdataSectionHandler(nil)
		}
	case xhEndCdataSection:
		if on {
			p.SetEndCdataSectionHandler(myEndCdataSectionHandler)
		} else {
			p.SetEndCdataSectionHandler(nil)
		}
	case xhDefault:
		if on {
			p.SetDefaultHandler(myDefaultHandler)
		} else {
			p.SetDefaultHandler(nil)
		}
	case xhDefaultHandlerExpand:
		if on {
			p.SetDefaultHandlerExpand(myDefaultHandlerExpand)
		} else {
			p.SetDefaultHandlerExpand(nil)
		}
	case xhNotStandalone:
		if on {
			p.SetNotStandaloneHandler(myNotStandaloneHandler)
		} else {
			p.SetNotStandaloneHandler(nil)
		}
	case xhExternalEntityRef:
		if on {
			p.SetExternalEntityRefHandler(myExternalEntityRefHandler)
		} else {
			p.SetExternalEntityRefHandler(nil)
		}
	case xhStartDoctypeDecl:
		if on {
			p.SetStartDoctypeDeclHandler(myStartDoctypeDeclHandler)
		} else {
			p.SetStartDoctypeDeclHandler(nil)
		}
	case xhEndDoctypeDecl:
		if on {
			p.SetEndDoctypeDeclHandler(myEndDoctypeDeclHandler)
		} else {
			p.SetEndDoctypeDeclHandler(nil)
		}
	case xhEntityDecl:
		if on {
			p.SetEntityDeclHandler(myEntityDeclHandler)
		} else {
			p.SetEntityDeclHandler(nil)
		}
	case xhXmlDecl:
		if on {
			p.SetXmlDeclHandler(myXmlDeclHandler)
		} else {
			p.SetXmlDeclHandler(nil)
		}
	case xhElementDecl:
		if on {
			p.SetElementDeclHandler(myElementDeclHandler)
		} else {
			p.SetElementDeclHandler(nil)
		}
	case xhAttlistDecl:
		if on {
			p.SetAttlistDeclHandler(myAttlistDeclHandler)
		} else {
			p.SetAttlistDeclHandler(nil)
		}
	case xhSkippedEntity:
		if on {
			p.SetSkippedEntityHandler(mySkippedEntityHandler)
		} else {
			p.SetSkippedEntityHandler(nil)
		}
	}
}

// pyexpatClearHandlers is clear_handlers: initial zeroes the slots,
// otherwise the expat handlers go too.
func pyexpatClearHandlers(self *xmlparseobject, initial bool) {
	for i := 0; i < xhNumHandlers; i++ {
		if initial {
			self.handlers[i] = NULL
		} else {
			self.handlers[i] = NULL
			if i == xhDefault || i == xhDefaultHandlerExpand {
				/* This may be called from within a callback, where the
				   default handler can't be removed: for a document that
				   is not UTF-8, Expat passes a long piece of text to it
				   in several calls and re-reads the handler before each
				   one (reportDefault() in xmlparse.c).  The no-op
				   handler is harmless otherwise. */
				if i == xhDefault {
					self.itself.SetDefaultHandler(noopCharacterDataHandler)
				} else {
					self.itself.SetDefaultHandlerExpand(noopCharacterDataHandler)
				}
			} else {
				pyexpatSetExpatHandler(self, i, false)
			}
		}
	}
}

/* ---------- xmlparser methods ---------- */

// pyexpatGetParseResult is get_parse_result.
func pyexpatGetParseResult(ts *ThreadState, state *pyexpatState, self *xmlparseobject, rv int) Value {
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	if rv == 0 {
		return pyexpatSetError(ts, state, self, self.itself.GetErrorCode())
	}
	if pyexpatFlushCharacterBuffer(self) < 0 {
		return NULL
	}
	return PyLong_FromLong(int64(rv))
}

const pyexpat_Parse__doc__ = "Parse($self, data, isfinal=False, /)\n--\n\n" +
	"Parse XML data.\n\n" +
	"'data' can be a bytes-like object or a string.  If it is a string,\n" +
	"the encoding declaration in the XML data is ignored.\n" +
	"'isfinal' should be true at end of input."

func pyexpatParse(ts *ThreadState, selfV Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &pyexpatParseParser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if unpacked == nil {
		return NULL
	}
	data := unpacked[0]
	isfinal := false
	if nargs >= 2 {
		b := PyObject_IsTrue(ts, unpacked[1])
		if b < 0 {
			return NULL
		}
		isfinal = b != 0
	}
	return pyexpatParseImpl(ts, xmlparseobject_CAST(selfV), data, isfinal)
}

func pyexpatParseImpl(ts *ThreadState, self *xmlparseobject, data Value, isfinal bool) Value {
	// avoid re-entrant calls to XML_Parse()
	if self.inCallback != 0 || self.itself.CalledFromHandler() {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"cannot call Parse() from within a handler")
		return NULL
	}
	state := pyexpat_get_state(ts)
	if state == nil {
		return NULL
	}

	var s []byte
	var view Py_buffer
	if PyUnicode_Check(data) {
		u8, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(data))
		if !ok {
			return NULL
		}
		s = stringBytes(u8)
		// Explicitly set UTF-8 encoding. Return code ignored.
		self.itself.SetEncoding(expat.XMLString("utf-8"))
	} else {
		if PyObject_GetBuffer(ts, data, &view, PyBUF_SIMPLE) < 0 {
			return NULL
		}
		s = view.Buf[:view.Len]
	}

	rc := expat.XML_STATUS_OK
	for len(s) > maxChunkSize {
		rc = self.itself.Parse(s[:maxChunkSize], false)
		if rc == expat.XML_STATUS_ERROR {
			break
		}
		if self.itself.Interrupted() {
			rc = expat.XML_STATUS_ERROR
			break
		}
		s = s[maxChunkSize:]
	}
	if rc != expat.XML_STATUS_ERROR {
		rc = self.itself.Parse(s, isfinal)
	}

	if !view.Obj.IsNULL() {
		PyBuffer_Release(ts, &view)
	}
	rvi := 1
	if rc == expat.XML_STATUS_ERROR {
		rvi = 0
	}
	return pyexpatGetParseResult(ts, state, self, rvi)
}

var pyexpatParseParser = _PyArg_Parser{
	keywords: []string{"", ""},
	fname:    "Parse",
}

// readinst is readinst of pyexpat.c: call read(buf_size) and copy the
// bytes into buf, with its type and size errors.
func pyexpatReadinst(ts *ThreadState, buf []byte, meth Value) int {
	str := PyObject_CallOneArg(ts, meth, PyLong_FromLong(int64(len(buf))))
	if str.IsNULL() {
		return -1
	}
	var ptr []byte
	switch {
	case PyBytes_Check(str):
		ptr = bytesData(str)
	case PyByteArray_Check(str):
		ptr = PyByteArray_AS_STRING(str)
	default:
		PyErr_Format(ts, PyExc_TypeError,
			"read() did not return a bytes object (type=%.400s)",
			Py_TYPE(str).TpName)
		return -1
	}
	if len(ptr) > len(buf) {
		PyErr_Format(ts, PyExc_ValueError,
			"read() returned too much data: "+
				"%i bytes requested, %zd returned",
			len(buf), len(ptr))
		return -1
	}
	copy(buf, ptr)
	return len(ptr)
}

const pyexpat_ParseFile__doc__ = "ParseFile($self, file, /)\n--\n\n" +
	"Parse XML data from a binary file-like object.\n\n" +
	"Its read() method should return bytes."

var pyexpatParseFileParser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "ParseFile",
}

func pyexpatParseFile(ts *ThreadState, selfV Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &pyexpatParseFileParser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if unpacked == nil {
		return NULL
	}
	return pyexpatParseFileImpl(ts, xmlparseobject_CAST(selfV), unpacked[0])
}

func pyexpatParseFileImpl(ts *ThreadState, self *xmlparseobject, file Value) Value {
	// avoid re-entrant calls to XML_GetBuffer() or XML_ParseBuffer()
	if self.inCallback != 0 || self.itself.CalledFromHandler() {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"cannot call ParseFile() from within a handler")
		return NULL
	}
	state := pyexpat_get_state(ts)
	if state == nil {
		return NULL
	}
	var readmethod Value
	if PyObject_GetOptionalAttr(ts, file, state.strRead, &readmethod) < 0 {
		return NULL
	}
	if readmethod.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "argument must have 'read' attribute")
		return NULL
	}
	rv := 1
	for {
		// orochi: as in RawIOBase.readall.
		if _PyIter_CheckBounds(ts, 1) != 0 {
			return NULL
		}
		buf := self.itself.GetBuffer(parseFileBufSize)
		if buf == nil {
			return pyexpatGetParseResult(ts, state, self, 0)
		}
		bytesRead := pyexpatReadinst(ts, buf[:parseFileBufSize], readmethod)
		if bytesRead < 0 {
			return NULL
		}
		st := self.itself.ParseBuffer(bytesRead, bytesRead == 0)
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		if st == expat.XML_STATUS_ERROR {
			rv = 0
		}
		if rv == 0 || bytesRead == 0 {
			break
		}
	}
	return pyexpatGetParseResult(ts, state, self, rv)
}

const pyexpat_SetBase__doc__ = "SetBase($self, base, /)\n--\n\nSet the base URL for the parser."

func pyexpatSetBase(ts *ThreadState, selfV Value, arg Value) Value {
	self := xmlparseobject_CAST(selfV)
	base, ok := pyexpatStrArg(ts, "SetBase", "argument", "str", arg)
	if !ok {
		return NULL
	}
	if self.itself.SetBase(expat.XMLString(base)) == 0 {
		return PyErr_NoMemory(ts)
	}
	return Py_None
}

// pyexpatStrArg is clinic's str converter (const char *): the argument
// must be a str, it is converted to UTF-8, and a string with a NUL
// raises ValueError. expected is the type text of a TypeError.
func pyexpatStrArg(ts *ThreadState, fname, displayname, expected string, arg Value) (string, bool) {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, fname, displayname, expected, arg)
		return "", false
	}
	u8, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(arg))
	if !ok {
		return "", false
	}
	if strings.IndexByte(u8, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return "", false
	}
	return u8, true
}

const pyexpat_GetBase__doc__ = "GetBase($self, /)\n--\n\nReturn base URL string for the parser."

func pyexpatGetBase(ts *ThreadState, selfV Value) Value {
	self := xmlparseobject_CAST(selfV)
	return convStringToUnicode(ts, self.itself.GetBase())
}

const pyexpat_GetInputContext__doc__ = "GetInputContext($self, /)\n--\n\n" +
	"Return the input which generated the current event as bytes.\n\n" +
	"The data is in the encoding of the entity which contains the text.\n" +
	"It extends to the end of the currently buffered input, therefore it\n" +
	"can contain also the data of the following events, and if the event\n" +
	"was generated by a large amount of text, not all of it may be\n" +
	"available."

func pyexpatGetInputContext(ts *ThreadState, selfV Value) Value {
	self := xmlparseobject_CAST(selfV)
	if self.inCallback != 0 {
		buf, offset, size := self.itself.GetInputContext()
		if buf != nil {
			return PyBytes_FromStringAndSize(string(buf[offset:size]))
		}
	}
	return Py_None
}

const pyexpat_ExternalEntityParserCreate__doc__ = "ExternalEntityParserCreate($self, context, encoding=<unrepresentable>,\n" +
	"                           /)\n--\n\n" +
	"Create a parser for parsing an external entity based on the information passed to the ExternalEntityRefHandler."

func pyexpatExternalEntityParserCreate(ts *ThreadState, selfV Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	self := xmlparseobject_CAST(selfV)
	state := pyexpat_get_state(ts)
	if state == nil {
		return NULL
	}
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &pyexpatEEPCParser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if unpacked == nil {
		return NULL
	}

	// context: str(accept={str, NoneType}); a NULL context is nil.
	var context, encoding expat.XMLString
	if !Is(unpacked[0], Py_None) {
		u8, ok := pyexpatStrArg(ts, "ExternalEntityParserCreate", "argument 1", "str or None", unpacked[0])
		if !ok {
			return NULL
		}
		context = expat.XMLString(u8)
	}
	// encoding: str = NULL
	if nargs >= 2 {
		u8, ok := pyexpatStrArg(ts, "ExternalEntityParserCreate", "argument 2", "str", unpacked[1])
		if !ok {
			return NULL
		}
		encoding = expat.XMLString(u8)
	}

	newParser := pyexpatNewxmlparseobjectShell(ts, state)
	if newParser == nil {
		return NULL
	}
	newParser.bufferSize = self.bufferSize
	newParser.orderedAttributes = self.orderedAttributes
	newParser.specifiedAttributes = self.specifiedAttributes
	newParser.nsPrefixes = self.nsPrefixes
	newParser.reparseDeferralEnabled = self.reparseDeferralEnabled
	newParser.itself = self.itself.ExternalEntityParserCreate(context, encoding)
	newParser.parent = selfV
	newParser.intern = self.intern
	if self.buffer != nil {
		newParser.buffer = []byte{}
	}
	if newParser.itself == nil {
		return PyErr_NoMemory(ts)
	}
	newParser.itself.SetUserData(newParser)
	// Copy handlers from self.
	for i := 0; i < xhNumHandlers; i++ {
		if !self.handlers[i].IsNULL() {
			newParser.handlers[i] = self.handlers[i]
			pyexpatSetExpatHandler(newParser, i, true)
		}
	}
	return valueOf(newParser)
}

var pyexpatEEPCParser = _PyArg_Parser{
	keywords: []string{"", ""},
	fname:    "ExternalEntityParserCreate",
}

const pyexpat_SetParamEntityParsing__doc__ = "SetParamEntityParsing($self, flag, /)\n--\n\n" +
	"Controls parsing of parameter entities (including the external DTD subset).\n\n" +
	"Possible flag values are XML_PARAM_ENTITY_PARSING_NEVER,\n" +
	"XML_PARAM_ENTITY_PARSING_UNLESS_STANDALONE and\n" +
	"XML_PARAM_ENTITY_PARSING_ALWAYS. Returns true if setting the flag\n" +
	"was successful."

func pyexpatSetParamEntityParsing(ts *ThreadState, selfV Value, arg Value) Value {
	self := xmlparseobject_CAST(selfV)
	flag := PyLong_AsInt(ts, arg)
	if flag == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	flag = self.itself.SetParamEntityParsing(expat.XMLParamEntityParsing(flag))
	return PyLong_FromLong(int64(flag))
}

const pyexpat_UseForeignDTD__doc__ = "UseForeignDTD($self, flag=True, /)\n--\n\n" +
	"Allows the application to provide an artificial external subset if one is not specified as part of the document instance.\n\n" +
	"This readily allows the use of a 'default' document type controlled\n" +
	"by the application, while still getting the advantage of providing\n" +
	"document type information to the parser.  'flag' defaults to True if\n" +
	"not provided."

var pyexpatUseForeignDTDParser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "UseForeignDTD",
}

func pyexpatUseForeignDTD(ts *ThreadState, selfV Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	self := xmlparseobject_CAST(selfV)
	state := pyexpat_get_state(ts)
	if state == nil {
		return NULL
	}
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &pyexpatUseForeignDTDParser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if unpacked == nil {
		return NULL
	}
	flag := true
	if nargs >= 1 {
		b := PyObject_IsTrue(ts, unpacked[0])
		if b < 0 {
			return NULL
		}
		flag = b != 0
	}
	if rc := self.itself.UseForeignDTD(flag); rc != expat.XML_ERROR_NONE {
		return pyexpatSetError(ts, state, self, rc)
	}
	return Py_None
}

const pyexpat_SetBillionLaughsAttackProtectionActivationThreshold__doc__ = "SetBillionLaughsAttackProtectionActivationThreshold($self, threshold, /)\n--\n\n" +
	"Sets the number of output bytes needed to activate protection against billion laughs attacks.\n\n" +
	"The number of output bytes includes amplification from entity\n" +
	"expansion and reading DTD files.\n\n" +
	"Parser objects usually have a protection activation threshold of\n" +
	"8 MiB, but the actual default value depends on the underlying Expat\n" +
	"library.\n\n" +
	"Activation thresholds below 4 MiB are known to break support for\n" +
	"DITA 1.3 payload and are hence not recommended."

const pyexpat_SetBillionLaughsAttackProtectionMaximumAmplification__doc__ = "SetBillionLaughsAttackProtectionMaximumAmplification($self, max_factor,\n" +
	"                                                     /)\n--\n\n" +
	"Sets the maximum tolerated amplification factor for protection against billion laughs attacks.\n\n" +
	"The amplification factor is calculated as \"(direct + indirect) /\n" +
	"direct\" while parsing, where \"direct\" is the number of bytes read\n" +
	"from the primary document in parsing and \"indirect\" is the number of\n" +
	"bytes added by expanding entities and reading external DTD files,\n" +
	"combined.\n\n" +
	"The 'max_factor' value must be a non-NaN floating point value\n" +
	"greater than or equal to 1.0.  Amplification factors greater than\n" +
	"30,000 can be observed in the middle of parsing even with benign\n" +
	"files in practice.  In particular, the activation threshold should\n" +
	"be carefully chosen to avoid false positives.\n\n" +
	"Parser objects usually have a maximum amplification factor of 100,\n" +
	"but the actual default value depends on the underlying Expat\n" +
	"library."

const pyexpat_SetAllocTrackerActivationThreshold__doc__ = "SetAllocTrackerActivationThreshold($self, threshold, /)\n--\n\n" +
	"Sets the number of allocated bytes of dynamic memory needed to activate protection against disproportionate use of RAM.\n\n" +
	"Parser objects usually have an allocation activation threshold of\n" +
	"64 MiB, but the actual default value depends on the underlying Expat\n" +
	"library."

const pyexpat_SetAllocTrackerMaximumAmplification__doc__ = "SetAllocTrackerMaximumAmplification($self, max_factor, /)\n" +
	"--\n" +
	"\n" +
	"Sets the maximum amplification factor between direct input and bytes of dynamic memory allocated.\n" +
	"\n" +
	"The amplification factor is calculated as \"allocated / direct\" while\n" +
	"parsing, where \"direct\" is the number of bytes read from the primary\n" +
	"document in parsing and \"allocated\" is the number of bytes of\n" +
	"dynamic memory allocated in the parser hierarchy.\n" +
	"\n" +
	"The 'max_factor' value must be a non-NaN floating point value\n" +
	"greater than or equal to 1.0.  Amplification factors greater than\n" +
	"100.0 can be observed near the start of parsing even with benign\n" +
	"files in practice.  In particular, the activation threshold should\n" +
	"be carefully chosen to avoid false positives.\n" +
	"\n" +
	"Parser objects usually have a maximum amplification factor of 100,\n" +
	"but the actual default value depends on the underlying Expat\n" +
	"library."

// pyexpatThresholdParser and pyexpatMaxFactorParser are the parsers of
// the four setters (one positional-only argument).
var (
	pyexpatBLAThresholdParser = _PyArg_Parser{
		keywords: []string{""},
		fname:    "SetBillionLaughsAttackProtectionActivationThreshold",
	}
	pyexpatBLAMaxFactorParser = _PyArg_Parser{
		keywords: []string{""},
		fname:    "SetBillionLaughsAttackProtectionMaximumAmplification",
	}
	pyexpatATThresholdParser = _PyArg_Parser{
		keywords: []string{""},
		fname:    "SetAllocTrackerActivationThreshold",
	}
	pyexpatATMaxFactorParser = _PyArg_Parser{
		keywords: []string{""},
		fname:    "SetAllocTrackerMaximumAmplification",
	}
)

// pyexpatThresholdArg is the clinic code of a setter with an
// unsigned_long_long argument.
func pyexpatThresholdArg(ts *ThreadState, parser *_PyArg_Parser, args []Value, kwnames *TupleObject) (uint64, bool) {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if unpacked == nil {
		return 0, false
	}
	var threshold uint64
	if _PyLong_UnsignedLongLong_Converter(ts, unpacked[0], &threshold) == 0 {
		return 0, false
	}
	return threshold, true
}

// pyexpatMaxFactorArg is the clinic code of a setter with a float
// argument.
func pyexpatMaxFactorArg(ts *ThreadState, parser *_PyArg_Parser, args []Value, kwnames *TupleObject) (float32, bool) {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if unpacked == nil {
		return 0, false
	}
	if PyFloat_CheckExact(unpacked[0]) {
		return float32(PyFloat_AS_DOUBLE(unpacked[0])), true
	}
	maxFactor := float32(PyFloat_AsDouble(ts, unpacked[0]))
	if maxFactor == -1.0 && PyErr_Occurred(ts) != nil {
		return 0, false
	}
	return maxFactor, true
}

func pyexpatSetBillionLaughsAttackProtectionActivationThreshold(ts *ThreadState, selfV Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	self := xmlparseobject_CAST(selfV)
	state := pyexpat_get_state(ts)
	if state == nil {
		return NULL
	}
	threshold, ok := pyexpatThresholdArg(ts, &pyexpatBLAThresholdParser, args, kwnames)
	if !ok {
		return NULL
	}
	return pyexpatSetActivationThreshold(ts, state, self, threshold,
		self.itself.SetBillionLaughsAttackProtectionActivationThreshold)
}

func pyexpatSetBillionLaughsAttackProtectionMaximumAmplification(ts *ThreadState, selfV Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	self := xmlparseobject_CAST(selfV)
	state := pyexpat_get_state(ts)
	if state == nil {
		return NULL
	}
	maxFactor, ok := pyexpatMaxFactorArg(ts, &pyexpatBLAMaxFactorParser, args, kwnames)
	if !ok {
		return NULL
	}
	return pyexpatSetMaximumAmplification(ts, state, self, maxFactor,
		self.itself.SetBillionLaughsAttackProtectionMaximumAmplification)
}

func pyexpatSetAllocTrackerActivationThreshold(ts *ThreadState, selfV Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	self := xmlparseobject_CAST(selfV)
	state := pyexpat_get_state(ts)
	if state == nil {
		return NULL
	}
	threshold, ok := pyexpatThresholdArg(ts, &pyexpatATThresholdParser, args, kwnames)
	if !ok {
		return NULL
	}
	return pyexpatSetActivationThreshold(ts, state, self, threshold,
		self.itself.SetAllocTrackerActivationThreshold)
}

func pyexpatSetAllocTrackerMaximumAmplification(ts *ThreadState, selfV Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	self := xmlparseobject_CAST(selfV)
	state := pyexpat_get_state(ts)
	if state == nil {
		return NULL
	}
	maxFactor, ok := pyexpatMaxFactorArg(ts, &pyexpatATMaxFactorParser, args, kwnames)
	if !ok {
		return NULL
	}
	return pyexpatSetMaximumAmplification(ts, state, self, maxFactor,
		self.itself.SetAllocTrackerMaximumAmplification)
}

// pyexpatSetActivationThreshold is set_activation_threshold.
func pyexpatSetActivationThreshold(ts *ThreadState, state *pyexpatState, self *xmlparseobject, threshold uint64,
	setter func(uint64) bool) Value {
	if setter(threshold) {
		return Py_None
	}
	// The setter fails if self->itself is NULL (which is not possible here)
	// or is a non-root parser, which currently only happens for parsers
	// created by ExternalEntityParserCreate().
	return pyexpatSetInvalidArg(ts, state, self, "parser must be a root parser")
}

// pyexpatSetMaximumAmplification is set_maximum_amplification.
func pyexpatSetMaximumAmplification(ts *ThreadState, state *pyexpatState, self *xmlparseobject, maxFactor float32,
	setter func(float32) bool) Value {
	if setter(maxFactor) {
		return Py_None
	}
	// The setter fails if self->itself is NULL (which is not possible here),
	// is a non-root parser, which currently only happens for parsers created
	// by ExternalEntityParserCreate(), or if 'max_factor' is NaN or < 1.0.
	// Expat has no API to determine whether a parser is a root parser, so
	// the factor is checked to improve the error message (gh-90949).
	message := "parser must be a root parser"
	if maxFactor != maxFactor || maxFactor < 1.0 {
		message = "'max_factor' must be at least 1.0"
	}
	return pyexpatSetInvalidArg(ts, state, self, message)
}

const pyexpat_SetReparseDeferralEnabled__doc__ = "SetReparseDeferralEnabled($self, enabled, /)\n--\n\n" +
	"Enable/Disable reparse deferral; enabled by default with Expat >=2.6.0."

func pyexpatSetReparseDeferralEnabled(ts *ThreadState, selfV Value, arg Value) Value {
	self := xmlparseobject_CAST(selfV)
	b := PyObject_IsTrue(ts, arg)
	if b < 0 {
		return NULL
	}
	self.itself.SetReparseDeferralEnabled(b != 0)
	self.reparseDeferralEnabled = b != 0
	return Py_None
}

const pyexpat_GetReparseDeferralEnabled__doc__ = "GetReparseDeferralEnabled($self, /)\n--\n\n" +
	"Retrieve reparse deferral enabled status; always returns false with Expat <2.6.0."

func pyexpatGetReparseDeferralEnabled(ts *ThreadState, selfV Value) Value {
	self := xmlparseobject_CAST(selfV)
	return PyBool_FromLong(self.reparseDeferralEnabled)
}

var xmlparseMethods = []PyMethodDef{
	{MlName: "Parse", MlMeth: methMethod(pyexpatParse), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: pyexpat_Parse__doc__},
	{MlName: "ParseFile", MlMeth: methMethod(pyexpatParseFile), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: pyexpat_ParseFile__doc__},
	{MlName: "SetBase", MlMeth: methO(pyexpatSetBase), MlFlags: METH_O, MlDoc: pyexpat_SetBase__doc__},
	{MlName: "GetBase", MlMeth: methNoargs(pyexpatGetBase), MlFlags: METH_NOARGS, MlDoc: pyexpat_GetBase__doc__},
	{MlName: "GetInputContext", MlMeth: methNoargs(pyexpatGetInputContext), MlFlags: METH_NOARGS, MlDoc: pyexpat_GetInputContext__doc__},
	{MlName: "ExternalEntityParserCreate", MlMeth: methMethod(pyexpatExternalEntityParserCreate), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: pyexpat_ExternalEntityParserCreate__doc__},
	{MlName: "SetParamEntityParsing", MlMeth: methO(pyexpatSetParamEntityParsing), MlFlags: METH_O, MlDoc: pyexpat_SetParamEntityParsing__doc__},
	{MlName: "UseForeignDTD", MlMeth: methMethod(pyexpatUseForeignDTD), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: pyexpat_UseForeignDTD__doc__},
	{MlName: "SetBillionLaughsAttackProtectionActivationThreshold", MlMeth: methMethod(pyexpatSetBillionLaughsAttackProtectionActivationThreshold), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: pyexpat_SetBillionLaughsAttackProtectionActivationThreshold__doc__},
	{MlName: "SetBillionLaughsAttackProtectionMaximumAmplification", MlMeth: methMethod(pyexpatSetBillionLaughsAttackProtectionMaximumAmplification), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: pyexpat_SetBillionLaughsAttackProtectionMaximumAmplification__doc__},
	{MlName: "SetAllocTrackerActivationThreshold", MlMeth: methMethod(pyexpatSetAllocTrackerActivationThreshold), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: pyexpat_SetAllocTrackerActivationThreshold__doc__},
	{MlName: "SetAllocTrackerMaximumAmplification", MlMeth: methMethod(pyexpatSetAllocTrackerMaximumAmplification), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: pyexpat_SetAllocTrackerMaximumAmplification__doc__},
	{MlName: "SetReparseDeferralEnabled", MlMeth: methO(pyexpatSetReparseDeferralEnabled), MlFlags: METH_O, MlDoc: pyexpat_SetReparseDeferralEnabled__doc__},
	{MlName: "GetReparseDeferralEnabled", MlMeth: methNoargs(pyexpatGetReparseDeferralEnabled), MlFlags: METH_NOARGS, MlDoc: pyexpat_GetReparseDeferralEnabled__doc__},
}

/* ---------- getset attributes ---------- */

func xmlparseHandlerGetter(ts *ThreadState, obj Value, closure any) Value {
	self := xmlparseobject_CAST(obj)
	result := self.handlers[closure.(int)]
	if result.IsNULL() {
		return Py_None
	}
	return result
}

func xmlparseHandlerSetter(ts *ThreadState, obj, v Value, closure any) int {
	self := xmlparseobject_CAST(obj)
	handlernum := closure.(int)
	if v.IsNULL() {
		PyErr_SetString(ts, PyExc_RuntimeError, "Cannot delete attribute")
		return -1
	}
	if handlernum == xhCharacterData {
		// Flush cached data with the old handler.
		if pyexpatFlushCharacterBuffer(self) < 0 {
			return -1
		}
	}
	if Is(v, Py_None) {
		/* The character data and default handlers can't be safely
		   removed from within a callback, only replaced: Expat may call
		   them several times for one piece of text (a long comment in a
		   document that is not UTF-8, for example).  The no-op handler
		   serves for the three, which have the same signature. */
		if self.inCallback != 0 &&
			(handlernum == xhCharacterData ||
				handlernum == xhDefault ||
				handlernum == xhDefaultHandlerExpand) {
			switch handlernum {
			case xhCharacterData:
				self.itself.SetCharacterDataHandler(noopCharacterDataHandler)
			case xhDefault:
				self.itself.SetDefaultHandler(noopCharacterDataHandler)
			case xhDefaultHandlerExpand:
				self.itself.SetDefaultHandlerExpand(noopCharacterDataHandler)
			}
		} else {
			pyexpatSetExpatHandler(self, handlernum, false)
		}
		self.handlers[handlernum] = NULL
		return 0
	}
	self.handlers[handlernum] = v
	pyexpatSetExpatHandler(self, handlernum, true)
	return 0
}

func xmlparseErrorCodeGetter(ts *ThreadState, obj Value, closure any) Value {
	return PyLong_FromLong(int64(xmlparseobject_CAST(obj).itself.GetErrorCode()))
}
func xmlparseErrorLineNumberGetter(ts *ThreadState, obj Value, closure any) Value {
	return PyLong_FromLong(int64(xmlparseobject_CAST(obj).itself.GetCurrentLineNumber()))
}
func xmlparseErrorColumnNumberGetter(ts *ThreadState, obj Value, closure any) Value {
	return PyLong_FromLong(int64(xmlparseobject_CAST(obj).itself.GetCurrentColumnNumber()))
}
func xmlparseErrorByteIndexGetter(ts *ThreadState, obj Value, closure any) Value {
	return PyLong_FromLong(xmlparseobject_CAST(obj).itself.GetCurrentByteIndex())
}

func xmlparseCurrentLineNumberGetter(ts *ThreadState, obj Value, closure any) Value {
	return PyLong_FromLong(int64(xmlparseobject_CAST(obj).itself.GetCurrentLineNumber()))
}
func xmlparseCurrentColumnNumberGetter(ts *ThreadState, obj Value, closure any) Value {
	return PyLong_FromLong(int64(xmlparseobject_CAST(obj).itself.GetCurrentColumnNumber()))
}
func xmlparseCurrentByteIndexGetter(ts *ThreadState, obj Value, closure any) Value {
	return PyLong_FromLong(xmlparseobject_CAST(obj).itself.GetCurrentByteIndex())
}

func xmlparseBufferTextGetter(ts *ThreadState, obj Value, closure any) Value {
	return PyBool_FromLong(xmlparseobject_CAST(obj).buffer != nil)
}

func xmlparseBufferTextSetter(ts *ThreadState, obj, v Value, closure any) int {
	self := xmlparseobject_CAST(obj)
	if v.IsNULL() {
		PyErr_SetString(ts, PyExc_RuntimeError, "Cannot delete attribute")
		return -1
	}
	b := PyObject_IsTrue(ts, v)
	if b < 0 {
		return -1
	}
	if b != 0 {
		if self.buffer == nil {
			self.buffer = []byte{}
			self.bufferUsed = 0
		}
	} else if self.buffer != nil {
		if pyexpatFlushCharacterBuffer(self) < 0 {
			return -1
		}
		self.buffer = nil
	}
	return 0
}

func xmlparseBufferSizeGetter(ts *ThreadState, obj Value, closure any) Value {
	return PyLong_FromLong(int64(xmlparseobject_CAST(obj).bufferSize))
}

func xmlparseBufferSizeSetter(ts *ThreadState, obj, v Value, closure any) int {
	self := xmlparseobject_CAST(obj)
	if v.IsNULL() {
		PyErr_SetString(ts, PyExc_RuntimeError, "Cannot delete attribute")
		return -1
	}
	if !PyLong_Check(v) {
		PyErr_SetString(ts, PyExc_TypeError, "buffer_size must be an integer")
		return -1
	}
	newBufferSize := PyLong_AsLong(ts, v)
	if newBufferSize <= 0 {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_ValueError, "buffer_size must be greater than zero")
		}
		return -1
	}
	if int64(newBufferSize) == int64(self.bufferSize) {
		return 0
	}
	if newBufferSize > 2147483647 {
		PyErr_Format(ts, PyExc_ValueError, "buffer_size must not be greater than %i", 2147483647)
		return -1
	}
	if self.buffer != nil && self.bufferUsed != 0 {
		if pyexpatFlushCharacterBuffer(self) < 0 {
			return -1
		}
	}
	self.buffer = []byte{}
	self.bufferSize = int(newBufferSize)
	return 0
}

func xmlparseBufferUsedGetter(ts *ThreadState, obj Value, closure any) Value {
	return PyLong_FromLong(int64(xmlparseobject_CAST(obj).bufferUsed))
}

func xmlparseNamespacePrefixesGetter(ts *ThreadState, obj Value, closure any) Value {
	return PyBool_FromLong(xmlparseobject_CAST(obj).nsPrefixes != 0)
}

func xmlparseNamespacePrefixesSetter(ts *ThreadState, obj, v Value, closure any) int {
	self := xmlparseobject_CAST(obj)
	if v.IsNULL() {
		PyErr_SetString(ts, PyExc_RuntimeError, "Cannot delete attribute")
		return -1
	}
	b := PyObject_IsTrue(ts, v)
	if b < 0 {
		return -1
	}
	self.nsPrefixes = b
	self.itself.SetReturnNSTriplet(self.nsPrefixes)
	return 0
}

func xmlparseOrderedAttributesGetter(ts *ThreadState, obj Value, closure any) Value {
	return PyBool_FromLong(xmlparseobject_CAST(obj).orderedAttributes != 0)
}

func xmlparseOrderedAttributesSetter(ts *ThreadState, obj, v Value, closure any) int {
	self := xmlparseobject_CAST(obj)
	if v.IsNULL() {
		PyErr_SetString(ts, PyExc_RuntimeError, "Cannot delete attribute")
		return -1
	}
	b := PyObject_IsTrue(ts, v)
	if b < 0 {
		return -1
	}
	self.orderedAttributes = b
	return 0
}

func xmlparseSpecifiedAttributesGetter(ts *ThreadState, obj Value, closure any) Value {
	return PyBool_FromLong(xmlparseobject_CAST(obj).specifiedAttributes != 0)
}

func xmlparseSpecifiedAttributesSetter(ts *ThreadState, obj, v Value, closure any) int {
	self := xmlparseobject_CAST(obj)
	if v.IsNULL() {
		PyErr_SetString(ts, PyExc_RuntimeError, "Cannot delete attribute")
		return -1
	}
	b := PyObject_IsTrue(ts, v)
	if b < 0 {
		return -1
	}
	self.specifiedAttributes = b
	return 0
}

// xmlparseInternMember is the member "intern" of xmlparse_members (a
// T_OBJECT member reads None for NULL).
func xmlparseInternMember() PyMemberDef {
	return readonlyValueMember("intern", func(self *xmlparseobject) Value {
		if self.intern.IsNULL() {
			return Py_None
		}
		return self.intern
	})
}

// xmlparseGetsets builds the getset list: the fixed getters of
// xmlparse_getsetlist plus the handler attributes that C adds to the
// type's dictionary in init_handler_descrs.
func xmlparseGetsets() []PyGetSetDef {
	out := []PyGetSetDef{
		{Name: "ErrorCode", Get: xmlparseErrorCodeGetter},
		{Name: "ErrorLineNumber", Get: xmlparseErrorLineNumberGetter},
		{Name: "ErrorColumnNumber", Get: xmlparseErrorColumnNumberGetter},
		{Name: "ErrorByteIndex", Get: xmlparseErrorByteIndexGetter},
		{Name: "CurrentLineNumber", Get: xmlparseCurrentLineNumberGetter},
		{Name: "CurrentColumnNumber", Get: xmlparseCurrentColumnNumberGetter},
		{Name: "CurrentByteIndex", Get: xmlparseCurrentByteIndexGetter},
		{Name: "buffer_size", Get: xmlparseBufferSizeGetter, Set: xmlparseBufferSizeSetter},
		{Name: "buffer_text", Get: xmlparseBufferTextGetter, Set: xmlparseBufferTextSetter},
		{Name: "buffer_used", Get: xmlparseBufferUsedGetter},
		{Name: "namespace_prefixes", Get: xmlparseNamespacePrefixesGetter, Set: xmlparseNamespacePrefixesSetter},
		{Name: "ordered_attributes", Get: xmlparseOrderedAttributesGetter, Set: xmlparseOrderedAttributesSetter},
		{Name: "specified_attributes", Get: xmlparseSpecifiedAttributesGetter, Set: xmlparseSpecifiedAttributesSetter},
	}
	for i, name := range pyexpatHandlerNames {
		out = append(out, PyGetSetDef{
			Name:    name,
			Get:     xmlparseHandlerGetter,
			Set:     xmlparseHandlerSetter,
			Closure: i,
		})
	}
	return out
}

/* ---------- object construction ---------- */

// pyexpatNewxmlparseobjectShell allocates the object storage of
// newxmlparseobject, without the expat parser: ExternalEntityParserCreate
// fills it its own way.
func pyexpatNewxmlparseobjectShell(ts *ThreadState, state *pyexpatState) *xmlparseobject {
	op := PyType_GenericAlloc(ts, state.xmlParseType, 0)
	if op.IsNULL() {
		return nil
	}
	self := xmlparseobject_CAST(op)
	self.buffer = nil
	self.bufferSize = characterDataBufferSize
	self.bufferUsed = 0
	self.orderedAttributes = 0
	self.specifiedAttributes = 0
	self.inCallback = 0
	self.nsPrefixes = 0
	self.reparseDeferralEnabled = true
	self.parent = NULL
	self.intern = NULL
	pyexpatClearHandlers(self, true)
	self.interp = ts.interp
	return self
}

// pyexpatNewxmlparseobject is newxmlparseobject.
func pyexpatNewxmlparseobject(ts *ThreadState, state *pyexpatState, encoding, namespaceSeparator expat.XMLString, intern Value) Value {
	self := pyexpatNewxmlparseobjectShell(ts, state)
	if self == nil {
		return NULL
	}
	self.intern = intern
	if namespaceSeparator != nil {
		self.itself = expat.ParserCreateNS(encoding, namespaceSeparator[0])
	} else {
		self.itself = expat.ParserCreate(encoding)
	}
	if self.itself == nil {
		PyErr_SetString(ts, PyExc_RuntimeError, "XML_ParserCreate failed")
		return NULL
	}
	// XML_SetHashSalt16Bytes with the interpreter's expat hash salt:
	// orochi derives it from the process hash secret (see the header).
	var salt [16]byte
	hs := pyexpatHashSecret()
	copy(salt[:], hs)
	self.itself.SetHashSalt(salt)
	self.itself.SetUserData(self)
	self.itself.SetInterruptHandler(func() bool { return expat_interrupted(self.interp) })
	self.itself.SetUnknownEncodingHandler(func(userData any, name expat.XMLString, info *expat.XMLEncoding) int {
		return pyexpatUnknownEncodingHandler(self, name, info)
	}, nil)
	return valueOf(self)
}

// pyexpatHashSecret is _Py_HashSecret.expat.hashsalt16: 16 bytes that are
// the process's. orochi uses the bytes of the process hash secret twice.
func pyexpatHashSecret() []byte {
	out := make([]byte, 16)
	k0 := _Py_HashSecret.k0
	k1 := _Py_HashSecret.k1
	for i := 0; i < 8; i++ {
		out[i] = byte(k0 >> (8 * i))
		out[8+i] = byte(k1 >> (8 * i))
	}
	return out
}

/* ---------- pyexpat international encoding support ---------- */

// pyexpatUnknownEncodingHandler is PyUnknownEncodingHandler: decode the
// template buffer with the encoding of the declaration's name, strict
// single-byte result in the map; a replacement character is -1.
func pyexpatUnknownEncodingHandler(self *xmlparseobject, name expat.XMLString, info *expat.XMLEncoding) int {
	return PyUnknownEncodingHandler(pyexpatTS(self), name, info)
}

// PyUnknownEncodingHandler is PyUnknownEncodingHandler, the
// DefaultUnknownEncodingHandler of expat_CAPI (orochi: it takes the thread
// state of the caller; see the header).
func PyUnknownEncodingHandler(ts *ThreadState, name expat.XMLString, info *expat.XMLEncoding) int {
	template := make([]byte, 256)
	for i := range template {
		template[i] = byte(i)
	}
	if ts == nil || PyErr_Occurred(ts) != nil {
		return 0 // XML_STATUS_ERROR
	}
	u := PyUnicode_Decode(ts, string(template), cstr(string(name)), cstr("replace"))
	if u.IsNULL() {
		return 0
	}
	if PyUnicode_GET_LENGTH(asStr(u)) != 256 {
		PyErr_SetString(ts, PyExc_ValueError, "multi-byte encodings are not supported")
		return 0
	}
	su := asStr(u)
	for i := 0; i < 256; i++ {
		ch := PyUnicode_READ(int(su.kind), su.data, i)
		if ch != 0xFFFD {
			info.Map[i] = int(ch)
		} else {
			info.Map[i] = -1
		}
	}
	return 1 // XML_STATUS_OK
}

/* ---------- module functions ---------- */

const pyexpat_ParserCreate__doc__ = "ParserCreate($module, /, encoding=None, namespace_separator=None,\n" +
	"             intern=<unrepresentable>)\n--\n\n" +
	"Return a new XML parser object."

var pyexpatParserCreateParser = _PyArg_Parser{
	keywords: []string{"encoding", "namespace_separator", "intern"},
	fname:    "ParserCreate",
}

func pyexpatParserCreate(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &pyexpatParserCreateParser,
		0, 3, 0, false, argsbuf[:])
	if unpacked == nil {
		return NULL
	}

	var encoding, namespaceSeparator expat.XMLString
	intern := NULL
	noptargs := len(args) // nargs + the number of keyword arguments

	if noptargs != 0 {
		if !unpacked[0].IsNULL() {
			if !Is(unpacked[0], Py_None) {
				u8, ok := pyexpatStrArg(ts, "ParserCreate", "argument 'encoding'", "str or None", unpacked[0])
				if !ok {
					return NULL
				}
				encoding = expat.XMLString(u8)
			}
			noptargs--
		}
	}
	if noptargs != 0 {
		if !unpacked[1].IsNULL() {
			if !Is(unpacked[1], Py_None) {
				u8, ok := pyexpatStrArg(ts, "ParserCreate", "argument 'namespace_separator'", "str or None", unpacked[1])
				if !ok {
					return NULL
				}
				// namespace_separator is either NULL or contains one char + \0
				if len(u8) > 1 {
					PyErr_SetString(ts, PyExc_ValueError,
						"namespace_separator must be at most one character, omitted, or None")
					return NULL
				}
				if len(u8) == 0 {
					// The empty string is a separator of the terminating
					// NUL, which expat takes as its character.
					u8 = "\x00"
				}
				namespaceSeparator = expat.XMLString(u8)
			}
		}
	}
	// intern: None means no interning, omitted a fresh dictionary,
	// otherwise a dictionary.
	if len(unpacked) > 2 && !unpacked[2].IsNULL() {
		if Is(unpacked[2], Py_None) {
			intern = NULL
		} else if PyDict_Check(unpacked[2]) {
			intern = unpacked[2]
		} else {
			PyErr_SetString(ts, PyExc_TypeError, "intern must be a dictionary")
			return NULL
		}
	} else {
		intern = PyDict_New()
		if intern.IsNULL() {
			return NULL
		}
	}

	state := pyexpat_get_state(ts)
	if state == nil {
		return NULL
	}
	return pyexpatNewxmlparseobject(ts, state, encoding, namespaceSeparator, intern)
}

const pyexpat_ErrorString__doc__ = "ErrorString($module, code, /)\n--\n\nReturns string error for given number."

func pyexpatErrorString(ts *ThreadState, module Value, arg Value) Value {
	code := PyLong_AsLong(ts, arg)
	if code == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	es := expat.XMLErrorString(expat.XMLError(int32(code))) // (int)code
	if es == "" {
		return Py_None
	}
	return PyUnicode_DecodeUTF8(ts, es, cstr("strict"))
}

var pyexpatMethods = []PyMethodDef{
	{MlName: "ParserCreate", MlMeth: methFastcallKw(pyexpatParserCreate), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: pyexpat_ParserCreate__doc__},
	{MlName: "ErrorString", MlMeth: methO(pyexpatErrorString), MlFlags: METH_O, MlDoc: pyexpat_ErrorString__doc__},
}

/* ---------- the errors and model submodules ---------- */

// pyexpatErrorInfo is error_info_of: the names are indices into the
// error codes, with "" for XML_ERROR_NONE (not exposed).
var pyexpatErrorInfo = []string{
	"",
	"XML_ERROR_NO_MEMORY",
	"XML_ERROR_SYNTAX",
	"XML_ERROR_NO_ELEMENTS",
	"XML_ERROR_INVALID_TOKEN",
	"XML_ERROR_UNCLOSED_TOKEN",
	"XML_ERROR_PARTIAL_CHAR",
	"XML_ERROR_TAG_MISMATCH",
	"XML_ERROR_DUPLICATE_ATTRIBUTE",
	"XML_ERROR_JUNK_AFTER_DOC_ELEMENT",
	"XML_ERROR_PARAM_ENTITY_REF",
	"XML_ERROR_UNDEFINED_ENTITY",
	"XML_ERROR_RECURSIVE_ENTITY_REF",
	"XML_ERROR_ASYNC_ENTITY",
	"XML_ERROR_BAD_CHAR_REF",
	"XML_ERROR_BINARY_ENTITY_REF",
	"XML_ERROR_ATTRIBUTE_EXTERNAL_ENTITY_REF",
	"XML_ERROR_MISPLACED_XML_PI",
	"XML_ERROR_UNKNOWN_ENCODING",
	"XML_ERROR_INCORRECT_ENCODING",
	"XML_ERROR_UNCLOSED_CDATA_SECTION",
	"XML_ERROR_EXTERNAL_ENTITY_HANDLING",
	"XML_ERROR_NOT_STANDALONE",
	"XML_ERROR_UNEXPECTED_STATE",
	"XML_ERROR_ENTITY_DECLARED_IN_PE",
	"XML_ERROR_FEATURE_REQUIRES_XML_DTD",
	"XML_ERROR_CANT_CHANGE_FEATURE_ONCE_PARSING",
	"XML_ERROR_UNBOUND_PREFIX",
	"XML_ERROR_UNDECLARING_PREFIX",
	"XML_ERROR_INCOMPLETE_PE",
	"XML_ERROR_XML_DECL",
	"XML_ERROR_TEXT_DECL",
	"XML_ERROR_PUBLICID",
	"XML_ERROR_SUSPENDED",
	"XML_ERROR_NOT_SUSPENDED",
	"XML_ERROR_ABORTED",
	"XML_ERROR_FINISHED",
	"XML_ERROR_SUSPEND_PE",
	"XML_ERROR_RESERVED_PREFIX_XML",
	"XML_ERROR_RESERVED_PREFIX_XMLNS",
	"XML_ERROR_RESERVED_NAMESPACE_URI",
	"XML_ERROR_INVALID_ARGUMENT",
	"XML_ERROR_NO_BUFFER",
	"XML_ERROR_AMPLIFICATION_LIMIT_BREACH",
	"XML_ERROR_NOT_STARTED",
}

// pyexpatAddSubmodule is add_submodule: make the submodule, register it
// in sys.modules and as an attribute of the parent.
func pyexpatAddSubmodule(ts *ThreadState, mod Value, fullname string) Value {
	name := fullname
	for i := len(fullname) - 1; i >= 0; i-- {
		if fullname[i] == '.' {
			name = fullname[i+1:]
			break
		}
	}
	submodule := PyModule_New(ts, fullname)
	if submodule.IsNULL() {
		return NULL
	}
	if _PyImport_SetModuleString(ts, fullname, submodule) < 0 {
		return NULL
	}
	if PyModule_Add(ts, mod, name, submodule) < 0 {
		return NULL
	}
	return submodule
}

func pyexpatAddErrorsModule(ts *ThreadState, mod Value) int {
	errorsModule := pyexpatAddSubmodule(ts, mod, "pyexpat.errors")
	if errorsModule.IsNULL() {
		return -1
	}
	codesDict := PyDict_New()
	revCodesDict := PyDict_New()
	for i, name := range pyexpatErrorInfo {
		if name == "" {
			continue
		}
		errorString := expat.XMLErrorString(expat.XMLError(i))
		if errorString == "" {
			// pyexpat.c falls back to its own table; the translation
			// of expat shares the table, so this cannot happen.
			continue
		}
		if PyModule_AddStringConstant(ts, errorsModule, name, errorString) < 0 {
			return -1
		}
		num := PyLong_FromLong(int64(i))
		if PyDict_SetItemString(ts, codesDict, errorString, num) < 0 {
			return -1
		}
		str := PyUnicode_FromString(errorString)
		if str.IsNULL() {
			return -1
		}
		if PyDict_SetItem(ts, revCodesDict, num, str) < 0 {
			return -1
		}
	}
	if PyModule_AddStringConstant(ts, errorsModule, "__doc__",
		"Constants used to describe error conditions.") < 0 {
		return -1
	}
	if PyModule_Add(ts, errorsModule, "codes", codesDict) < 0 {
		return -1
	}
	if PyModule_Add(ts, errorsModule, "messages", revCodesDict) < 0 {
		return -1
	}
	return 0
}

func pyexpatAddModelModule(ts *ThreadState, mod Value) int {
	modelModule := pyexpatAddSubmodule(ts, mod, "pyexpat.model")
	if modelModule.IsNULL() {
		return -1
	}
	if PyModule_AddStringConstant(ts, modelModule, "__doc__",
		"Constants used to interpret content model information.") < 0 {
		return -1
	}
	for _, c := range []struct {
		name  string
		value int64
	}{
		{"XML_CTYPE_EMPTY", int64(expat.XML_CTYPE_EMPTY)},
		{"XML_CTYPE_ANY", int64(expat.XML_CTYPE_ANY)},
		{"XML_CTYPE_MIXED", int64(expat.XML_CTYPE_MIXED)},
		{"XML_CTYPE_NAME", int64(expat.XML_CTYPE_NAME)},
		{"XML_CTYPE_CHOICE", int64(expat.XML_CTYPE_CHOICE)},
		{"XML_CTYPE_SEQ", int64(expat.XML_CTYPE_SEQ)},
		{"XML_CQUANT_NONE", int64(expat.XML_CQUANT_NONE)},
		{"XML_CQUANT_OPT", int64(expat.XML_CQUANT_OPT)},
		{"XML_CQUANT_REP", int64(expat.XML_CQUANT_REP)},
		{"XML_CQUANT_PLUS", int64(expat.XML_CQUANT_PLUS)},
	} {
		if PyModule_AddIntConstant(ts, modelModule, c.name, c.value) < 0 {
			return -1
		}
	}
	return 0
}

// pyexpatAddFeatures is add_features: the XML_Feature list of expat
// 2.11.0 built with CPython's configuration.
func pyexpatAddFeatures(ts *ThreadState, mod Value) int {
	list := PyList_New(0)
	for _, f := range []struct {
		name  string
		value int64
	}{
		// XML_FEATURE_END-terminated, in xmlparse.c's order.
		{"sizeof(XML_Char)", 1},
		{"sizeof(XML_LChar)", 1},
		{"XML_DTD", 0},
		{"XML_CONTEXT_BYTES", 1024},
		{"XML_NS", 0},
		{"XML_BLAP_MAX_AMP", 100},
		{"XML_BLAP_ACT_THRES", 8388608},
		{"XML_GE", 0},
		{"XML_AT_MAX_AMP", 100},
		{"XML_AT_ACT_THRES", 67108864},
	} {
		item := PyTuple_New(2)
		PyTuple_SET_ITEM(item, 0, PyUnicode_FromString(f.name))
		PyTuple_SET_ITEM(item, 1, PyLong_FromLong(f.value))
		if PyList_Append(ts, list.value(), item.value()) < 0 {
			return -1
		}
	}
	if PyModule_Add(ts, mod, "features", list.value()) < 0 {
		return -1
	}
	return 0
}

/* ---------- module and type definitions ---------- */

const pyexpat_module_documentation = "Python wrapper for Expat parser."

// xmlparseType is pyexpat.xmlparser (orochi: a static type; see the
// header).
var xmlparseType = TypeObject{
	TpName:      "pyexpat.xmlparser",
	specSlots:   true,
	TpBasicsize: 88, // sizeof(xmlparseobject)
	TpDoc:       "XML parser",
	TpFlags: Py_TPFLAGS_DEFAULT |
		Py_TPFLAGS_HAVE_GC |
		Py_TPFLAGS_DISALLOW_INSTANTIATION |
		Py_TPFLAGS_IMMUTABLETYPE,
	layout: layoutOf[xmlparseobject](0),
}

func pyexpatExec(ts *ThreadState, mod Value) int {
	state := pyexpat_get_state(ts)
	if state == nil {
		return -1
	}
	PyModule_SetState(mod, state)

	if state.error.IsNULL() {
		return -1
	}
	if PyModule_AddObjectRef(ts, mod, "error", state.error) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, mod, "ExpatError", state.error) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, mod, "XMLParserType", typeValue(state.xmlParseType)) < 0 {
		return -1
	}
	if PyModule_AddStringConstant(ts, mod, "EXPAT_VERSION", expat.XMLExpatVersion()) < 0 {
		return -1
	}
	versionInfo := PyTuple_New(3)
	PyTuple_SET_ITEM(versionInfo, 0, PyLong_FromLong(expat.XMLMajorVersion))
	PyTuple_SET_ITEM(versionInfo, 1, PyLong_FromLong(expat.XMLMinorVersion))
	PyTuple_SET_ITEM(versionInfo, 2, PyLong_FromLong(expat.XMLMicroVersion))
	if PyModule_Add(ts, mod, "version_info", versionInfo.value()) < 0 {
		return -1
	}
	if PyModule_AddStringConstant(ts, mod, "native_encoding", "UTF-8") < 0 {
		return -1
	}
	if pyexpatAddErrorsModule(ts, mod) < 0 {
		return -1
	}
	if pyexpatAddModelModule(ts, mod) < 0 {
		return -1
	}
	if pyexpatAddFeatures(ts, mod) < 0 {
		return -1
	}
	for _, c := range []struct {
		name  string
		value int64
	}{
		{"XML_PARAM_ENTITY_PARSING_NEVER", int64(expat.XML_PARAM_ENTITY_PARSING_NEVER)},
		{"XML_PARAM_ENTITY_PARSING_UNLESS_STANDALONE", int64(expat.XML_PARAM_ENTITY_PARSING_UNLESS_STANDALONE)},
		{"XML_PARAM_ENTITY_PARSING_ALWAYS", int64(expat.XML_PARAM_ENTITY_PARSING_ALWAYS)},
	} {
		if PyModule_AddIntConstant(ts, mod, c.name, c.value) < 0 {
			return -1
		}
	}

	// expat_CAPI: the capsule of PyExpat_CAPI (see the header).
	capi := newPyexpatCAPI()
	capiObject := PyCapsule_New(ts, capi, cstr(PyExpat_CAPSULE_NAME), nil)
	if capiObject.IsNULL() {
		return -1
	}
	if PyModule_Add(ts, mod, "expat_CAPI", capiObject) < 0 {
		return -1
	}
	return 0
}

// PyExpat_CAPI_MAGIC and PyExpat_CAPSULE_NAME are those of
// Include/pyexpat.h.
const (
	PyExpat_CAPI_MAGIC   = "pyexpat.expat_CAPI 1.1"
	PyExpat_CAPSULE_NAME = "pyexpat.expat_CAPI"
)

// pyexpatCAPI is struct PyExpat_CAPI of Include/pyexpat.h (see the header
// for how its members differ). A member that C may leave NULL is nil here.
type pyexpatCAPI struct {
	magic         string
	size          int
	MAJOR_VERSION int
	MINOR_VERSION int
	MICRO_VERSION int

	/* pointers to selected expat functions.  add new functions at
	   the end, if needed */
	ErrorString          func(code expat.XMLError) string
	GetErrorCode         func(parser *expat.Parser) expat.XMLError
	GetErrorColumnNumber func(parser *expat.Parser) uint64
	GetErrorLineNumber   func(parser *expat.Parser) uint64
	Parse                func(parser *expat.Parser, s []byte, isFinal bool) expat.XMLStatus
	ParserCreate_MM      func(encoding, namespaceSeparator expat.XMLString) *expat.Parser
	ParserFree           func(parser *expat.Parser)

	SetCharacterDataHandler         func(parser *expat.Parser, handler func(userData any, data []byte))
	SetCommentHandler               func(parser *expat.Parser, handler func(userData any, data expat.XMLString))
	SetDefaultHandlerExpand         func(parser *expat.Parser, handler func(userData any, data []byte))
	SetElementHandler               func(parser *expat.Parser, start func(userData any, name expat.XMLString, atts []expat.XMLString), end func(userData any, name expat.XMLString))
	SetNamespaceDeclHandler         func(parser *expat.Parser, start func(userData any, prefix, uri expat.XMLString), end func(userData any, prefix expat.XMLString))
	SetProcessingInstructionHandler func(parser *expat.Parser, handler func(userData any, target, data expat.XMLString))
	SetUnknownEncodingHandler       func(parser *expat.Parser, handler func(userData any, name expat.XMLString, info *expat.XMLEncoding) int, encodingHandlerData any)
	SetUserData                     func(parser *expat.Parser, userData any)
	SetStartDoctypeDeclHandler      func(parser *expat.Parser, start func(userData any, doctypeName, sysid, pubid expat.XMLString, hasInternalSubset int))
	SetEncoding                     func(parser *expat.Parser, encoding expat.XMLString) expat.XMLStatus

	DefaultUnknownEncodingHandler func(ts *ThreadState, name expat.XMLString, info *expat.XMLEncoding) int

	/* might be NULL for expat < 2.1.0 */
	SetHashSalt func(parser *expat.Parser, hashSalt uint64) int
	/* might be NULL for expat < 2.6.0 */
	SetReparseDeferralEnabled func(parser *expat.Parser, enabled bool) bool
	/* might be NULL for expat < 2.7.2 */
	SetAllocTrackerActivationThreshold  func(parser *expat.Parser, activationThresholdBytes uint64) bool
	SetAllocTrackerMaximumAmplification func(parser *expat.Parser, maxAmplificationFactor float32) bool
	/* might be NULL for expat < 2.4.0 */
	SetBillionLaughsAttackProtectionActivationThreshold  func(parser *expat.Parser, activationThresholdBytes uint64) bool
	SetBillionLaughsAttackProtectionMaximumAmplification func(parser *expat.Parser, maxAmplificationFactor float32) bool
	/* might be NULL for expat < 2.8.0 */
	SetHashSalt16Bytes func(parser *expat.Parser, entropy [16]byte) bool
	/* always add new stuff to the end! */
}

// sizeofPyExpatCAPI is sizeof(struct PyExpat_CAPI) of C on a 64-bit
// platform: the magic, the four ints (padded), and 25 function pointers.
const sizeofPyExpatCAPI = 8 + 16 + 25*8

// newPyexpatCAPI makes the dispatch table that the module exec of
// pyexpat.c fills in.
func newPyexpatCAPI() *pyexpatCAPI {
	capi := &pyexpatCAPI{}
	/* initialize pyexpat dispatch table */
	capi.size = sizeofPyExpatCAPI
	capi.magic = PyExpat_CAPI_MAGIC
	capi.MAJOR_VERSION = expat.XMLMajorVersion
	capi.MINOR_VERSION = expat.XMLMinorVersion
	capi.MICRO_VERSION = expat.XMLMicroVersion
	capi.ErrorString = expat.XMLErrorString
	capi.GetErrorCode = (*expat.Parser).GetErrorCode
	capi.GetErrorColumnNumber = (*expat.Parser).GetCurrentColumnNumber
	capi.GetErrorLineNumber = (*expat.Parser).GetCurrentLineNumber
	capi.Parse = (*expat.Parser).Parse
	capi.ParserCreate_MM = func(encoding, namespaceSeparator expat.XMLString) *expat.Parser {
		if namespaceSeparator != nil {
			return expat.ParserCreateNS(encoding, namespaceSeparator[0])
		}
		return expat.ParserCreate(encoding)
	}
	// XML_ParserFree: Go's collector frees the parser (see the header).
	capi.ParserFree = func(parser *expat.Parser) {}
	capi.SetCharacterDataHandler = func(parser *expat.Parser, handler func(userData any, data []byte)) {
		parser.SetCharacterDataHandler(handler)
	}
	capi.SetCommentHandler = func(parser *expat.Parser, handler func(userData any, data expat.XMLString)) {
		parser.SetCommentHandler(handler)
	}
	capi.SetDefaultHandlerExpand = func(parser *expat.Parser, handler func(userData any, data []byte)) {
		parser.SetDefaultHandlerExpand(handler)
	}
	capi.SetElementHandler = func(parser *expat.Parser, start func(userData any, name expat.XMLString, atts []expat.XMLString), end func(userData any, name expat.XMLString)) {
		parser.SetElementHandler(start, end)
	}
	capi.SetNamespaceDeclHandler = func(parser *expat.Parser, start func(userData any, prefix, uri expat.XMLString), end func(userData any, prefix expat.XMLString)) {
		parser.SetNamespaceDeclHandler(start, end)
	}
	capi.SetProcessingInstructionHandler = func(parser *expat.Parser, handler func(userData any, target, data expat.XMLString)) {
		parser.SetProcessingInstructionHandler(handler)
	}
	capi.SetUnknownEncodingHandler = func(parser *expat.Parser, handler func(userData any, name expat.XMLString, info *expat.XMLEncoding) int, encodingHandlerData any) {
		parser.SetUnknownEncodingHandler(handler, encodingHandlerData)
	}
	capi.SetUserData = (*expat.Parser).SetUserData
	capi.SetStartDoctypeDeclHandler = func(parser *expat.Parser, start func(userData any, doctypeName, sysid, pubid expat.XMLString, hasInternalSubset int)) {
		parser.SetStartDoctypeDeclHandler(start)
	}
	capi.SetEncoding = (*expat.Parser).SetEncoding
	capi.DefaultUnknownEncodingHandler = PyUnknownEncodingHandler
	capi.SetHashSalt = func(parser *expat.Parser, hashSalt uint64) int {
		// XML_SetHashSalt: k[0] = 0, k[1] = hash_salt, and the salt counts
		// as set only if it is not zero.
		var salt [16]byte
		for i := 0; i < 8; i++ {
			salt[8+i] = byte(hashSalt >> (8 * i))
		}
		if hashSalt == 0 {
			return 1
		}
		return parser.SetHashSalt(salt)
	}
	capi.SetHashSalt16Bytes = func(parser *expat.Parser, entropy [16]byte) bool {
		return parser.SetHashSalt(entropy) != 0
	}
	capi.SetReparseDeferralEnabled = (*expat.Parser).SetReparseDeferralEnabled
	capi.SetAllocTrackerActivationThreshold = (*expat.Parser).SetAllocTrackerActivationThreshold
	capi.SetAllocTrackerMaximumAmplification = (*expat.Parser).SetAllocTrackerMaximumAmplification
	capi.SetBillionLaughsAttackProtectionActivationThreshold = (*expat.Parser).SetBillionLaughsAttackProtectionActivationThreshold
	capi.SetBillionLaughsAttackProtectionMaximumAmplification = (*expat.Parser).SetBillionLaughsAttackProtectionMaximumAmplification
	return capi
}

var pyexpatmoduleDef = PyModuleDef{
	MName:    "pyexpat",
	MDoc:     pyexpat_module_documentation,
	MMethods: pyexpatMethods,
	MExec:    pyexpatExec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_pyexpat makes the pyexpat module.
func PyInit_pyexpat(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &pyexpatmoduleDef)
}

func init() {
	// orochi: the method and getset tables refer to the type through
	// the state constructors, so they are wired here rather than in
	// the variable's initializer (Go forbids the initialization cycle).
	xmlparseType.TpMethods = xmlparseMethods
	xmlparseType.TpMembers = []PyMemberDef{xmlparseInternMember()}
	xmlparseType.TpGetset = xmlparseGetsets()
	registerStaticType(&xmlparseType)
	PyImport_AppendInittab("pyexpat", PyInit_pyexpat)
}
