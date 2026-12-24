package orochi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/vm"
)

// inWait is the delay of an interruption for a program that waits right after
// begun(): the context ends once its thread has given the GIL up for the wait.
const inWait time.Duration = -1

// promptly gives a Run whose context has ended a grace without an end, for the
// tests in which the interrupt itself must end it: the end of the grace would
// wake a wait that the interrupt has not reached.
func promptly(o *Options) { o.CancelGrace = time.Hour }

// interruption ends the context of a Run from the program that the Run runs. The
// program calls begun() right before the code that the interrupt is for, and
// what ran before that can take as long as it needs. With a delay of 0 the
// interrupt is raised by the call itself, or is pending when it returns, where it
// cannot be raised yet. With another delay it comes that time later, and with
// inWait once the thread waits: mostly in the code after the call, but on a slow
// machine it can come right before it.
type interruption struct {
	ctx   context.Context
	stop  context.CancelFunc
	delay time.Duration
	began atomic.Bool
	ended atomic.Pointer[time.Time]
}

// newInterruption returns one whose context ends with the error why,
// context.Canceled or context.DeadlineExceeded.
func newInterruption(delay time.Duration, why error) *interruption {
	in := &interruption{delay: delay}
	if why == context.Canceled {
		in.ctx, in.stop = context.WithCancel(context.Background())
	} else {
		ctx := newEndableContext()
		in.ctx, in.stop = ctx, func() { ctx.end(why) }
	}
	return in
}

// end ends the context.
func (in *interruption) end() {
	now := time.Now()
	in.ended.CompareAndSwap(nil, &now)
	in.stop()
}

// function returns the function begun of the program.
func (in *interruption) function() *HostFunction {
	return Func("begun", func(th *Thread, _ Args) (Object, error) {
		if !in.began.CompareAndSwap(false, true) {
			return None, nil
		}
		switch ts := th.ts; in.delay {
		case 0:
			in.end()
			if err := th.interrupt(); err != nil {
				return Object{}, err
			}
		case inWait:
			go func() { waitDetached(ts); in.end() }()
		default:
			time.AfterFunc(in.delay, in.end)
		}
		return None, nil
	})
}

// waitDetached waits until the thread of ts has given the GIL up for a wait: not
// only for a moment, in a call before it.
func waitDetached(ts *vm.ThreadState) {
	for n := 0; n < 3; time.Sleep(time.Millisecond) {
		if n++; vm.PyThreadState_IsAttached(ts) {
			n = 0
		}
	}
}

// module returns the module host with the function begun, for a program that
// calls it in another interpreter than the main one.
func (in *interruption) module() *Module {
	return NewModule("host", Members{"begun": in.function()})
}

// define puts begun into the __main__ module.
func (in *interruption) define(th *Thread) error {
	begun, err := th.memberValue(in.function(), th.Main().value)
	if err != nil {
		return err
	}
	return th.SetAttr(th.Main(), "begun", th.wrap(begun))
}

// run runs src in it, with begun in its __main__ module, and returns Run's error
// and how long Run took after the end of the context.
func (in *interruption) run(t *testing.T, it *testInterpreter, src string) (error, time.Duration) {
	t.Helper()
	defer in.stop()
	var err error
	mustReturn(t, "the Run", func() {
		err = it.Run(in.ctx, func(th *Thread) error {
			if err := in.define(th); err != nil {
				return err
			}
			return th.Exec(src)
		})
	})
	ended := in.ended.Load()
	if ended == nil {
		t.Fatalf("Run returned before the end of its context: %v\nstderr:\n%s", err, it.stderr.String())
	}
	return err, time.Since(*ended)
}

// runInterrupted runs src in it under a context that is cancelled when src has
// called begun(), after delay (interruption), and returns Run's error and how
// long Run took after the cancel.
func runInterrupted(t *testing.T, it *testInterpreter, src string, delay time.Duration) (error, time.Duration) {
	t.Helper()
	return newInterruption(delay, context.Canceled).run(t, it, src)
}

// runInterruptedWhen runs src in it and cancels the Run once ready returns
// true, polling it, for code that must reach some point before the cancel
// that begun() cannot tell of, such as one in another process.
func runInterruptedWhen(t *testing.T, it *testInterpreter, src string, ready func() bool) (error, time.Duration) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var cancelled time.Time
	done := make(chan struct{})
	defer close(done)
	go func() {
		for !ready() {
			select {
			case <-done:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
		cancelled = time.Now()
		cancel()
	}()
	var err error
	mustReturn(t, "the Run", func() { err = it.Exec(ctx, src) })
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
	it := startTestInterpreter(t, promptly)
	defer closeTestInterpreter(t, it)
	for _, test := range []struct {
		name, src string
		wait      bool
	}{
		{"loop", "begun()\nwhile True:\n    pass\n", false},
		{"calls", "def f():\n    pass\nbegun()\nwhile True:\n    f()\n", false},
		{"recursion", "def f(n):\n    return f(n - 1) if n else 0\nbegun()\nwhile True:\n    f(100)\n", false},
		{"sleep", "import time\nbegun()\ntime.sleep(3600)\n", true},
		{"lock", "import threading\nl = threading.Lock()\nl.acquire()\nbegun()\nl.acquire()\n", true},
		{"rlock", "import threading\nc = threading.Condition()\nbegun()\nwith c:\n    c.wait()\n", true},
		{"event", "import threading\nbegun()\nthreading.Event().wait()\n", true},
		{"queue", "import queue\nbegun()\nqueue.Queue().get()\n", true},
		{"simplequeue", "import queue\nbegun()\nqueue.SimpleQueue().get()\n", true},
		{"channel", "import _interpchannels\nc = _interpchannels.create()\nbegun()\n_interpchannels.send(c, 1, blocking=True)\n", true},
		{"join", "import threading, time\nt = threading.Thread(target=time.sleep, args=(3600,), daemon=True)\nt.start()\nbegun()\nt.join()\n", true},
		{"select", "import os, select\nr, w = os.pipe()\nbegun()\nselect.select([r], [], [])\n", true},
		{"read", "import os\nr, w = os.pipe()\nbegun()\nos.read(r, 1)\n", true},
		{"write", "import os\nr, w = os.pipe()\nbegun()\nwhile True:\n    os.write(w, b'x' * (1 << 20))\n", true},
		{"socket", "import socket\na, b = socket.socketpair()\nbegun()\na.recv(1)\n", true},
		{"sqlite3backup", "import os, sqlite3, tempfile\nd = tempfile.TemporaryDirectory()\np = os.path.join(d.name, 'a.db')\na = sqlite3.connect(p)\na.execute('begin exclusive')\ntry: begun(); sqlite3.connect(':memory:').backup(sqlite3.connect(p, timeout=0))\nfinally: a.rollback()\n", true},
		{"sqlite3target", "import sqlite3, threading\nstarted, finish = threading.Event(), threading.Event()\ndef f():\n    started.set()\n    finish.wait()\na = sqlite3.connect(':memory:', check_same_thread=False)\na.create_function('f', 0, f)\nthreading.Thread(target=lambda: a.execute('select f()')).start()\nstarted.wait()\ntry: begun(); sqlite3.connect(':memory:').backup(a, pages=1)\nfinally: finish.set()\n", true},
		{"regex", "import re\nbegun()\nre.match(r'(a+)+$', 'a' * 64 + 'b')\n", false},
		// Loops of Go code over iterators that do not end.
		{"count", "import itertools\nbegun()\nsum(itertools.count())\n", false},
		{"repeat", "import collections, itertools\nbegun()\ncollections.deque(itertools.repeat(0), maxlen=1)\n", false},
		{"cycle", "import itertools\nbegun()\nmax(itertools.cycle([1, 2]))\n", false},
		{"product", "import collections, itertools\nbegun()\ncollections.deque(itertools.product(range(10), repeat=30), maxlen=0)\n", false},
		{"combinations", "import collections, itertools\nbegun()\ncollections.deque(itertools.combinations(range(1000), 20), maxlen=0)\n", false},
		{"cwr", "import collections, itertools\nbegun()\ncollections.deque(itertools.combinations_with_replacement(range(1000), 20), maxlen=0)\n", false},
		{"permutations", "import collections, itertools\nbegun()\ncollections.deque(itertools.permutations(range(100)), maxlen=0)\n", false},
		{"calliter", "begun()\nsum(iter(int, 1))\n", false},
		{"range", "begun()\nsum(range(1 << 62))\n", false},
		{"longrange", "begun()\nsum(range(1 << 64, 1 << 65))\n", false},
		// The __bases__ of an object lead back to the object.
		{"issubclass", "class A: pass\na = A()\na.__bases__ = (a,)\nbegun()\nissubclass(a, int)\n", false},
		{"isinstance", "class A: pass\na, b, c = A(), A(), A()\na.__bases__, b.__bases__, c.__bases__ = (b,), (a,), ()\nclass I: __class__ = a\nbegun()\nisinstance(I(), c)\n", false},
		{"elements", "import _elementtree\ne = _elementtree.Element('a')\nfor i in range(60):\n    p = _elementtree.Element('a')\n    p.append(e)\n    p.append(e)\n    e = p\nbegun()\nnext(e.iter('b'))\n", false},
		{"elementtext", "import _elementtree\ne = _elementtree.Element('a')\nfor i in range(60):\n    p = _elementtree.Element('a')\n    p.append(e)\n    p.append(e)\n    e = p\nbegun()\nnext(e.itertext())\n", false},
		{"seqiter", "class S:\n    __getitem__ = staticmethod(abs)\nbegun()\nsum(S())\n", false},
		{"reversed", "class S:\n    __getitem__ = staticmethod(abs)\n    def __len__(self):\n        return 1 << 62\nbegun()\nmin(reversed(S()))\n", false},
		// Two keys are found at the same node.
		{"odict_cleared", "import collections\nd = collections.OrderedDict([(1, 1), (2, 2)])\ndict.clear(d)\nbegun()\ncollections.deque(reversed(d), maxlen=0)\n", false},
		{"odict", "import collections\nclass K(int):\n    __hash__ = int.__hash__\n    def __eq__(self, other): return False\nd = collections.OrderedDict([(K(1), 1), (K(1), 2)])\ndel K.__eq__\nbegun()\ncollections.deque(d, maxlen=0)\n", false},
		// Loops of Go code over a list that they make longer.
		{"extend", "l = [0]\nbegun()\nl.extend(map(abs, l))\n", false},
		{"append", "l = [0]\nbegun()\nany(map(l.append, l))\n", false},
		{"insert", "import functools\nl = [0]\nbegun()\nany(map(functools.partial(l.insert, 0), l))\n", false},
		{"setslice", "import functools\nx = []\nx.append(x)\nl = [x]\nbegun()\nany(map(functools.partial(l.__setitem__, slice(0, 0)), l))\n", false},
		{"arrayextend", "import array\na = array.array('i', [0])\nbegun()\na.extend(map(abs, a))\n", false},
		{"arrayappend", "import array\na = array.array('i', [0])\nbegun()\nany(map(a.append, a))\n", false},
		{"bytearray", "b = bytearray(1)\nbegun()\nany(map(b.append, b))\n", false},
		{"bytearrayextend", "b = bytearray(b'\\1')\nbegun()\nany(map(b.extend, map(int.to_bytes, b)))\n", false},
		{"bytearrayiadd", "import collections\nb = bytearray(b'\\1')\nbegun()\ncollections.deque(map(b.__iadd__, map(int.to_bytes, b)), 0)\n", false},
		{"bytearraysetslice", "import functools\nb = bytearray(b'\\1')\nbegun()\nany(map(functools.partial(b.__setitem__, slice(0, 0)), map(int.to_bytes, b)))\n", false},
		{"arrayextendarray", "import array, functools\na = array.array('b', [1])\nbegun()\nany(map(a.extend, map(functools.partial(array.array, 'b'), map(int.to_bytes, a))))\n", false},
		{"arrayfrombytes", "import array\na = array.array('b', [1])\nbegun()\nany(map(a.frombytes, map(int.to_bytes, a)))\n", false},
		{"arrayfromlist", "import array\na = array.array('b', [1])\nbegun()\nany(map(a.fromlist, map(list, map(int.to_bytes, a))))\n", false},
		{"arrayfromunicode", "import array\na = array.array('w', 'a')\nbegun()\nany(map(a.fromunicode, a))\n", false},
		{"arraysetslice", "import array, functools\na = array.array('b', [1])\nbegun()\nany(map(functools.partial(a.__setitem__, slice(0, 0)), map(functools.partial(array.array, 'b'), map(int.to_bytes, a))))\n", false},
		{"elementappend", "import _elementtree\ne = _elementtree.Element('a')\nbegun()\nany(map(e.append, e.iter()))\n", false},
		// Iterators that a builtin sets back.
		{"setstatelist", "it = iter([0])\nbegun()\nany(map(it.__setstate__, it))\n", false},
		{"setstatelistreverse", "it = reversed([0, 1])\nbegun()\nany(map(it.__setstate__, it))\n", false},
		{"setstatetuple", "it = iter((0,))\nbegun()\nany(map(it.__setstate__, it))\n", false},
		{"setstatebytes", "it = iter(b'\\0')\nbegun()\nany(map(it.__setstate__, it))\n", false},
		{"setstatebytearray", "it = iter(bytearray(1))\nbegun()\nany(map(it.__setstate__, it))\n", false},
		{"setstatestr", "it = iter('0')\nbegun()\nany(map(it.__setstate__, map(int, it)))\n", false},
		{"setstatewide", "it = iter('0\\u3042')\nbegun()\nany(map(it.__setstate__, map(int, it)))\n", false},
		{"setstatearray", "import array\nit = iter(array.array('i', [0]))\nbegun()\nany(map(it.__setstate__, it))\n", false},
		{"setstateseq", "class S: __getitem__ = staticmethod(abs)\nit = iter(S())\nbegun()\nany(map(it.__setstate__, it))\n", false},
		{"setstatereversed", "import functools\nclass S:\n    __getitem__ = staticmethod(abs)\n    __len__ = staticmethod(functools.partial(int, 2))\nit = reversed(S())\nbegun()\nany(map(it.__setstate__, it))\n", false},
		{"setstatein", "it = iter([0])\nclass K: __eq__ = staticmethod(it.__setstate__)\nbegun()\nK() in it\n", false},
		{"seekbytesio", "import io\nf = io.BytesIO(b'\\0')\nbegun()\nany(map(f.seek, map(int.from_bytes, f)))\n", false},
		{"seekstringio", "import io\nf = io.StringIO('0')\nbegun()\nany(map(f.seek, map(int, f)))\n", false},
		{"seekbuffered", "import io\nf = io.BufferedReader(io.BytesIO(b'\\0'))\nbegun()\nany(map(f.seek, map(int.from_bytes, f)))\n", false},
		{"seektext", "import io\nf = io.TextIOWrapper(io.BytesIO(b'0'), encoding='euc_jp')\nbegun()\nany(map(f.seek, map(int, f)))\n", false},
		// Files whose read, readinto or readline is Go code.
		{"readall", "import io\nclass R(io.RawIOBase):\n    readinto = staticmethod(len)\n    def readable(s): return True\nbegun()\nR().readall()\n", false},
		{"readallbuffered", "import functools, io\nclass R:\n    closed = False\n    readable = seekable = staticmethod(functools.partial(bool, 1))\n    tell = staticmethod(int)\n    read = staticmethod(functools.partial(bytes, 9))\nbegun()\nio.BufferedReader(R()).read()\n", false},
		{"readlinebuffered", "import io\nclass R(io.RawIOBase):\n    readinto = staticmethod(len)\n    def readable(s): return True\nbegun()\nio.BufferedReader(R()).readline()\n", false},
		{"readlineiobase", "import io\nclass R(io.IOBase): read = staticmethod(bytes)\nbegun()\nR().readline()\n", false},
		{"readlinetext", "import functools, io, operator\nclass R(io.BufferedIOBase):\n    read1 = read = staticmethod(functools.partial(operator.mul, b'a'))\n    def readable(s): return True\n    def writable(s): return False\n    def seekable(s): return False\nbegun()\nio.TextIOWrapper(R(), encoding='euc_jp').readline()\n", false},
		{"unpickler", "import functools, operator, pickle\nclass F: read = staticmethod(functools.partial(operator.mul, b'('))\nF.readline = staticmethod(functools.partial(bytes, 1))\nbegun()\npickle.Unpickler(F()).load()\n", false},
		{"expat", "import functools, operator\nclass F: read = staticmethod(functools.partial(operator.mul, b' '))\nimport pyexpat\nbegun()\npyexpat.ParserCreate().ParseFile(F())\n", false},
		{"xmlparser", "import functools, operator\nclass F: read = staticmethod(functools.partial(operator.mul, b' '))\nimport _elementtree\nbegun()\n_elementtree.XMLParser()._parse_whole(F())\n", false},
		{"tokenizer", "import _tokenize, collections, functools\nbegun()\ncollections.deque(_tokenize.TokenizerIter(functools.partial(str, '\\\\\\n'), extra_tokens=True), 0)\n", false},
		// Sequences whose __getitem__ is Go code.
		{"importstar", "import sys\nclass S: __getitem__ = staticmethod('%.0sx'.__mod__)\nclass M: __all__, x = S(), 1\nsys.modules['endless'] = M\nbegun()\nfrom endless import *\n", false},
		{"writelines", "import _codecs_jp, _multibytecodec, functools\nclass S:\n    __getitem__ = staticmethod(str)\n    __len__ = staticmethod(functools.partial(int, 1 << 62))\nclass W(_multibytecodec.MultibyteStreamWriter): codec = _codecs_jp.getcodec('euc_jp')\nclass F: write = staticmethod(len)\nbegun()\nW(F()).writelines(S())\n", false},
		// Iterators of classes whose methods are Go code.
		{"next", "class I:\n    __iter__ = lambda s: s\n    __next__ = staticmethod(int)\nbegun()\nsum(I())\n", false},
		{"nextgenerator", "import collections\nclass I:\n    __iter__ = lambda s: s\n    def __next__(self):\n        yield\nbegun()\ncollections.deque(I(), maxlen=0)\n", false},
		{"readline", "import collections, functools, io\nclass R(io.IOBase):\n    readline = staticmethod(functools.partial(bytes, 1))\nbegun()\ncollections.deque(R(), maxlen=0)\n", false},
		// Lookups that start again as an __eq__ of Go code changed the table.
		{"setlookup", "import functools, operator\np = functools.partial\nclass K(int):\n    __hash__ = int.__hash__\n    __eq__ = operator.methodcaller('change')\n" +
			"class I:\n    __iter__ = staticmethod(p(map, K, (0,)))\ns = {K(0)}\nK.change = staticmethod(p(s.__init__, I()))\nbegun()\nK(0) in s\n", false},
		{"setadd", "import functools, operator\np = functools.partial\nclass K(int):\n    __hash__ = int.__hash__\n    __eq__ = operator.methodcaller('change')\n" +
			"class I:\n    __iter__ = staticmethod(p(map, K, (0,)))\ns = {K(0)}\nK.change = staticmethod(p(s.__init__, I()))\nbegun()\ns.add(K(0))\n", false},
		{"dictlookup", "import functools, operator\np = functools.partial\nclass K(int):\n    __hash__ = int.__hash__\n    __eq__ = operator.methodcaller('change')\n" +
			"class I:\n    __iter__ = staticmethod(p(map, K, (0,)))\nclass J:\n    __iter__ = staticmethod(p(zip, I(), (0,)))\n" +
			"d = {K(0): 0}\nclass L:\n    __iter__ = staticmethod(p(map, operator.call, (d.clear, p(d.update, J()))))\nK.change = staticmethod(p(list, L()))\nbegun()\nK(0) in d\n", false},
		{"asyncio", "import asyncio\nasync def main():\n    begun()\n    await asyncio.sleep(3600)\nasyncio.run(main())\n", true},
		{"asynciothread", "import asyncio, threading\nstop = []\ndef busy():\n    while not stop: pass\nasync def main():\n    threading.Thread(target=busy).start()\n    begun()\n    await asyncio.sleep(3600)\ntry: asyncio.run(main())\nfinally: stop.append(1)\n", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			skipWaitOnWindows(t, test.wait)
			delay := 10 * time.Millisecond
			if test.wait {
				delay = inWait
			}
			err, _ := runInterrupted(t, it, test.src, delay)
			checkInterrupted(t, err, context.Canceled)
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
	it := startTestInterpreter(t, promptly)
	defer closeTestInterpreter(t, it)
	err, _ := newInterruption(10*time.Millisecond, context.DeadlineExceeded).run(t, it, "begun()\nwhile True:\n    pass\n")
	checkInterrupted(t, err, context.DeadlineExceeded)
}

// TestRunCancelNotSwallowed checks that Python code cannot go on after the
// interrupt: a handler that swallows it, or an exception raised while it
// was handled, raises it again where it ends.
func TestRunCancelNotSwallowed(t *testing.T) {
	it := startTestInterpreter(t, promptly)
	defer closeTestInterpreter(t, it)
	for _, test := range []struct{ name, src string }{
		{"except", "while True:\n    try:\n        begun()\n        while True:\n            pass\n    except BaseException:\n        pass\n"},
		{"bare", "while True:\n    try:\n        begun()\n        while True:\n            pass\n    except:\n        pass\n"},
		{"keyboardinterrupt", "while True:\n    try:\n        begun()\n        while True:\n            pass\n    except KeyboardInterrupt:\n        pass\n"},
		{"converted", "while True:\n    try:\n        try:\n            begun()\n            while True:\n                pass\n        except BaseException:\n            raise ValueError\n    except ValueError:\n        pass\n"},
		{"suppress", "import contextlib\nwhile True:\n    with contextlib.suppress(BaseException):\n        begun()\n        while True:\n            pass\n"},
		{"finally", "while True:\n    try:\n        begun()\n        while True:\n            pass\n    finally:\n        continue\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, delay := range []time.Duration{0, 10 * time.Millisecond} {
				err, _ := runInterrupted(t, it, test.src, delay)
				checkInterrupted(t, err, context.Canceled)
			}
		})
	}
}

// TestRunCancelCleanUp checks that the handlers of the interrupt run, with
// their calls, loops and waits, within the grace.
func TestRunCancelCleanUp(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = time.Hour })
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
            begun()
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
	err, _ := runInterrupted(t, it, src, 0)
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
		{"loop", "try:\n    begun()\n    while True:\n        pass\nfinally:\n    while True:\n        pass\n", false},
		{"sleep", "import time\ntry:\n    begun()\n    time.sleep(3600)\nfinally:\n    time.sleep(3600)\n", true},
		{"catch", "while True:\n    try:\n        begun()\n        while True:\n            pass\n    except BaseException as e:\n        while True:\n            try:\n                pass\n            except BaseException:\n                pass\n", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			skipWaitOnWindows(t, test.wait)
			err, after := runInterrupted(t, it, test.src, 0)
			checkInterrupted(t, err, context.Canceled)
			if after < 200*time.Millisecond {
				t.Fatalf("Run returned %v after the cancel, before the end of the grace", after)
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
	it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = time.Hour })
	src := "import _imp\n" +
		"_imp.acquire_lock()\n" +
		"begun()\n" +
		"for _ in range(100000):\n    pass\n" +
		"spun = True\n" +
		"_imp.release_lock()\n" +
		"after = True\n"
	err, _ := runInterrupted(t, it, src, 0)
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
	src := "import _imp\n" +
		"_imp.acquire_lock()\n" +
		"try:\n" +
		"    begun()\n" +
		"    while True:\n        pass\n" +
		"finally:\n    _imp.release_lock()\n"
	err, _ := runInterrupted(t, it, src, 0)
	checkInterrupted(t, err, context.Canceled)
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
	ctx, cancel := context.WithTimeout(context.Background(), hangTime)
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
			src := "import functools, importlib._bootstrap as B, threading\n" + test.src +
				"try:\n    begun()\n    while True: pass\nfinally:\n    lock.release()\n"
			err, _ := runInterrupted(t, it, src, 0)
			checkInterrupted(t, err, context.Canceled)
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
                begun()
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
	err, _ := runInterrupted(t, it, "loops = True\nimports()", 0)
	checkInterrupted(t, err, context.Canceled)
	if err := it.Exec(context.Background(), `
loops = False
thread = threading.Thread(target=imports, daemon=True)
thread.start()
thread.join(60)
assert found == [None] and not _imp.lock_held(), (found, _imp.lock_held())
`); err != nil {
		t.Fatal(err)
	}
}
