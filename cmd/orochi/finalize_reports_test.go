package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
)

// reportsProgram drops 300 objects of which each makes a message with its number
// when it goes, and collects them all at once. argv[1] says which objects, argv[2]
// where the messages go, and argv[3] is the name of a file.
const reportsProgram = `
import asyncio, gc, io, logging, socket, sqlite3, struct, sys, warnings
kind, where, path = sys.argv[1:]
warnings.simplefilter("always")
if where == "logfile":
    logging.basicConfig(filename=path)
    logging.captureWarnings(True)
elif where == "object":
    class Stderr:
        def __init__(self, file): self.file, self.busy = file, False
        def write(self, text):
            if self.busy: self.file.write("NESTED\n")
            self.busy = True
            for part in text.splitlines(True): self.file.write(part)
            self.busy = False
            return len(text)
        def flush(self): self.file.flush()
    sys.stderr = Stderr(sys.stderr)
elif where == "raw":
    class Raw(io.RawIOBase):
        def writable(self): return True
        def write(self, data): return sys.__stderr__.buffer.raw.write(data)
    sys.stderr = io.TextIOWrapper(io.BufferedWriter(Raw()), write_through=True)

async def fails(i): raise ValueError(f"number {i}.")
async def waits(): await asyncio.get_running_loop().create_future()
class Never:
    def __init__(self, i): self.coro = self.run(); self.coro.__qualname__ = f"number {i}."
    async def run(self): pass
class Window:
    def step(self, x): self.x = x
    def inverse(self, x): pass
    def value(self): return self.x
    def finalize(self): sys.stderr.write(f"number {self.x}.\n"); return 0
class Buffer:
    def __init__(self, i): self.i = i
    def __buffer__(self, flags): return memoryview(bytes(4))
    def __release_buffer__(self, view): sys.stderr.write(f"number {self.i}.\n")

async def main():
    loop = asyncio.get_running_loop()
    db = sqlite3.connect(":memory:")
    db.create_window_function("w", 1, Window)
    for i in range(300):
        if kind == "task": loop.create_task(fails(i))
        elif kind == "future": loop.create_future().set_exception(ValueError(f"number {i}."))
        elif kind == "pending": loop.create_task(waits(), name=f"number {i}.")
        elif kind == "coroutine": Never(i)
        elif kind == "window": db.execute("select w(x) over (order by y) from (select ? x, 1 y union all select ?1, 2)", (i,)).fetchone()
        elif kind == "buffer": next(struct.iter_unpack("2s", Buffer(i)))
        elif kind == "file": open(f"{path} number {i}.", "w").write("text")
        elif kind == "socket": socket.socket()
        await asyncio.sleep(0)
    if kind == "file": # each open() and read() looks for files that were dropped
        for i in range(300): assert open(f"{path} number {i}.").read() == "text"
    gc.collect()
asyncio.run(main())
`

// unread returns how many bytes wait in a pipe. Not on Windows.
var unread func(r *os.File) (int, error)

// waitFull waits until the program that writes to r has nothing more to write or no
// room for it: until the pipe has something, and no more for a while.
func waitFull(t *testing.T, r *os.File) {
	if unread == nil {
		time.Sleep(time.Second)
		return
	}
	last := 0
	for start, since := time.Now(), time.Now(); last == 0 || time.Since(since) < 300*time.Millisecond; time.Sleep(time.Millisecond) {
		n, err := unread(r)
		if err != nil {
			t.Fatal(err)
		}
		if n != last {
			last, since = n, time.Now()
		}
		if time.Since(start) > time.Minute {
			t.Fatal("the program writes nothing")
		}
	}
}

// TestReportsOfDroppedObjects: each of many objects that a collection finds
// together makes its message, whatever the messages are written to. What makes
// them is Python code, which must not run while another one is being written.
func TestReportsOfDroppedObjects(t *testing.T) {
	message := map[string]string{
		"task":      `(?m)^ValueError: number (\d+)\.$`,
		"future":    `(?m)^ValueError: number (\d+)\.$`,
		"pending":   `(?m)^task: <Task pending name='number (\d+)\.'`,
		"coroutine": `RuntimeWarning: coroutine 'number (\d+)\.' was never awaited`,
		"window":    `(?m)^number (\d+)\.$`,
		"buffer":    `(?m)^number (\d+)\.$`,
		"file":      `ResourceWarning: unclosed file <_io\.TextIOWrapper name='[^']* number (\d+)\.' mode='w'`,
		"socket":    `ResourceWarning: unclosed <socket\.socket fd=()`,
	}
	for _, c := range []struct{ kind, where string }{
		{"task", "stderr"}, {"task", "slow"}, {"task", "logfile"}, {"task", "object"}, {"task", "raw"},
		{"future", "stderr"}, {"future", "object"},
		{"pending", "stderr"}, {"pending", "logfile"}, {"pending", "object"},
		{"coroutine", "stderr"}, {"coroutine", "logfile"}, {"coroutine", "object"},
		{"window", "stderr"}, {"window", "object"},
		{"buffer", "stderr"}, {"buffer", "object"},
		{"file", "stderr"}, {"file", "slow"}, {"file", "logfile"}, {"file", "object"}, {"file", "raw"},
		{"socket", "stderr"}, {"socket", "slow"}, {"socket", "logfile"}, {"socket", "object"}, {"socket", "raw"},
	} {
		t.Run(c.kind+" "+c.where, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "log")
			cmd := cpytest.Child(t, os.Args[0], "-c", reportsProgram, c.kind, c.where, path)
			cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1")
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			cmd.Stdout, cmd.Stderr = w, w
			err = cmd.Start()
			w.Close()
			if err != nil {
				t.Fatal(err)
			}
			timer := time.AfterFunc(2*time.Minute, func() { cmd.Process.Kill() })
			defer timer.Stop()
			if c.where == "slow" {
				waitFull(t, r)
			}
			var out bytes.Buffer
			if _, err := out.ReadFrom(r); err != nil {
				t.Error(err)
			}
			if err := cmd.Wait(); err != nil {
				t.Error(err)
			}
			text := out.Bytes()
			if c.where == "logfile" {
				if text, err = os.ReadFile(path); err != nil {
					t.Fatal(err)
				}
			}
			var got []int
			for _, m := range regexp.MustCompile(message[c.kind]).FindAllSubmatch(text, -1) {
				n, err := strconv.Atoi(string(m[1]))
				if err != nil {
					n = len(got) // a socket has no number
				}
				got = append(got, n)
			}
			if c.kind == "window" || c.kind == "buffer" || c.kind == "file" {
				slices.Sort(got) // not found in order, or not by one collection
			}
			if bytes.Contains(text, []byte("NESTED")) {
				t.Error("a message was written while another one was")
			}
			want := make([]int, 300)
			for i := range want {
				want[i] = i
			}
			if !slices.Equal(got, want) {
				t.Errorf("%d messages of 300: %v\n%.2000s", len(got), got[:min(len(got), 20)], text)
			}
		})
	}
}
