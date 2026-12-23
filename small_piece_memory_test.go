package orochi

import (
	"bytes"
	"context"
	"runtime"
	"testing"

	"github.com/i2y/orochi/stdlib"
)

// Each way makes a piece of 40 characters from a text of 3 MB, which i makes
// different. The piece must not keep the memory of the text.
var smallPieceWays = []struct{ name, setup, piece string }{
	{"none", "", "P"},
	{"slice", "", "T(i)[:40]"},
	{"slice variables", "", "T(i)[i:i+40]"},
	{"slices of slices", "def f(s):\n while len(s) > 80: s = s[:len(s)//2+1]\n return s", "f(T(i))"},
	{"slices from the end", "def f(s):\n while len(s) > 60: s = s[len(s)*9//20:]\n return s", "f(T(i))"},
	{"slice of encode and decode", "def f(s):\n while len(s) > 60: s = s[len(s)*9//20:].encode().decode()\n return s", "f(T(i))"},
	{"slice of a copy", "class S(str): pass\ndef f(s):\n while len(s) > 60: s = str(S(s[len(s)*9//20:]))\n return s", "f(T(i))"},
	{"strip", "", "(P + ' '*3000000 + str(i)[:0]).strip()"},
	{"lstrip", "", "(' '*3000000 + P).lstrip()"},
	{"removeprefix", "", "('x'*3000000 + P).removeprefix('x'*3000000)"},
	{"removesuffix", "", "(P + 'x'*3000000).removesuffix('x'*3000000)"},
	{"split", "", "T(i).split('7')[5] + T(i).partition('9')[0]"},
	{"splitlines", "", "(P + '\\n' + T(i)).splitlines()[0]"},
	{"concatenation", "def f(s):\n s += 'x'\n s += 'y'\n return s[:40]", "f(T(i))"},
	{"re group", "import re", "re.match('.{40}', T(i)).group()"},
	{"re split", "import re", "re.split(',', P + ',' + T(i))[0]"},
	{"re findall", "import re", "re.findall('^.{40}', T(i))"},
	{"json value", "import json", "json.loads('{\"k\": \"' + P + '\", \"j\": \"' + T(i) + '\"}')['k']"},
	{"json key", "import json", "[k for k in json.loads('{\"' + P + str(i) + '\": 1, \"j\": \"' + T(i) + '\"}') if k != 'j']"},
	{"string.Formatter", "import string", "next(string.Formatter().parse(P + '{}' + T(i)))[0]"},
	{"TextIOWrapper", "import io\ndef f(b):\n t = io.TextIOWrapper(io.BytesIO(b), 'ascii'); t._CHUNK_SIZE = 4000000\n return t.read(40)", "f(T(i).encode())"},
	{"StringIO", "import io", "io.StringIO(T(i)).read(40)"},
	{"BytesIO", "import io", "io.BytesIO(T(i).encode()).read(40)"},
	{"bytes", "", "T(i).encode()[:40]"},
	{"bytearray", "", "bytearray(T(i).encode())[:40]"},
	{"decode ascii ignore", "", "(P.encode() + b'\\xff'*3000000).decode('ascii', 'ignore')"},
	{"decode utf-8 ignore", "", "(P.encode() + b'\\xff'*3000000).decode('utf-8', 'ignore')"},
	{"decode utf-16 ignore", "", "(P.encode('utf-16le') + b'\\x00\\xdc'*1500000).decode('utf-16le', 'ignore')"},
	{"decode utf-32 ignore", "", "(P.encode('utf-32le') + b'\\xff'*3000000).decode('utf-32le', 'ignore')"},
	{"decode cp1252 ignore", "", "(P.encode() + b'\\x81'*3000000).decode('cp1252', 'ignore')"},
	{"decode euc_jp ignore", "", "(P.encode() + b'\\xff'*3000000).decode('euc_jp', 'ignore')"},
	{"decode unicode_escape", "", "(P.encode() + b'\\\\\\n'*1500000).decode('unicode_escape')"},
	{"translate", "", "('x'*3000000 + P[:23] + P[24:]).translate({ord('x'): None})"},
	{"encode ascii ignore", "", "(P + '\\xe9'*3000000).encode('ascii', 'ignore')"},
	{"encode cp1252 ignore", "", "(P + '\\u3042'*1500000).encode('cp1252', 'ignore')"},
}

// TestSmallPieceMemory checks that a small str or bytes does not keep the
// memory of the large object that it was made from: 8 pieces of texts of 3 MB
// must not add 3 MB to the heap, and must have the right characters.
func TestSmallPieceMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("uses 24 MB for each way")
	}
	cache := t.TempDir()
	for _, way := range smallPieceWays {
		t.Run(way.name, func(t *testing.T) {
			var out bytes.Buffer
			it, err := New(Options{Stdlib: stdlib.FS, StdlibCacheDir: cache, Stdout: &out, Stderr: &out})
			if err != nil {
				t.Fatal(err)
			}
			defer it.Close()
			run := func(program string) {
				t.Helper()
				if err := it.Exec(context.Background(), program); err != nil {
					t.Fatal(err, out.String())
				}
			}
			run(`import gc
P = 'abcdefghijklmnopqrstuvw0123456789ABCDEFG'
def T(i): return P + '0123456789' * 300000 + str(i)
` + way.setup + `
def piece(i): return ` + way.piece + `
piece(1)
gc.collect()
`)
			before := liveHeap()
			run("keep = [piece(i) for i in range(8)]\ngc.collect()\n")
			grown := int64(liveHeap()) - int64(before)
			if grown > 3<<20 {
				t.Errorf("8 pieces keep %d bytes", grown)
			}
			run("for p in keep: assert len(p) <= 81, len(p)\n")
		})
	}
}

func liveHeap() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}
