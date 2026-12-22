package pydantic

import (
	"runtime"
	"runtime/debug"
	"testing"

	"github.com/i2y/orochi"
)

func TestURLPrograms(t *testing.T) {
	runPrograms(t, "url_*")
}

// TestURLMemoryLimit: the parser asks for the memory of a long URL before it
// copies it, so that a run out of memory ends without much garbage.
func TestURLMemoryLimit(t *testing.T) {
	const limit = 200 << 20
	goLimit := debug.SetMemoryLimit(-1)
	prev := orochi.SetMemoryLimit(limit)
	defer func() {
		orochi.SetMemoryLimit(prev)
		debug.SetMemoryLimit(goLimit)
	}()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	runChecks(t, `
n = 10_000_000
for schema, url in [
    ({'type': 'url'}, 'http://a.b/' + 'x' * n),
    ({'type': 'url'}, 'http://a.b/?' + ' x' * (n // 2)),
    ({'type': 'url'}, 'foo:' + 'x' * n),
    ({'type': 'url', 'preserve_empty_path': True}, 'http://a.b?' + 'x' * n),
    ({'type': 'url', 'default_port': 81}, 'http://a.b/' + 'x' * n),
    ({'type': 'multi-host-url'}, 'foo://' + 'x' * (n // 2) + ',' + 'y' * (n // 2)),
]:
    v = SchemaValidator({'type': 'list', 'items_schema': schema})
    raises(MemoryError, v.validate_python, [url] * 100)
    assert len(v.validate_python([url])) == 1
`)
	runtime.ReadMemStats(&after)
	n := after.TotalAlloc - before.TotalAlloc
	t.Logf("%d MB allocated", n>>20)
	if n > 6*3*limit {
		t.Errorf("%d MB allocated under a limit of %d MB", n>>20, limit>>20)
	}
}
