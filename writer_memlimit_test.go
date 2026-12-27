package orochi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// writerPrograms make a str piece by piece that passes the memory limit: the
// setup, for which there is no limit, and the program, which raises
// MemoryError.
var writerPrograms = []struct{ name, setup, src string }{
	{"json of ints", "import json; a = [1] * 10**6", "json.dumps([a] * 200)"},
	{"json of large ints", "import json; a = [2**70] * 10**6", "json.dumps([a] * 50)"},
	{"repr of a list", "a = [1] * 10**6", "repr([a] * 200)"},
	{"repr of bytes", "a = bytes(20 << 20)", "repr(a)"},
	{"message with an attribute", "a = 'x' * (100 << 20)", "getattr(object(), a)"},
	{"message with a keyword", "a = 'x' * (100 << 20)", "(lambda: 0)(**{a: 1})"},
	{"% with ints", "a, b = '%90d' * 10**6, (1,) * 10**6", "a % b"},
	{"% with floats", "a, b = '%90f' * 10**6, (1.5,) * 10**6", "a % b"},
	{"format of ints", "a, b = '{:90d}' * 10**6, (1,) * 10**6", "a.format(*b)"},
	{"format of floats", "a, b = '{:90}' * 10**6, (1.5,) * 10**6", "a.format(*b)"},
	{"format of complex", "a, b = '{:90}' * 10**6, (1j,) * 10**6", "a.format(*b)"},
	{"% with strs", "a, b = '%s,' * 10**6, ('x' * 90,) * 10**6", "a % b"},
	{"% with a long str", "a = 'x' * (100 << 20)", "'<%s>' % a"},
	{"% with the repr of a long str", "a = 'x' * (100 << 20)", "'<%r>' % (a,)"},
	{"% with a long format", "a = 'x' * (100 << 20) + '%d'", "a % 1"},
	{"% of bytes", "a, b = b'%s,' * 10**6, (b'x' * 90,) * 10**6", "a % b"},
	{"format of strs", "a, b = '{},' * 10**6, ('x' * 90,) * 10**6", "a.format(*b)"},
	{"format of strs with a width", "a, b = '{:90}' * 10**6, ('x',) * 10**6", "a.format(*b)"},
	{"format of a long str", "a = 'x' * (100 << 20)", "'<{}>'.format(a)"},
	{"format with a long spec of a long str", "a = 'x' * (100 << 20)", "'<{:9}>'.format(a)"},
	{"f-string", "a = 'x' * (50 << 20)", "f'{a}, {a}'"},
	{"f-string with an int", "a = 'x' * (100 << 20)", "f'{a}{1}'"},
	{"f-string with wide characters", "a, b = 'x' * (50 << 20), '\\u3042'", "f'{a}{b}'"},
	{"join", "a = ['x' * 90] * 10**6", "','.join(a)"},
	{"join of a deque", "import collections; a = collections.deque(['x' * 90] * 10**6)", "','.join(a)"},
	{"join of a str", "a = 'x' * (20 << 20)", "', '.join(a)"},
	{"join of bytes", "a = [b'x' * 90] * 10**6", "b','.join(a)"},
	{"split", "a = 'x' * (50 << 20) + ',' + 'x' * (50 << 20)", "a.split(',')"},
	{"split at a long separator", "a = 'x' * (50 << 20) + '<>' + 'x' * (50 << 20)", "a.split('<>')"},
	{"split at whitespace", "a = 'x' * (50 << 20) + ' ' + 'x' * (50 << 20)", "a.split()"},
	{"split into short pieces", "a = 'xyz ' * (10 << 20)", "a.split()"},
	{"rsplit", "a = 'x' * (50 << 20) + ',' + 'x' * (50 << 20)", "a.rsplit(',')"},
	{"rsplit at whitespace", "a = 'x' * (50 << 20) + ' ' + 'x' * (50 << 20)", "a.rsplit()"},
	{"splitlines", "a = 'x' * (50 << 20) + '\\n' + 'x' * (50 << 20)", "a.splitlines()"},
	{"replace", "a = 'ab' * (5 << 20)", "a.replace('ab', 'c' * 20)"},
	{"replace of one character by one", "a = 'x' * (100 << 20)", "a.replace('x', 'y')"},
	{"replace of one character by more", "a = 'x' * (10 << 20)", "a.replace('x', 'yyyyyyyyyy')"},
	{"replace in bytes", "a = b'ab' * (5 << 20)", "a.replace(b'ab', b'c' * 20)"},
	{"upper", "a = 'x' * (100 << 20)", "a.upper()"},
	{"translate", "a = 'x' * (100 << 20)", "a.translate({120: 'y'})"},
	{"repetition of a character", "a = 100 << 20", "'x' * a"},
	{"repetition", "a = 50 << 20", "'xy' * a"},
	{"concatenation", "a = 'x' * (50 << 20)", "a + a"},
	{"concatenation of bytes", "a = b'x' * (50 << 20)", "a + a"},
	{"list of a str", "a = 'x' * (20 << 20)", "list(a)"},
	{"tuple of a str", "a = 'x' * (20 << 20)", "tuple(a)"},
	{"list of a deque", "import collections; a = collections.deque([None]) * (10 << 20)", "list(a)"},
	{"list extended by a deque", "import collections; a = collections.deque([None]) * (10 << 20)", "[].extend(a)"},
	{"decoder of UTF-8", "a = 'x\\xe9'.encode() * (40 << 20)", "a.decode()"},
	{"decoder of UTF-8 with wide characters", "a = 'x\\u3042'.encode() * (20 << 20)", "a.decode()"},
	{"decoder of UTF-8 that replaces", "a = b'\\xff' * (40 << 20)", "a.decode('utf-8', 'replace')"},
	{"decoder of UTF-8 that escapes", "a = b'\\xff' * (10 << 20)", "a.decode('utf-8', 'backslashreplace')"},
	{"decoder of ASCII that replaces", "a = b'\\xff' * (40 << 20)", "a.decode('ascii', 'replace')"},
	{"encoder of UTF-8", "a = '\\xe9' * (40 << 20)", "a.encode()"},
	{"encoder of UTF-8 that replaces", "a = '\\ud800' * (10 << 20)", "a.encode('utf-8', 'namereplace')"},
	{"encoder of UTF-7", "a = 'x' * (100 << 20)", "a.encode('utf-7')"},
	{"encoder of UTF-7 with wide characters", "a = 'x\\u3042' * (20 << 20)", "a.encode('utf-7')"},
	{"encoder of UTF-16", "a = 'x' * (100 << 20)", "a.encode('utf-16')"},
	{"encoder of UTF-16 with a handler", "import codecs; codecs.register_error('long', lambda e, b=b'xy' * (70 << 20): (b, e.end)); a = '\\ud800'", "a.encode('utf-16-le', 'long')"},
	{"encoder of UTF-32", "a = 'x' * (50 << 20)", "a.encode('utf-32')"},
	{"encoder of UTF-32 with a handler", "import codecs; codecs.register_error('long', lambda e, b=b'wxyz' * (35 << 20): (b, e.end)); a = '\\ud800'", "a.encode('utf-32-le', 'long')"},
	{"encoder of escapes", "a = 'x' * (100 << 20)", "a.encode('unicode_escape')"},
	{"encoder of escapes of wide characters", "a = '\\u3042' * (20 << 20)", "a.encode('unicode_escape')"},
	{"encoder of raw escapes", "a = '\\u3042' * (20 << 20)", "a.encode('raw_unicode_escape')"},
	{"encoder of UTF-8 that escapes", "a = '\\ud800' * (50 << 20)", "a.encode('utf-8', 'backslashreplace')"},
	{"encoder of ASCII that replaces", "a = '\\u3042' * (100 << 20)", "a.encode('ascii', 'replace')"},
	{"encoder of ASCII that escapes", "a = '\\u3042' * (20 << 20)", "a.encode('ascii', 'backslashreplace')"},
	{"encoder of ASCII with references", "a = '\\u3042' * (20 << 20)", "a.encode('ascii', 'xmlcharrefreplace')"},
	{"encoder of ASCII with a handler", "import codecs; codecs.register_error('long', lambda e, b=b'x' * (140 << 20): (b, e.end)); a = '\\xe9'", "a.encode('ascii', 'long')"},
	{"encoder with a table", "a = 'x' * (100 << 20)", "a.encode('cp1252')"},
	{"encoder with a table and references", "a = '\\u3042' * (10 << 20)", "a.encode('cp1252', 'xmlcharrefreplace')"},
	{"encoder of GBK", "a = '\\u4e00' * (40 << 20)", "a.encode('gbk')"},
	{"encoder of GBK with a handler", "import codecs; codecs.register_error('long', lambda e, b=b'x' * (140 << 20): (b, e.end)); a = '\\ud800'", "a.encode('gbk', 'long')"},
	{"escape_encode", "import codecs; a = b'x' * (40 << 20)", "codecs.escape_encode(a)"},
	{"decoder of a bytearray", "import codecs; a = bytearray(100 << 20)", "codecs.latin_1_decode(a)"},
	{"readbuffer_encode", "import codecs; a = bytearray(100 << 20)", "codecs.readbuffer_encode(a)"},
	{"name of a codec", "import codecs; a = 'x' * (100 << 20)", "codecs.lookup(a)"},
	{"escapes of an error", "import codecs; a = UnicodeEncodeError('ascii', '\\u3042' * (20 << 20), 0, 20 << 20, 'reason')", "codecs.backslashreplace_errors(a)"},
	{"escapes of an error of a decoder", "import codecs; a = UnicodeDecodeError('ascii', b'\\xff' * (20 << 20), 0, 20 << 20, 'reason')", "codecs.backslashreplace_errors(a)"},
	{"names of an error", "import codecs; a = UnicodeEncodeError('ascii', '\\u3042' * (5 << 20), 0, 5 << 20, 'reason')", "codecs.namereplace_errors(a)"},
	{"surrogates of an error", "import codecs; a = UnicodeEncodeError('utf-8', '\\ud800' * (50 << 20), 0, 50 << 20, 'reason')", "codecs.lookup_error('surrogatepass')(a)"},
	{"surrogates of an error that are bytes", "import codecs; a = UnicodeEncodeError('utf-8', '\\udc80' * (100 << 20), 0, 100 << 20, 'reason')", "codecs.lookup_error('surrogateescape')(a)"},
	{"base64", "import binascii; a = bytes(60 << 20)", "binascii.b2a_base64(a)"},
	{"re.sub of each character", "import re; a = 'x' * (20 << 20)", "re.sub('x', '', a)"},
	{"re.sub of each wide character", "import re; a = '\u3042' * (20 << 20)", "re.sub('\u3042', '', a)"},
	{"re.sub with a longer str", "import re; a = 'x' * (5 << 20)", "re.sub('x', 'yyyyyyyyyyyyyyyyyyyy', a)"},
	{"re.sub with a template", "import re; a = 'x' * (5 << 20)", "re.sub('(x)', r'\\1yyyyyyyyyy', a)"},
	{"re.sub with a function", "import re; a = 'x' * (5 << 20)", "re.sub('x', lambda m: 'yyyyyyyyyyyyyyyyyyyy', a)"},
	{"re.sub in bytes", "import re; a = b'x' * (20 << 20)", "re.sub(b'x', b'', a)"},
	{"pickle of a long str at protocol 0", "import pickle; a = '\u3042' * (20 << 20)", "pickle.dumps(a, 0)"},
	{"pickle of many objects", "import pickle; a = [[] for i in range(10**6)]; a = a + [(i,) for i in range(10**6)]", "pickle.dumps(a)"},
	{"items of a pickle", "a = b']' + b'(' + b'N' * (20 << 20) + b'e.'; import pickle", "pickle.loads(a)"},
	{"marks of a pickle", "a = b'(' * (20 << 20) + b'.'; import pickle", "pickle.loads(a)"},
	{"objects of a pickle", "a = b'(' + b']' * (10 << 20) + b't.'; import pickle", "pickle.loads(a)"},
	{"escaped str of a pickle", "a = b'V' + b'x' * (100 << 20) + b'\\n.'; import pickle", "pickle.loads(a)"},
	{"quoted str of a pickle", "a = b\"S'\" + b'x' * (100 << 20) + b\"'\\n.\"; import pickle", "pickle.loads(a)"},
	{"dict of a pickle", "import struct; a = b'}(' + b''.join([b'J' + struct.pack('<i', i) + b'N' for i in range(2 << 20)]) + b'u.'; import pickle", "pickle.loads(a)"},
	{"set of a pickle", "import struct; a = b'\\x8f(' + b''.join([b'J' + struct.pack('<i', i) for i in range(2 << 20)]) + b'\\x90.'; import pickle", "pickle.loads(a)"},
	{"marshal of floats", "import marshal; a = [1.5] * 10**7", "marshal.dumps(a, 2)"},
	{"marshal of different ints", "import marshal; a = list(range(3 * 10**6))", "marshal.dumps(a)"},
	{"marshal of small tuples", "import marshal; a = [[[(i, j, k) for i in range(100)] for j in range(100)] for k in range(200)]", "marshal.dumps(a)"},
	{"marshal of a dict", "import marshal; a = dict.fromkeys(range(2 * 10**6))", "marshal.dumps(a)"},
	{"marshal of a set", "import marshal; a = set(range(2 * 10**6))", "marshal.dumps(a, 2)"},
	{"marshal of a long str", "import marshal; a = 'x' * (100 << 20)", "marshal.dumps(a)"},
	{"marshal of a long wide str", "import marshal; a = '\u3042' * (40 << 20)", "marshal.dumps(a)"},
	{"marshal of a bytearray", "import marshal; a = bytearray(100 << 20)", "marshal.dumps(a)"},
	{"marshal of a large int", "import marshal; a = 1 << (800 << 20)", "marshal.dumps(a)"},
	{"tuple of marshal", "import marshal; a = marshal.dumps((None,) * (10 << 20))", "marshal.loads(a)"},
	{"list of marshal", "import marshal; a = marshal.dumps([None] * (10 << 20))", "marshal.loads(a)"},
	{"small dicts of marshal", "import marshal; a = marshal.dumps(((({},) * 100,) * 100,) * 200, 2)", "marshal.loads(a)"},
	{"tuples of marshal that claim a size", "import marshal; a = b'(\\x00\\x00\\x40\\x00' * 20 + b'N' * (4 << 20)", "marshal.loads(a)"},
	{"long str of marshal", "import marshal; a = marshal.dumps('x' * (100 << 20))", "marshal.loads(a)"},
	{"long bytes of marshal", "import marshal; a = marshal.dumps(b'x' * (100 << 20))", "marshal.loads(a)"},
	{"large int of marshal", "import marshal; a = marshal.dumps(1 << (800 << 20))", "marshal.loads(a)"},
	{"bytearray with marshal data", "import marshal; a = bytearray(100 << 20)", "marshal.loads(a)"},
	{"file with marshal data", "import io, marshal; a = io.BytesIO(marshal.dumps(b'x' * (100 << 20)))", "marshal.load(a)"},
	{"json of strs", "import json; a = ['x' * 90] * 10**6", "json.dumps(a)"},
	{"json of a str with escapes", "import json; a = '\\n' * (50 << 20)", "json.dumps(a)"},
	{"str of json with escapes", "import json; a = '\"' + 'xxxxxxxx\\\\n' * (10 << 20) + '\"'", "json.loads(a)"},
	{"objects of json", "import json; a = '[' + ('[' + '{\"a\": 1},' * 1000 + '0],') * 2000 + '0]'", "json.loads(a)"},
	{"arrays of json", "import json; a = '[' + ('[' + '[1],' * 1000 + '0],') * 4000 + '0]'", "json.loads(a)"},
	{"long number of json", "import json; a = '[\"\\u3042\", 1.' + '1' * (50 << 20) + ']'", "json.loads(a)"},
	{"row of csv", "import csv; a = ['x' * 90] * 10**6; w = csv.writer(type('W', (), {'write': lambda self, s: None})())", "w.writerow(a)"},
	{"field of csv", "import csv; csv.field_size_limit(1 << 40); a = ['x' * (50 << 20)]", "list(csv.reader(a))"},
	{"pickle of ints", "import pickle; a = [2**60] * (10 << 20)", "pickle.dumps(a)"},
	{"incremental decoder", "import codecs; a = b'\\xb0\\xa1' * (40 << 20); d = codecs.getincrementaldecoder('euc_kr')()", "d.decode(a)"},
	{"stream reader", "import codecs, io; a = io.BytesIO(b'\\xb0\\xa1' * (40 << 20)); r = codecs.getreader('euc_kr')(a)", "r.read()"},
	{"decoder that replaces", "a = b'\\xff' * (40 << 20)", "a.decode('euc_kr', 'replace')"},
}

// writerGarbage has the programs of writerPrograms that make more garbage than
// the others, buffers that grew or small objects, with the most MiB that each
// may allocate in all.
var writerGarbage = map[string]uint64{
	"json of ints":                   250,
	"repr of a list":                 250,
	"% with ints":                    250,
	"% with floats":                  250,
	"% with strs":                    250,
	"re.sub with a function":         250,
	"marshal of floats":              250,
	"list of marshal":                250,
	"decoder of UTF-8 that escapes":  1000,
	"encoder of UTF-8 that replaces": 1000,
}

func init() {
	for _, codec := range []string{
		"gb2312", "gbk", "gb18030", "hz",
		"big5", "cp950", "big5hkscs",
		"euc_kr", "cp949", "johab",
		"euc_jp", "shift_jis", "cp932", "euc_jis_2004", "euc_jisx0213", "shift_jis_2004", "shift_jisx0213",
		"iso2022_jp", "iso2022_jp_1", "iso2022_jp_2", "iso2022_jp_2004", "iso2022_jp_3", "iso2022_jp_ext", "iso2022_kr",
	} {
		// U+4E00 is in all of them.
		writerPrograms = append(writerPrograms, struct{ name, setup, src string }{
			codec, "a = ('\\u4e00' * 1000).encode('" + codec + "') * (40 << 10)", "a.decode('" + codec + "')"})
	}
	writerPrograms = append(writerPrograms, struct{ name, setup, src string }{
		"gb18030 past the BMP", "a = '\\U00020000'.encode('gb18030') * (20 << 20)", "a.decode('gb18030')"})
}

// TestMemoryLimitOfWriters checks that a str that is made piece by piece raises
// MemoryError when it passes the memory limit, before the memory is taken and
// not at the first look at the limit after it: a program that allocates
// much more than the limit has not asked. Each program runs in a process of its
// own.
func TestMemoryLimitOfWriters(t *testing.T) {
	if testing.Short() {
		t.Skip("runs processes")
	}
	for _, test := range writerPrograms {
		t.Run(test.name, func(t *testing.T) {
			cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestMemoryLimitOfWritersChild$", "-test.v", "-test.timeout=60s")
			cmd.Env = append(os.Environ(), "OROCHI_WRITER_CHILD="+test.name)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("the process ended with %v:\n%.1500s", err, out)
			}
			_, after, _ := strings.Cut(string(out), "RESULT ")
			if got, _, _ := strings.Cut(after, "\n"); got != "MemoryError" {
				t.Errorf("the program ended with %.300q, want MemoryError", got)
			}
			most := writerGarbage[test.name]
			if most == 0 {
				most = 120
			}
			var mib uint64
			_, after, _ = strings.Cut(after, "ALLOCATED ")
			if _, err := fmt.Sscan(after, &mib); err != nil {
				t.Fatal(err)
			}
			t.Logf("MIB %d", mib)
			if mib > most {
				t.Errorf("the program allocated %d MiB, want at most %d", mib, most)
			}
		})
	}
}

// TestMemoryLimitOfWritersChild is the process of TestMemoryLimitOfWriters.
func TestMemoryLimitOfWritersChild(t *testing.T) {
	name := os.Getenv("OROCHI_WRITER_CHILD")
	if name == "" {
		t.Skip("runs in the processes of another test")
	}
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	for _, test := range writerPrograms {
		if test.name != name {
			continue
		}
		if err := it.Exec(context.Background(), test.setup); err != nil {
			t.Fatal(err)
		}
		// The memory that the setup has let go would count as the program's.
		debug.FreeOSMemory()
		setTestMemoryLimit(t, 32<<20)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		err := it.Exec(context.Background(), test.src)
		runtime.ReadMemStats(&after)
		result := fmt.Sprint(err)
		if exc := (*Exception)(nil); errors.As(err, &exc) {
			result = exc.Type
		}
		fmt.Printf("RESULT %.200s\nALLOCATED %d\n", result, (after.TotalAlloc-before.TotalAlloc)>>20)
	}
}
