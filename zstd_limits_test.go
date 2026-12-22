package orochi

import (
	"context"
	"runtime/debug"
	"testing"
	"time"
)

// TestZstdMemoryLimit checks that the tables and buffers of zstd do not take the
// memory past the limit. As when malloc fails in C, the library reports an
// error, and the module makes a ZstdError of it; the interpreter works on.
func TestZstdMemoryLimit(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), `
from compression import zstd
C, D = zstd.CompressionParameter, zstd.DecompressionParameter
def error(f):
    try:
        f()
    except zstd.ZstdError as e:
        return str(e).partition(': ')[2]
    return 'none'
def stream(**options):
    c = zstd.ZstdCompressor(options={C[k]: v for k, v in options.items()})
    return c.compress(b'spam' * 1000) + c.flush()
def window():
    d = zstd.ZstdDecompressor()
    d.decompress(frame, max_length=1000)
    while not d.eof:
        d.decompress(b'', max_length=1 << 20)
frame = zstd.compress(bytes(90 << 20), options={C.window_log: 27, C.content_size_flag: 0})
samples = [b'%d spam %d eggs' % (i, i * i) for i in range(1000)]
`); err != nil {
		t.Fatal(err)
	}
	// The memory that the lines above have freed is not headroom.
	debug.FreeOSMemory()
	const headroom = 64 << 20
	limit := setTestMemoryLimit(t, headroom)
	sampler := startPeakSampler()
	for _, expr := range []string{
		"error(lambda: zstd.train_dict(samples, 40 << 20))",
		"error(lambda: stream(compression_level=22))",
		"error(lambda: stream(compression_level=9, window_log=27))",
		"error(lambda: stream(compression_level=3, enable_long_distance_matching=1, ldm_hash_log=26))",
		"error(lambda: stream(compression_level=19, nb_workers=4))",
		"error(lambda: stream(compression_level=3, nb_workers=1, job_size=1 << 20, enable_long_distance_matching=1, ldm_hash_log=26))",
		"error(window)",
	} {
		if got := evalString(t, it, expr); got != "Allocation error : not enough memory" {
			t.Errorf("%s = %q", expr, got)
		}
	}
	if peak := sampler.end(); peak > limit+headroom {
		t.Errorf("the memory grew to %d MB, over the limit of %d MB", peak>>20, limit>>20)
	}
	if got := evalString(t, it, "str(zstd.decompress(stream(compression_level=3)) == b'spam' * 1000)"); got != "True" {
		t.Errorf("after the errors a round trip = %s", got)
	}
}

// TestZstdCancel checks that a deadline ends the call that never returns in C: a
// small first input with a stable input buffer (key 1006).
func TestZstdCancel(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := it.Exec(ctx, "import _zstd\nc = _zstd.ZstdCompressor(options={1006: 1})\nc.compress(b'spam')\n")
	checkInterrupted(t, err, context.DeadlineExceeded)
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("the Run took %v", took)
	}
	if got := evalString(t, it, "str(c.last_mode)"); got != "2" {
		t.Errorf("last_mode = %s after the interrupt, want 2 (FLUSH_FRAME)", got)
	}
}
