package orochi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"testing"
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
	{"pickle of a long str at protocol 0", "import pickle; a = '\u3042' * (20 << 20)", "pickle.dumps(a, 0)"},
	{"pickle of many objects", "import pickle; a = [[] for i in range(10**6)]; a = a + [(i,) for i in range(10**6)]", "pickle.dumps(a)"},
	{"items of a pickle", "a = b']' + b'(' + b'N' * (20 << 20) + b'e.'; import pickle", "pickle.loads(a)"},
	{"marks of a pickle", "a = b'(' * (20 << 20) + b'.'; import pickle", "pickle.loads(a)"},
	{"objects of a pickle", "a = b'(' + b']' * (10 << 20) + b't.'; import pickle", "pickle.loads(a)"},
	{"escaped str of a pickle", "a = b'V' + b'x' * (100 << 20) + b'\\n.'; import pickle", "pickle.loads(a)"},
	{"quoted str of a pickle", "a = b\"S'\" + b'x' * (100 << 20) + b\"'\\n.\"; import pickle", "pickle.loads(a)"},
	{"dict of a pickle", "import struct; a = b'}(' + b''.join([b'J' + struct.pack('<i', i) + b'N' for i in range(2 << 20)]) + b'u.'; import pickle", "pickle.loads(a)"},
	{"set of a pickle", "import struct; a = b'\\x8f(' + b''.join([b'J' + struct.pack('<i', i) for i in range(2 << 20)]) + b'\\x90.'; import pickle", "pickle.loads(a)"},
	{"incremental decoder", "import codecs; a = b'\\xb0\\xa1' * (40 << 20); d = codecs.getincrementaldecoder('euc_kr')()", "d.decode(a)"},
	{"stream reader", "import codecs, io; a = io.BytesIO(b'\\xb0\\xa1' * (40 << 20)); r = codecs.getreader('euc_kr')(a)", "r.read()"},
	{"decoder that replaces", "a = b'\\xff' * (40 << 20)", "a.decode('euc_kr', 'replace')"},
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
// MemoryError when it passes the memory limit. Each program runs in a process
// of its own.
func TestMemoryLimitOfWriters(t *testing.T) {
	if testing.Short() {
		t.Skip("runs processes")
	}
	for _, test := range writerPrograms {
		t.Run(test.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestMemoryLimitOfWritersChild$", "-test.v", "-test.timeout=60s")
			cmd.Env = append(os.Environ(), "OROCHI_WRITER_CHILD="+test.name)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("the process ended with %v:\n%.1500s", err, out)
			}
			_, after, _ := strings.Cut(string(out), "RESULT ")
			if got, _, _ := strings.Cut(after, "\n"); got != "MemoryError" {
				t.Errorf("the program ended with %.300q, want MemoryError", got)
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
		err := it.Exec(context.Background(), test.src)
		result := fmt.Sprint(err)
		if exc := (*Exception)(nil); errors.As(err, &exc) {
			result = exc.Type
		}
		fmt.Printf("RESULT %.200s\n", result)
	}
}
