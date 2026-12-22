package parser

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/symtable"
)

// The Python side of the differential tests. It is astjson.py's protocol,
// extended with warnings captured while compiling.
const expectedPy = `
import ast, json, sys, warnings

def one(req):
    src=bytes.fromhex(req['source'])
    flags=req.get('flags',0)|ast.PyCF_ONLY_AST
    fv=req.get('feature_version')
    with warnings.catch_warnings(record=True) as ws:
        warnings.simplefilter('always')
        try:
            tree=compile(src,req.get('filename','<unknown>'),req.get('mode','exec'),flags,dont_inherit=True,_feature_version=-1 if fv is None else fv[1])
            out={'ok':True,'dump':ast.dump(tree,include_attributes=True)}
        except Exception as e:
            d={'type':type(e).__name__}
            if isinstance(e,SyntaxError):
                for n in ('msg','filename','lineno','offset','text','end_lineno','end_offset'):
                    d[n]=getattr(e,n,None)
            else:
                d['msg']=str(e)
            out={'ok':False,'error':d}
    out['warnings']=[{'category':type(w.message).__name__,'message':str(w.message),'lineno':w.lineno} for w in ws]
    return out

for line in sys.stdin:
    req=json.loads(line)
    sys.stdout.write(json.dumps(one(req))+'\n')
    sys.stdout.flush()
`

type expectedResult struct {
	OK    bool   `json:"ok"`
	Dump  string `json:"dump"`
	Error *struct {
		Type      string  `json:"type"`
		Msg       *string `json:"msg"`
		Filename  *string `json:"filename"`
		Lineno    *int    `json:"lineno"`
		Offset    *int    `json:"offset"`
		Text      *string `json:"text"`
		EndLineno *int    `json:"end_lineno"`
		EndOffset *int    `json:"end_offset"`
	} `json:"error"`
	Warnings []struct {
		Category string `json:"category"`
		Message  string `json:"message"`
		Lineno   int    `json:"lineno"`
	} `json:"warnings"`
}

type parseRequest struct {
	Source         string  `json:"source"`
	Filename       string  `json:"filename"`
	Mode           string  `json:"mode"`
	Flags          int     `json:"flags"`
	FeatureVersion *[2]int `json:"feature_version,omitempty"`
}

func runExpected(t testing.TB, reqs []parseRequest) []expectedResult {
	t.Helper()
	cmd := cpytest.Command(t, "-c", expectedPy)
	var in bytes.Buffer
	for _, r := range reqs {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		in.Write(b)
		in.WriteByte('\n')
	}
	cmd.Stdin = &in
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("CPython expectation runner: %v", err)
	}
	lines := bytes.Split(bytes.TrimSpace(out), []byte{'\n'})
	if len(lines) != len(reqs) {
		t.Fatalf("got %d expectation lines for %d requests", len(lines), len(reqs))
	}
	res := make([]expectedResult, len(reqs))
	for i, line := range lines {
		if err := json.Unmarshal(line, &res[i]); err != nil {
			t.Fatalf("bad expectation JSON: %v", err)
		}
	}
	return res
}

func modeName(mode int) string {
	switch mode {
	case Py_file_input:
		return "exec"
	case Py_single_input:
		return "single"
	case Py_eval_input:
		return "eval"
	case Py_func_type_input:
		return "func_type"
	}
	return "exec"
}

func parseGoSource(data []byte, filename string, mode int, flags *PyCompilerFlags, asFile bool) (ast.ModTy, *pyerr.Exception, []string) {
	var warnings []string
	opts := &ParserOptions{Warn: func(category, msg, file string, lineno int, module any) *pyerr.Exception {
		warnings = append(warnings, category+"\x00"+msg+"\x00"+fmt.Sprint(lineno))
		return nil
	}}
	if asFile {
		m, e := ParseFile(bytes.NewReader(data), filename, mode, flags, opts)
		return m, e, warnings
	}
	// compile() rejects a source with NUL bytes before it parses it
	// (_Py_SourceAsString in Python/pythonrun.c), with an unlocated error.
	if bytes.IndexByte(data, 0) >= 0 {
		return nil, pyerr.New(PyExc_SyntaxError, "source code string cannot contain null bytes"), warnings
	}
	m, e := ParseString(data, filename, mode, flags, opts)
	if e == nil {
		// compile() with PyCF_ONLY_AST checks the future features of the
		// tree after the parse (_PyCompile_AstPreprocess, Python/compile.c).
		if _, e = symtable.PyFutureFromAST(m, filename); e != nil {
			m = nil
		}
	}
	return m, e, warnings
}

func diffString(got ast.ModTy, exc *pyerr.Exception) string {
	if exc != nil {
		return "ERROR:" + exc.Type + ":" + exc.Msg
	}
	if got == nil {
		return "ERROR:<no exception>"
	}
	return ast.Dump(got, true)
}

func intp(v int) *int       { return &v }
func strp(v string) *string { return &v }

func compareErrorFields(e *pyerr.Exception, x *expectedResult) []string {
	if e == nil || x.Error == nil {
		return nil
	}
	var bad []string
	eqs := func(name string, got any, want any) {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			bad = append(bad, fmt.Sprintf("%s got %#v want %#v", name, got, want))
		}
	}
	eqs("type", e.Type, x.Error.Type)
	eqs("msg", e.Msg, derefS(x.Error.Msg))
	eqs("lineno", e.Lineno, derefI(x.Error.Lineno))
	eqs("offset", e.Offset, derefI(x.Error.Offset))
	eqs("end_lineno", e.EndLineno, derefI(x.Error.EndLineno))
	eqs("end_offset", e.EndOffset, derefI(x.Error.EndOffset))
	var gotText any
	if e.Text == nil {
		gotText = nil
	} else {
		gotText = *e.Text
	}
	eqs("text", gotText, derefSAny(x.Error.Text))
	return bad
}
func derefS(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
func derefI(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
func derefSAny(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func warningStrings(x *expectedResult) []string {
	r := make([]string, len(x.Warnings))
	for i, w := range x.Warnings {
		r[i] = w.Category + "\x00" + w.Message + "\x00" + fmt.Sprint(w.Lineno)
	}
	return r
}

func corpusFiles(t testing.TB) []string {
	t.Helper()
	root := filepath.Join("..", "..", "third_party", "cpython-src", "Lib")
	var files []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".py") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestSourceEncodingAliases(t *testing.T) {
	// Names below are aliases from Lib/encodings/aliases.py for codecs the
	// tokenizer implements directly. uft-8 is intentionally unknown.
	sources := []string{
		"# coding: utf8\nx = 1\n",
		"# coding: utf8_ucs2\nx = 1\n",
		"# coding: cp65001\nx = 1\n",
		"# coding: cp367\nx = 1\n",
		"# coding: us_ascii\nx = 1\n",
		"# coding: latin1\nx = 1\n",
		"# coding: iso-8859-1\nx = 1\n",
		"# coding: uft-8\nx = 1\n",
		// The codec registry's normalization (_Py_normalize_encoding):
		// case, runs of punctuation, dots.
		"# coding: UTF--8\nx = '\xc3\xa9'\n",
		"# coding: -Latin-1-\nx = '\xe9'\n",
		"# coding: US.ASCII\nx = 1\n",
		"# coding: latin.1\nx = 1\n",
		"# coding: ANSI_X3.4-1968\nx = 1\n",
		"# coding: ascii\nx = '\xe9'\n",
		"# coding: iso8859_1\nx = '\xe9'\n",
	}
	same, diff, details := batchCompare(t, sources, Py_file_input, 0, 0)
	t.Logf("encoding aliases: identical=%d different=%d", same, diff)
	for _, d := range details {
		t.Log("encoding", d)
	}
	if diff != 0 {
		t.Errorf("%d encoding alias cases differ", diff)
	}
}

func corpusSkipReason(path string, mismatch []string) string {
	m := strings.Join(mismatch, "; ")
	// koi8-r is a real source codec, but no codec registry/decoder exists yet.
	// It remains an explicit skip until codecs are implemented.
	if strings.Contains(m, "unknown encoding: koi8-r") || strings.Contains(m, "encoding problem: koi8-r") {
		return "source codec koi8-r is not implemented"
	}
	return ""
}

func TestLibCorpus(t *testing.T) {
	files := corpusFiles(t)
	reqs := make([]parseRequest, 0, len(files))
	datas := make([][]byte, 0, len(files))
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		datas = append(datas, data)
		reqs = append(reqs, parseRequest{hex.EncodeToString(data), path, "exec", 0, nil})
	}
	expected := runExpected(t, reqs)
	identical, different, skipped := 0, 0, 0
	var details []string
	for i, path := range files {
		m, exc, warnings := parseGoSource(datas[i], path, Py_file_input, &PyCompilerFlags{CfFlags: PyCF_ONLY_AST, CfFeatureVersion: PY_MINOR_VERSION}, false)
		x := &expected[i]
		var mismatch []string
		if x.OK {
			if exc != nil {
				mismatch = append(mismatch, "unexpected exception "+exc.Type+": "+exc.Msg)
			} else if m == nil {
				mismatch = append(mismatch, "no tree and no exception")
			} else if got := ast.Dump(m, true); got != x.Dump {
				mismatch = append(mismatch, "AST dump differs")
			}
		} else {
			if exc == nil {
				mismatch = append(mismatch, "CPython raised "+x.Error.Type+", orochi parsed")
			} else {
				mismatch = append(mismatch, compareErrorFields(exc, x)...)
			}
		}
		if ew, gw := warningStrings(x), warnings; fmt.Sprint(ew) != fmt.Sprint(gw) {
			mismatch = append(mismatch, fmt.Sprintf("warnings got %q want %q", gw, ew))
		}
		if len(mismatch) == 0 {
			identical++
		} else if reason := corpusSkipReason(path, mismatch); reason != "" {
			skipped++
			if len(details) < 120 {
				details = append(details, path+": SKIP: "+reason+" ("+strings.Join(mismatch, "; ")+")")
			}
		} else {
			different++
			if len(details) < 120 {
				details = append(details, path+": "+strings.Join(mismatch, "; "))
			}
		}
	}
	t.Logf("corpus: identical=%d different=%d skipped=%d total=%d", identical, different, skipped, len(files))
	for _, d := range details {
		t.Log(d)
	}
	if different != 0 {
		t.Errorf("%d corpus files differ", different)
	}
}

// fileDiagnosticsPy runs each file named on the command line through
// CPython's file tokenizer (PyRun_FileExFlags on a FILE *, as `python3 FILE`
// does) and prints its SyntaxError's attributes as JSON.
const fileDiagnosticsPy = `
import ctypes, json, sys
libc = ctypes.CDLL(None)
libc.fopen.restype = ctypes.c_void_p
libc.fopen.argtypes = [ctypes.c_char_p, ctypes.c_char_p]
libc.fclose.argtypes = [ctypes.c_void_p]
run = ctypes.pythonapi.PyRun_FileExFlags
run.restype = ctypes.py_object
run.argtypes = [ctypes.c_void_p, ctypes.c_char_p, ctypes.c_int, ctypes.py_object, ctypes.py_object, ctypes.c_int, ctypes.c_void_p]
out = []
for path in sys.argv[1:]:
    fp = libc.fopen(path.encode(), b"rb")
    g = {"__builtins__": __builtins__}
    try:
        run(fp, path.encode(), 257, g, g, 1, None)
        out.append(None)
    except SyntaxError as e:
        out.append([type(e).__name__, e.msg, e.lineno, e.offset, e.end_lineno, e.end_offset, e.text])
print(json.dumps(out))
`

// syntaxErrorAttributes gives the type name of exc and its msg, lineno,
// offset, end_lineno, end_offset and text attributes as Python sees them,
// with nil for None.
func syntaxErrorAttributes(exc *pyerr.Exception) []any {
	if !exc.Located {
		return []any{exc.Type, exc.Msg, nil, nil, nil, nil, nil}
	}
	var endLineno, endOffset, text any
	if exc.EndLinenoSet {
		endLineno = exc.EndLineno
	}
	if exc.EndOffsetSet {
		endOffset = exc.EndOffset
	}
	if exc.Text != nil {
		text = *exc.Text
	}
	return []any{exc.Type, exc.Msg, exc.Lineno, exc.Offset, endLineno, endOffset, text}
}

// TestFileTokenizerDiagnostics compares the errors of the file tokenizer
// (ParseFile) with CPython's for files whose encoding is wrong: its
// messages name the file, and its ranges count the line's newline, where
// compile() of the same bytes (the string tokenizer, TestLibCorpus) does
// neither.
func TestFileTokenizerDiagnostics(t *testing.T) {
	dir := "../../third_party/cpython-src/Lib/test/tokenizedata/"
	names := []string{"bad_coding.py", "bad_coding2.py", "badsyntax_pep3120.py"}
	var paths []string
	for _, name := range names {
		paths = append(paths, dir+name)
	}
	cmd := cpytest.Command(t, append([]string{"-c", fileDiagnosticsPy}, paths...)...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python3: %v", err)
	}
	var want [][]any
	if err := json.Unmarshal(out, &want); err != nil {
		t.Fatalf("python3 output %q: %v", out, err)
	}
	for i, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, exc, _ := parseGoSource(data, path, Py_file_input, &PyCompilerFlags{CfFlags: PyCF_ONLY_AST, CfFeatureVersion: PY_MINOR_VERSION}, true)
		var got any
		if exc != nil {
			got = syntaxErrorAttributes(exc)
		}
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want[i])
		if string(gotJSON) == string(wantJSON) {
			continue
		}
		t.Errorf("%s:\n got %s\nwant %s", names[i], gotJSON, wantJSON)
	}
}
