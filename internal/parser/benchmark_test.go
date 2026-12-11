package parser

import (
	"bytes"
	"os"
	"testing"
)

func BenchmarkParseLib(b *testing.B) {
	files := corpusFiles(b)
	datas := make([][]byte, len(files))
	total := 0
	for i, f := range files {
		d, e := os.ReadFile(f)
		if e != nil {
			b.Fatal(e)
		}
		datas[i] = d
		total += len(d)
	}
	flags := &PyCompilerFlags{CfFlags: PyCF_ONLY_AST, CfFeatureVersion: PY_MINOR_VERSION}
	b.ReportAllocs()
	b.SetBytes(int64(total))
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		for i, f := range files {
			m, exc := ParseFile(bytes.NewReader(datas[i]), f, Py_file_input, flags, nil)
			if m == nil && exc == nil {
				b.Fatal("parser returned neither tree nor error")
			}
		}
	}
}
