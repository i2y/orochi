package vm

import (
	"runtime"
	"testing"
)

// buffer_size bounds the text that a parser with buffer_text collects.
func TestPyexpatBufferSize(t *testing.T) {
	checkSameAsCPython(t, `
import pyexpat
for size in 1, 7, 256, 300:
    p = pyexpat.ParserCreate()
    p.buffer_text = True
    p.buffer_size = size
    got = []
    p.CharacterDataHandler = got.append
    p.Parse(b'<r>' + b'line\n' * 300 + b'</r>', True)
    print(size, len(got), sorted({len(x) for x in got}))
`)
}

// The buffer of buffer_text takes the memory of the text that it holds, not of
// buffer_size, also in the parsers of external entities.
func TestPyexpatLargeBufferSize(t *testing.T) {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	checkOutput(t, `
import pyexpat
p = pyexpat.ParserCreate()
p.buffer_text = True
p.buffer_size = 1 << 30
got = []
p.CharacterDataHandler = got.append
p.Parse(b'<r>' + b'line\n' * 300 + b'</r>', True)
q = p.ExternalEntityParserCreate('')
print(p.buffer_size, q.buffer_size, len(got), len(got[0]))
`, "1073741824 1073741824 1 1500\n")
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<29 {
		t.Errorf("the program allocated %d MiB", n>>20)
	}
}
