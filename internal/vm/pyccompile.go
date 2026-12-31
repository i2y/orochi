// Compiling sources to the pyc files that py_compile writes, for Go callers
// that compile many files (orochi.install, internal/installer; orochi.bundle
// and orochi-compile, internal/stdlibzip): the counterpart of
// compileall.compile_file(path, force=True, quiet=True).

package vm

import (
	"bytes"
	"encoding/binary"
	"errors"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/compiler"
	"github.com/i2y/orochi/internal/parser"
)

// PycCompiler compiles sources as compile(source, path, "exec",
// dont_inherit=True, optimize=-1) does in the interpreter that made it,
// which is what py_compile.compile runs (SourceLoader.source_to_code).
//
// Parse and Compile of a source runs in any goroutine without the GIL: the
// parser and the compiler are Go packages that keep no state between calls.
// It has no codecs and no warnings, so a source that needs either (a
// coding cookie other than UTF-8, latin-1 and ASCII) or that does not
// compile fails there, and CompileGIL then compiles it as compile() does,
// with the GIL. Warnings are not issued, as pip ignores them while it
// compiles. Marshal and CompileGIL need the GIL.
type PycCompiler struct {
	optimize int
	digits   int
}

// NewPycCompiler returns a PycCompiler for the interpreter of ts, whose
// optimization level (-O) the code objects have.
func NewPycCompiler(ts *ThreadState) *PycCompiler {
	digits := ts.interp.intMaxStrDigits
	if digits == 0 {
		digits = -1
	}
	return &PycCompiler{optimize: ts.interp.config.OptimizationLevel, digits: digits}
}

// errNeedsInterpreter is the error of a source that CompileNoGIL leaves
// to CompileGIL.
var errNeedsInterpreter = errors.New("the source needs the interpreter to compile")

// errNullBytes is compile()'s error for a source with a null byte. compile()
// looks for them itself (_Py_SourceAsString): to the parser, as to
// Py_CompileStringObject, a source ends at its first null byte, and the pyc
// file of the part before it would hide the error from the import.
var errNullBytes = errors.New("SyntaxError: source code string cannot contain null bytes")

// CompileNoGIL parses and compiles source, the contents of the file
// filename, without the GIL. An error means that CompileGIL must compile
// the source.
func (c *PycCompiler) CompileNoGIL(source []byte, filename string) (*bytecode.Code, error) {
	if bytes.IndexByte(source, 0) >= 0 {
		return nil, errNullBytes
	}
	// compile() of bytes: PyCF_SOURCE_IS_UTF8, the coding cookie decides.
	flags := PyCF_SOURCE_IS_UTF8
	mod, exc := parser.ParseString(source, filename, Py_file_input,
		&parser.PyCompilerFlags{CfFlags: flags, CfFeatureVersion: _PyCompilerFlags_INIT().CfFeatureVersion},
		&parser.ParserOptions{IntMaxStrDigits: c.digits})
	if exc != nil {
		return nil, errNeedsInterpreter
	}
	code, exc := compiler.Compile(mod, filename, "exec", &flags, c.optimize, nil, nil)
	if exc != nil {
		return nil, errNeedsInterpreter
	}
	return code, nil
}

// Marshal returns marshal.dumps of the code object of code, compiled from
// the file filename. It needs the GIL.
func (c *PycCompiler) Marshal(ts *ThreadState, code *bytecode.Code, filename string) ([]byte, error) {
	co := _PyCode_FromBytecode(ts, code, unicodeFromString(filename))
	if co == nil {
		return nil, pycError(ts)
	}
	return c.marshal(ts, co.value())
}

// CompileGIL compiles source as compile() does and returns marshal.dumps
// of the code object. An error is the exception of compile(), such as a
// SyntaxError, which py_compile reports and compileall skips. It needs the
// GIL. The warnings it issues go to the warnings module: pip ignores them
// (warnings.catch_warnings with the filter "ignore"), and so does the
// caller orochi.install around its call.
func (c *PycCompiler) CompileGIL(ts *ThreadState, source []byte, filename string) ([]byte, error) {
	if bytes.IndexByte(source, 0) >= 0 {
		return nil, errNullBytes
	}
	cf := _PyCompilerFlags_INIT()
	cf.CfFlags = PyCF_SOURCE_IS_UTF8
	co := Py_CompileStringObject(ts, source, PyUnicode_FromString(filename), Py_file_input, &cf, -1)
	if co.IsNULL() {
		return nil, pycError(ts)
	}
	return c.marshal(ts, co)
}

func (c *PycCompiler) marshal(ts *ThreadState, co Value) ([]byte, error) {
	data := PyMarshal_WriteObjectToString(ts, co, Py_MARSHAL_VERSION)
	if data.IsNULL() {
		return nil, pycError(ts)
	}
	return []byte(PyBytes_AS_STRING(data)), nil
}

// pycError returns the pending exception as an error, and clears it.
func pycError(ts *ThreadState) error {
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		return errors.New("compiling failed")
	}
	s := PyObject_Str(ts, exc)
	if s.IsNULL() {
		PyErr_Clear(ts)
		return errors.New(Py_TYPE(exc).TpName)
	}
	msg, _ := PyUnicode_AsGoString(s)
	return errors.New(Py_TYPE(exc).TpName + ": " + msg)
}

// TimestampPycHeader returns the header of a pyc file whose source has
// the modification time mtime and the size size
// (importlib._bootstrap_external._code_to_timestamp_pyc).
func TimestampPycHeader(mtime int64, size int64) []byte {
	h := make([]byte, 16)
	binary.LittleEndian.PutUint32(h[0:4], uint32(PYC_MAGIC_NUMBER_TOKEN))
	binary.LittleEndian.PutUint32(h[8:12], uint32(mtime))
	binary.LittleEndian.PutUint32(h[12:16], uint32(size))
	return h
}

// CheckedHashPycHeader returns the header of a checked hash-based pyc file
// of source (_code_to_hash_pyc(code, source_hash(source), checked=True)),
// which py_compile writes when SOURCE_DATE_EPOCH is set.
func CheckedHashPycHeader(source []byte) []byte {
	h := make([]byte, 16)
	binary.LittleEndian.PutUint32(h[0:4], uint32(PYC_MAGIC_NUMBER_TOKEN))
	binary.LittleEndian.PutUint32(h[4:8], 0b11)
	binary.LittleEndian.PutUint64(h[8:16], _Py_KeyedHash(uint64(PYC_MAGIC_NUMBER_TOKEN), string(source)))
	return h
}
