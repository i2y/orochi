package orochi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// runInterrupted runs src in it under a context that is cancelled after
// delay, and returns Run's error and how long Run took after the cancel.
func runInterrupted(t *testing.T, it *testInterpreter, src string, delay time.Duration) (error, time.Duration) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var cancelled time.Time
	timer := time.AfterFunc(delay, func() {
		cancelled = time.Now()
		cancel()
	})
	defer timer.Stop()
	err := it.Exec(ctx, src)
	if cancelled.IsZero() {
		t.Fatalf("Run returned before the cancel: %v\nstderr:\n%s", err, it.stderr.String())
	}
	return err, time.Since(cancelled)
}

// runInterruptedWhen runs src in it and cancels the Run once ready returns
// true, polling it, for code that must reach some point before the cancel
// (a slow machine or the race detector can delay it past any fixed delay).
func runInterruptedWhen(t *testing.T, it *testInterpreter, src string, ready func() bool) (error, time.Duration) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var cancelled time.Time
	done := make(chan struct{})
	defer close(done)
	go func() {
		for deadline := time.Now().Add(30 * time.Second); !ready() && time.Now().Before(deadline); {
			select {
			case <-done:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
		cancelled = time.Now()
		cancel()
	}()
	err := it.Exec(ctx, src)
	if ctx.Err() == nil {
		t.Fatalf("Run returned before the cancel: %v\nstderr:\n%s", err, it.stderr.String())
	}
	return err, time.Since(cancelled)
}

// evalString returns the str that expr gives in it.
func evalString(t *testing.T, it *testInterpreter, expr string) string {
	t.Helper()
	var s string
	err := it.Run(context.Background(), func(th *Thread) error {
		got, err := th.Eval(expr)
		if err != nil {
			return err
		}
		s, err = th.String(got)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// skipWaitOnWindows skips a test of a blocking wait on Windows, where the
// cancellation does not wake the waits.
func skipWaitOnWindows(t *testing.T, wait bool) {
	t.Helper()
	if wait && runtime.GOOS == "windows" {
		t.Skip("the cancellation does not wake the waits on Windows")
	}
}

// checkInterrupted checks that err is the error of a Run that its
// context interrupted with KeyboardInterrupt.
func checkInterrupted(t *testing.T, err error, cause error) {
	t.Helper()
	if !errors.Is(err, cause) {
		t.Fatalf("Run returned %v, want an error that wraps %v", err, cause)
	}
	var exc *Exception
	if !errors.As(err, &exc) {
		t.Fatalf("Run returned %v, which wraps no *Exception", err)
	}
	// An interrupt while Condition.wait() takes its lock back leaves the lock
	// to nobody, and the end of the with block around it says so, as in CPython.
	unlocked := exc.Type == "RuntimeError" && exc.Message == "release unlocked lock"
	if exc.Type != "KeyboardInterrupt" && !unlocked {
		t.Fatalf("the Python exception is %s: %s, want KeyboardInterrupt", exc.Type, exc.Message)
	}
	if !strings.Contains(exc.Traceback, "KeyboardInterrupt") {
		t.Fatalf("the traceback of the interrupt is %q", exc.Traceback)
	}
}

// TestRunCancelInterrupts checks that a context that is done while a Run's
// Python code runs interrupts it: loops, calls, and the blocking waits,
// which the cancellation wakes.
func TestRunCancelInterrupts(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	// Imported before anything is interrupted: on a slow machine the cancel
	// can come during the import of asyncio, which cannot be imported again
	// then, in CPython neither: the submodules that it had imported stay in
	// sys.modules, and the new package does not get them as attributes.
	if err := it.Exec(context.Background(), "import asyncio, sqlite3, tempfile"); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, src string
		wait      bool
	}{
		{"loop", "while True:\n    pass\n", false},
		{"calls", "def f():\n    pass\nwhile True:\n    f()\n", false},
		{"recursion", "def f(n):\n    return f(n - 1) if n else 0\nwhile True:\n    f(100)\n", false},
		{"sleep", "import time\ntime.sleep(60)\n", true},
		{"lock", "import threading\nl = threading.Lock()\nl.acquire()\nl.acquire()\n", true},
		{"rlock", "import threading\nc = threading.Condition()\nwith c:\n    c.wait()\n", true},
		{"event", "import threading\nthreading.Event().wait()\n", true},
		{"queue", "import queue\nqueue.Queue().get()\n", true},
		{"simplequeue", "import queue\nqueue.SimpleQueue().get()\n", true},
		{"channel", "import _interpchannels\nc = _interpchannels.create()\n_interpchannels.send(c, 1, blocking=True)\n", true},
		{"join", "import threading, time\nt = threading.Thread(target=time.sleep, args=(3,), daemon=True)\nt.start()\nt.join()\n", true},
		{"select", "import os, select\nr, w = os.pipe()\nselect.select([r], [], [])\n", true},
		{"read", "import os\nr, w = os.pipe()\nos.read(r, 1)\n", true},
		{"write", "import os\nr, w = os.pipe()\nwhile True:\n    os.write(w, b'x' * (1 << 20))\n", true},
		{"socket", "import socket\na, b = socket.socketpair()\na.recv(1)\n", true},
		{"sqlite3backup", "import os, sqlite3, tempfile\nd = tempfile.TemporaryDirectory()\np = os.path.join(d.name, 'a.db')\na = sqlite3.connect(p)\na.execute('begin exclusive')\ntry: sqlite3.connect(':memory:').backup(sqlite3.connect(p, timeout=0))\nfinally: a.rollback()\n", true},
		{"sqlite3target", "import sqlite3, threading\nstarted, finish = threading.Event(), threading.Event()\ndef f():\n    started.set()\n    finish.wait()\na = sqlite3.connect(':memory:', check_same_thread=False)\na.create_function('f', 0, f)\nthreading.Thread(target=lambda: a.execute('select f()')).start()\nstarted.wait()\ntry: sqlite3.connect(':memory:').backup(a, pages=1)\nfinally: finish.set()\n", true},
		{"regex", "import re\nre.match(r'(a+)+$', 'a' * 64 + 'b')\n", false},
		// Loops of Go code over iterators that do not end.
		{"count", "import itertools\nsum(itertools.count())\n", false},
		{"repeat", "import collections, itertools\ncollections.deque(itertools.repeat(0), maxlen=1)\n", false},
		{"cycle", "import itertools\nmax(itertools.cycle([1, 2]))\n", false},
		{"product", "import collections, itertools\ncollections.deque(itertools.product(range(10), repeat=30), maxlen=0)\n", false},
		{"combinations", "import collections, itertools\ncollections.deque(itertools.combinations(range(1000), 20), maxlen=0)\n", false},
		{"cwr", "import collections, itertools\ncollections.deque(itertools.combinations_with_replacement(range(1000), 20), maxlen=0)\n", false},
		{"permutations", "import collections, itertools\ncollections.deque(itertools.permutations(range(100)), maxlen=0)\n", false},
		{"calliter", "sum(iter(int, 1))\n", false},
		{"range", "sum(range(1 << 62))\n", false},
		{"longrange", "sum(range(1 << 64, 1 << 65))\n", false},
		// The __bases__ of an object lead back to the object.
		{"issubclass", "class A: pass\na = A()\na.__bases__ = (a,)\nissubclass(a, int)\n", false},
		{"isinstance", "class A: pass\na, b, c = A(), A(), A()\na.__bases__, b.__bases__, c.__bases__ = (b,), (a,), ()\nclass I: __class__ = a\nisinstance(I(), c)\n", false},
		{"elements", "import _elementtree\ne = _elementtree.Element('a')\nfor i in range(60):\n    p = _elementtree.Element('a')\n    p.append(e)\n    p.append(e)\n    e = p\nnext(e.iter('b'))\n", false},
		{"elementtext", "import _elementtree\ne = _elementtree.Element('a')\nfor i in range(60):\n    p = _elementtree.Element('a')\n    p.append(e)\n    p.append(e)\n    e = p\nnext(e.itertext())\n", false},
		{"seqiter", "class S:\n    __getitem__ = staticmethod(abs)\nsum(S())\n", false},
		{"reversed", "class S:\n    __getitem__ = staticmethod(abs)\n    def __len__(self):\n        return 1 << 62\nmin(reversed(S()))\n", false},
		// Two keys are found at the same node.
		{"odict_cleared", "import collections\nd = collections.OrderedDict([(1, 1), (2, 2)])\ndict.clear(d)\ncollections.deque(reversed(d), maxlen=0)\n", false},
		{"odict", "import collections\nclass K(int):\n    __hash__ = int.__hash__\n    def __eq__(self, other): return False\nd = collections.OrderedDict([(K(1), 1), (K(1), 2)])\ndel K.__eq__\ncollections.deque(d, maxlen=0)\n", false},
		// Loops of Go code over a list that they make longer.
		{"extend", "l = [0]\nl.extend(map(abs, l))\n", false},
		{"append", "l = [0]\nany(map(l.append, l))\n", false},
		{"insert", "import functools\nl = [0]\nany(map(functools.partial(l.insert, 0), l))\n", false},
		{"setslice", "import functools\nx = []\nx.append(x)\nl = [x]\nany(map(functools.partial(l.__setitem__, slice(0, 0)), l))\n", false},
		{"arrayextend", "import array\na = array.array('i', [0])\na.extend(map(abs, a))\n", false},
		{"arrayappend", "import array\na = array.array('i', [0])\nany(map(a.append, a))\n", false},
		{"bytearray", "b = bytearray(1)\nany(map(b.append, b))\n", false},
		{"bytearrayextend", "b = bytearray(b'\\1')\nany(map(b.extend, map(int.to_bytes, b)))\n", false},
		{"bytearrayiadd", "import collections\nb = bytearray(b'\\1')\ncollections.deque(map(b.__iadd__, map(int.to_bytes, b)), 0)\n", false},
		{"bytearraysetslice", "import functools\nb = bytearray(b'\\1')\nany(map(functools.partial(b.__setitem__, slice(0, 0)), map(int.to_bytes, b)))\n", false},
		{"arrayextendarray", "import array, functools\na = array.array('b', [1])\nany(map(a.extend, map(functools.partial(array.array, 'b'), map(int.to_bytes, a))))\n", false},
		{"arrayfrombytes", "import array\na = array.array('b', [1])\nany(map(a.frombytes, map(int.to_bytes, a)))\n", false},
		{"arrayfromlist", "import array\na = array.array('b', [1])\nany(map(a.fromlist, map(list, map(int.to_bytes, a))))\n", false},
		{"arrayfromunicode", "import array\na = array.array('w', 'a')\nany(map(a.fromunicode, a))\n", false},
		{"arraysetslice", "import array, functools\na = array.array('b', [1])\nany(map(functools.partial(a.__setitem__, slice(0, 0)), map(functools.partial(array.array, 'b'), map(int.to_bytes, a))))\n", false},
		{"elementappend", "import _elementtree\ne = _elementtree.Element('a')\nany(map(e.append, e.iter()))\n", false},
		// Iterators that a builtin sets back.
		{"setstatelist", "it = iter([0])\nany(map(it.__setstate__, it))\n", false},
		{"setstatelistreverse", "it = reversed([0, 1])\nany(map(it.__setstate__, it))\n", false},
		{"setstatetuple", "it = iter((0,))\nany(map(it.__setstate__, it))\n", false},
		{"setstatebytes", "it = iter(b'\\0')\nany(map(it.__setstate__, it))\n", false},
		{"setstatebytearray", "it = iter(bytearray(1))\nany(map(it.__setstate__, it))\n", false},
		{"setstatestr", "it = iter('0')\nany(map(it.__setstate__, map(int, it)))\n", false},
		{"setstatewide", "it = iter('0\\u3042')\nany(map(it.__setstate__, map(int, it)))\n", false},
		{"setstatearray", "import array\nit = iter(array.array('i', [0]))\nany(map(it.__setstate__, it))\n", false},
		{"setstateseq", "class S: __getitem__ = staticmethod(abs)\nit = iter(S())\nany(map(it.__setstate__, it))\n", false},
		{"setstatereversed", "import functools\nclass S:\n    __getitem__ = staticmethod(abs)\n    __len__ = staticmethod(functools.partial(int, 2))\nit = reversed(S())\nany(map(it.__setstate__, it))\n", false},
		{"setstatein", "it = iter([0])\nclass K: __eq__ = staticmethod(it.__setstate__)\nK() in it\n", false},
		{"seekbytesio", "import io\nf = io.BytesIO(b'\\0')\nany(map(f.seek, map(int.from_bytes, f)))\n", false},
		{"seekstringio", "import io\nf = io.StringIO('0')\nany(map(f.seek, map(int, f)))\n", false},
		{"seekbuffered", "import io\nf = io.BufferedReader(io.BytesIO(b'\\0'))\nany(map(f.seek, map(int.from_bytes, f)))\n", false},
		{"seektext", "import io\nf = io.TextIOWrapper(io.BytesIO(b'0'), encoding='euc_jp')\nany(map(f.seek, map(int, f)))\n", false},
		// Files whose read, readinto or readline is Go code.
		{"readall", "import io\nclass R(io.RawIOBase):\n    readinto = staticmethod(len)\n    def readable(s): return True\nR().readall()\n", false},
		{"readallbuffered", "import functools, io\nclass R:\n    closed = False\n    readable = seekable = staticmethod(functools.partial(bool, 1))\n    tell = staticmethod(int)\n    read = staticmethod(functools.partial(bytes, 9))\nio.BufferedReader(R()).read()\n", false},
		{"readlinebuffered", "import io\nclass R(io.RawIOBase):\n    readinto = staticmethod(len)\n    def readable(s): return True\nio.BufferedReader(R()).readline()\n", false},
		{"readlineiobase", "import io\nclass R(io.IOBase): read = staticmethod(bytes)\nR().readline()\n", false},
		{"readlinetext", "import functools, io, operator\nclass R(io.BufferedIOBase):\n    read1 = read = staticmethod(functools.partial(operator.mul, b'a'))\n    def readable(s): return True\n    def writable(s): return False\n    def seekable(s): return False\nio.TextIOWrapper(R(), encoding='euc_jp').readline()\n", false},
		{"unpickler", "import functools, operator, pickle\nclass F: read = staticmethod(functools.partial(operator.mul, b'('))\nF.readline = staticmethod(functools.partial(bytes, 1))\npickle.Unpickler(F()).load()\n", false},
		{"expat", "import functools, operator\nclass F: read = staticmethod(functools.partial(operator.mul, b' '))\nimport pyexpat\npyexpat.ParserCreate().ParseFile(F())\n", false},
		{"xmlparser", "import functools, operator\nclass F: read = staticmethod(functools.partial(operator.mul, b' '))\nimport _elementtree\n_elementtree.XMLParser()._parse_whole(F())\n", false},
		{"tokenizer", "import _tokenize, collections, functools\ncollections.deque(_tokenize.TokenizerIter(functools.partial(str, '\\\\\\n'), extra_tokens=True), 0)\n", false},
		// Sequences whose __getitem__ is Go code.
		{"importstar", "import sys\nclass S: __getitem__ = staticmethod('%.0sx'.__mod__)\nclass M: __all__, x = S(), 1\nsys.modules['endless'] = M\nfrom endless import *\n", false},
		{"writelines", "import _codecs_jp, _multibytecodec, functools\nclass S:\n    __getitem__ = staticmethod(str)\n    __len__ = staticmethod(functools.partial(int, 1 << 62))\nclass W(_multibytecodec.MultibyteStreamWriter): codec = _codecs_jp.getcodec('euc_jp')\nclass F: write = staticmethod(len)\nW(F()).writelines(S())\n", false},
		// Iterators of classes whose methods are Go code.
		{"next", "class I:\n    __iter__ = lambda s: s\n    __next__ = staticmethod(int)\nsum(I())\n", false},
		{"nextgenerator", "import collections\nclass I:\n    __iter__ = lambda s: s\n    def __next__(self):\n        yield\ncollections.deque(I(), maxlen=0)\n", false},
		{"readline", "import collections, functools, io\nclass R(io.IOBase):\n    readline = staticmethod(functools.partial(bytes, 1))\ncollections.deque(R(), maxlen=0)\n", false},
		// Lookups that start again as an __eq__ of Go code changed the table.
		{"setlookup", "import functools, operator\np = functools.partial\nclass K(int):\n    __hash__ = int.__hash__\n    __eq__ = operator.methodcaller('change')\n" +
			"class I:\n    __iter__ = staticmethod(p(map, K, (0,)))\ns = {K(0)}\nK.change = staticmethod(p(s.__init__, I()))\nK(0) in s\n", false},
		{"setadd", "import functools, operator\np = functools.partial\nclass K(int):\n    __hash__ = int.__hash__\n    __eq__ = operator.methodcaller('change')\n" +
			"class I:\n    __iter__ = staticmethod(p(map, K, (0,)))\ns = {K(0)}\nK.change = staticmethod(p(s.__init__, I()))\ns.add(K(0))\n", false},
		{"dictlookup", "import functools, operator\np = functools.partial\nclass K(int):\n    __hash__ = int.__hash__\n    __eq__ = operator.methodcaller('change')\n" +
			"class I:\n    __iter__ = staticmethod(p(map, K, (0,)))\nclass J:\n    __iter__ = staticmethod(p(zip, I(), (0,)))\n" +
			"d = {K(0): 0}\nclass L:\n    __iter__ = staticmethod(p(map, operator.call, (d.clear, p(d.update, J()))))\nK.change = staticmethod(p(list, L()))\nK(0) in d\n", false},
		{"asyncio", "import asyncio\nasync def main():\n    await asyncio.sleep(60)\nasyncio.run(main())\n", true},
		{"asynciothread", "import asyncio, threading\nstop = []\ndef busy():\n    while not stop: pass\nasync def main():\n    threading.Thread(target=busy).start()\n    await asyncio.sleep(60)\ntry: asyncio.run(main())\nfinally: stop.append(1)\n", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			skipWaitOnWindows(t, test.wait)
			err, after := runInterrupted(t, it, test.src, 100*time.Millisecond)
			checkInterrupted(t, err, context.Canceled)
			if after > 2*time.Second {
				t.Fatalf("Run returned %v after the cancel", after)
			}
		})
	}
	// The interpreter runs code again after the interrupts.
	if s := evalString(t, it, "str(40 + 2)"); s != "42" {
		t.Fatalf("40 + 2 = %s after the interrupts", s)
	}
}

// TestRunCancelDeadline checks that a context's deadline interrupts the
// Run as its cancel does, and that Run's error wraps
// context.DeadlineExceeded.
func TestRunCancelDeadline(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := it.Exec(ctx, "while True:\n    pass\n")
	checkInterrupted(t, err, context.DeadlineExceeded)
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("Run took %v with a deadline of 100ms", took)
	}
}

// TestRunCancelNotSwallowed checks that Python code cannot go on after the
// interrupt: a handler that swallows it, or an exception raised while it
// was handled, raises it again where it ends.
func TestRunCancelNotSwallowed(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	for _, test := range []struct{ name, src string }{
		{"except", "while True:\n    try:\n        while True:\n            pass\n    except BaseException:\n        pass\n"},
		{"bare", "while True:\n    try:\n        while True:\n            pass\n    except:\n        pass\n"},
		{"keyboardinterrupt", "while True:\n    try:\n        while True:\n            pass\n    except KeyboardInterrupt:\n        pass\n"},
		{"converted", "while True:\n    try:\n        try:\n            while True:\n                pass\n        except BaseException:\n            raise ValueError\n    except ValueError:\n        pass\n"},
		{"suppress", "import contextlib\nwhile True:\n    with contextlib.suppress(BaseException):\n        while True:\n            pass\n"},
		{"finally", "while True:\n    try:\n        while True:\n            pass\n    finally:\n        continue\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			err, after := runInterrupted(t, it, test.src, 100*time.Millisecond)
			checkInterrupted(t, err, context.Canceled)
			if after > 2*time.Second {
				t.Fatalf("Run returned %v after the cancel", after)
			}
		})
	}
}

// TestRunCancelCleanUp checks that the handlers of the interrupt run, with
// their calls, loops and waits, within the grace.
func TestRunCancelCleanUp(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = 5 * time.Second })
	defer closeTestInterpreter(t, it)
	src := `
import contextlib, time
done = []
def record(what):
    done.append(what)
@contextlib.contextmanager
def managed():
    try:
        yield
    finally:
        record("exit")
try:
    with managed():
        try:
            while True:
                pass
        except KeyboardInterrupt:
            record("except")
            raise
        finally:
            for i in range(1000):
                pass
            time.sleep(0.01)
            record("finally")
finally:
    record("outer")
`
	// The interrupt is for the loop: the first import of contextlib can
	// take longer than 100 ms on a loaded machine.
	evalString(t, it, "repr(__import__('contextlib'))")
	err, _ := runInterrupted(t, it, src, 100*time.Millisecond)
	checkInterrupted(t, err, context.Canceled)
	if s := evalString(t, it, "repr(done)"); s != "['except', 'finally', 'exit', 'outer']" {
		t.Fatalf("the handlers recorded %s", s)
	}
}

// TestRunCancelGrace checks that the grace bounds the handlers: a handler
// that loops or waits is interrupted when it ends.
func TestRunCancelGrace(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = 200 * time.Millisecond })
	defer closeTestInterpreter(t, it)
	for _, test := range []struct {
		name, src string
		wait      bool
	}{
		{"loop", "try:\n    while True:\n        pass\nfinally:\n    while True:\n        pass\n", false},
		{"sleep", "import time\ntry:\n    time.sleep(60)\nfinally:\n    time.sleep(60)\n", true},
		{"catch", "while True:\n    try:\n        while True:\n            pass\n    except BaseException as e:\n        while True:\n            try:\n                pass\n            except BaseException:\n                pass\n", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			skipWaitOnWindows(t, test.wait)
			err, after := runInterrupted(t, it, test.src, 100*time.Millisecond)
			checkInterrupted(t, err, context.Canceled)
			if after < 200*time.Millisecond {
				t.Fatalf("Run returned %v after the cancel, before the end of the grace", after)
			}
			if after > 2*time.Second {
				t.Fatalf("Run returned %v after the cancel", after)
			}
		})
	}
}

// TestRunCancelNotRaised checks that a Run whose context is done after its
// Python code ran returns what its function returned: the interrupt was
// never raised.
func TestRunCancelNotRaised(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := it.Run(ctx, func(th *Thread) error {
		if err := th.Exec("x = 1\n"); err != nil {
			return err
		}
		cancel()
		<-th.Context().Done()
		return nil
	})
	if err != nil {
		t.Fatalf("Run returned %v", err)
	}
}

// TestThreadContext checks that Thread.Context gives a host function the
// context of the Run whose Python code calls it.
func TestThreadContext(t *testing.T) {
	type key struct{}
	value := Func("value", func(th *Thread, args Args) (Object, error) {
		v, _ := th.Context().Value(key{}).(string)
		return th.FromGo(v)
	})
	it := startTestInterpreter(t, func(o *Options) {
		o.Modules = []*Module{NewModule("ctxhost", Members{"value": value})}
	})
	defer closeTestInterpreter(t, it)
	ctx := context.WithValue(context.Background(), key{}, "the run's")
	err := it.Run(ctx, func(th *Thread) error {
		got, err := th.Eval("__import__('ctxhost').value()")
		if err != nil {
			return err
		}
		s, err := th.String(got)
		if err != nil {
			return err
		}
		if s != "the run's" {
			t.Errorf("the host function's context has %q", s)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestRunCancelImportLock checks that the interrupt waits while the thread
// holds the import lock, within the grace, and comes once the thread
// releases it (internal/vm/cancel.go). Raised before the try statement that
// releases the lock, as importlib's _get_module_lock takes it, the
// interrupt would leave the lock held, and every later import of the
// interpreter would wait for good.
func TestRunCancelImportLock(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = 5 * time.Second })
	held := filepath.Join(t.TempDir(), "held")
	src := "import _imp, os, time\n" +
		"_imp.acquire_lock()\n" +
		"os.close(os.open('" + held + "', os.O_WRONLY | os.O_CREAT, 0o600))\n" +
		"end = time.monotonic() + 0.3\n" +
		"while time.monotonic() < end:\n    pass\n" +
		"spun = True\n" +
		"_imp.release_lock()\n" +
		"after = True\n"
	err, _ := runInterruptedWhen(t, it, src, func() bool {
		_, err := os.Stat(held)
		return err == nil
	})
	checkInterrupted(t, err, context.Canceled)
	// With the lock held, Close and every import would wait for good: the
	// interpreter is left then.
	if got := evalString(t, it, "str(__import__('_imp').lock_held())"); got != "False" {
		t.Fatal("the import lock is held after the Run")
	}
	defer closeTestInterpreter(t, it)
	if got := evalString(t, it, "str(globals().get('spun'))"); got != "True" {
		t.Errorf("the interrupt came while the thread held the import lock: spun is %s", got)
	}
	if got := evalString(t, it, "str(globals().get('after'))"); got != "None" {
		t.Errorf("the interrupt did not come when the thread released the import lock: after is %s", got)
	}
	if err := it.Exec(context.Background(), "import colorsys"); err != nil {
		t.Fatal(err)
	}
}

// TestRunCancelImportLockGrace checks that the end of the grace interrupts
// a thread that holds the import lock, as it does a handler.
func TestRunCancelImportLockGrace(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = 100 * time.Millisecond })
	held := filepath.Join(t.TempDir(), "held")
	src := "import _imp, os\n" +
		"_imp.acquire_lock()\n" +
		"try:\n" +
		"    os.close(os.open('" + held + "', os.O_WRONLY | os.O_CREAT, 0o600))\n" +
		"    while True:\n        pass\n" +
		"finally:\n    _imp.release_lock()\n"
	err, after := runInterruptedWhen(t, it, src, func() bool {
		_, err := os.Stat(held)
		return err == nil
	})
	checkInterrupted(t, err, context.Canceled)
	if after > 2*time.Second {
		t.Errorf("Run returned %v after the cancel, with a grace of 100ms", after)
	}
	if got := evalString(t, it, "str(__import__('_imp').lock_held())"); got != "False" {
		t.Fatal("the import lock is held after the Run")
	}
	closeTestInterpreter(t, it)
}

// TestRunCancelModuleLock checks that a module can be imported after a Run that
// was interrupted in its import and whose handlers did not end within the grace.
func TestRunCancelModuleLock(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = 100 * time.Millisecond })
	defer closeTestInterpreter(t, it)
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	module := "import os\n" +
		"if not os.path.exists('" + started + "'):\n" +
		"    os.close(os.open('" + started + "', os.O_WRONLY | os.O_CREAT, 0o600))\n" +
		"    try:\n        while True: pass\n" +
		"    finally:\n        while True: pass\n"
	if err := os.WriteFile(filepath.Join(dir, "slow_module.py"), []byte(module), 0o600); err != nil {
		t.Fatal(err)
	}
	src := "import sys\nsys.path.insert(0, '" + dir + "')\nimport slow_module\n"
	err, _ := runInterruptedWhen(t, it, src, func() bool {
		_, err := os.Stat(started)
		return err == nil
	})
	checkInterrupted(t, err, context.Canceled)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := it.Exec(ctx, "import slow_module"); err != nil {
		t.Fatal(err)
	}
}

// TestRunCancelImportlib checks that a program does not outlive the end of its Run
// in the code with which importlib releases the lock of a module, which it can call
// for objects of its own.
func TestRunCancelImportlib(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = 100 * time.Millisecond })
	for _, test := range []struct{ name, src string }{
		{"wait", `
class Lock:
    release = B._ModuleLock.release
lock = Lock()
lock.lock = threading.Lock()
lock.lock.acquire()
`},
		{"module lock", `
lock = B._ModuleLock("mine")
held, done = threading.Event(), threading.Event()
def holds():
    with lock.lock:
        held.set()
        done.wait()
thread = threading.Thread(target=holds)
thread.start()
held.wait()
`},
		{"calls", `
class Count:
    pop = staticmethod(int)
    __len__ = staticmethod(functools.partial(int, 1))
class Lock:
    release = B._ModuleLock.release
    owner, count = threading.get_ident(), Count()
def calls_twice(lock):
    manager = B._ModuleLockManager("mine")
    manager._lock = lock
    outer = Lock()
    outer.lock = type("Guard", (), {"__enter__": staticmethod(lock.release),
        "__exit__": staticmethod(functools.partial(B._ModuleLockManager.__exit__, manager))})()
    return outer
lock = Lock()
lock.lock = threading.RLock()
for i in range(60):
    lock = calls_twice(lock)
`},
	} {
		t.Run(test.name, func(t *testing.T) {
			begins := filepath.Join(t.TempDir(), "begins")
			src := "import functools, importlib._bootstrap as B, threading\n" + test.src +
				"open('" + filepath.ToSlash(begins) + "', 'x').close()\n" +
				"try:\n    while True: pass\nfinally:\n    lock.release()\n"
			ended := make(chan struct{})
			go func() {
				defer close(ended)
				err, _ := runInterruptedWhen(t, it, src, func() bool {
					_, err := os.Stat(begins)
					return err == nil
				})
				checkInterrupted(t, err, context.Canceled)
			}()
			select {
			case <-ended:
			case <-time.After(20 * time.Second):
				t.Fatal("the Run goes on after its end")
			}
		})
		if t.Failed() {
			return // the interpreter cannot be closed
		}
	}
	if err := it.Exec(context.Background(), "done.set()\nthread.join()\n"); err != nil {
		t.Error(err)
	}
	closeTestInterpreter(t, it)
}

// TestRunCancelFinder checks that the import lock, with which importlib calls the
// finders, is free after a Run that ended in one that outlasted the grace.
func TestRunCancelFinder(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = 100 * time.Millisecond })
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), `
import _imp, sys, threading
class Finder:
    def find_spec(self, name, path=None, target=None):
        while loops and name == "nowhere":
            try:
                while True: pass
            except BaseException: pass
sys.meta_path.insert(0, Finder())
def imports():
    try:
        import nowhere
    except ImportError: # not the interrupt
        found.append(None)
found = []
`); err != nil {
		t.Fatal(err)
	}
	err, _ := runInterrupted(t, it, "loops = True\nimports()", 100*time.Millisecond)
	checkInterrupted(t, err, context.Canceled)
	if err := it.Exec(context.Background(), `
loops = False
thread = threading.Thread(target=imports, daemon=True)
thread.start()
thread.join(20)
assert found == [None] and not _imp.lock_held(), (found, _imp.lock_held())
`); err != nil {
		t.Fatal(err)
	}
}
