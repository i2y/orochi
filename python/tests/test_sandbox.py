"""Tests of the installed package: python3 -m unittest discover -s tests"""
import asyncio
import concurrent.futures
import gc
import http.server
import os
import signal
import subprocess
import sys
import tempfile
import threading
import time
import unittest

import orochi_sandbox
from orochi_sandbox import OrochiError, Sandbox, arun, run
from orochi_sandbox import _client


def wait(condition, seconds=30):
    end = time.monotonic() + seconds
    while not condition():
        if time.monotonic() > end:
            raise AssertionError("it did not happen in time")
        time.sleep(0.01)


class Runs(unittest.TestCase):
    def test_result(self):
        r = run("print('hi')\nx = [1, 2.5, 'é', None]\nx")
        self.assertEqual((r.ok, r.stop, r.value, r.stdout, r.error), (True, "finished", [1, 2.5, "é", None], "hi\n", None))
        self.assertIsNone(run("x = 1").value)
        self.assertGreater(r.seconds, 0)

    def test_value_that_is_no_literal(self):
        r = run("object")
        self.assertEqual(r.repr, "<class 'object'>")
        with self.assertRaises(ValueError):
            r.value

    def test_hostile_repr(self):
        # The text comes from code that nobody trusts: it must raise ValueError and nothing worse.
        for text in ("'(' * 10**6", "'-' * 10**6 + '1'", "'[' * 10**5 + ']' * 10**5", "'1' * 10**6", "'9**9**9**9'", "'{1:' * 10**5",
                     "'1+' * 10**5 + '1j'", "'__import__(\"os\")'", "'\\x00'", "'not ' * 10**5 + '1'"):
            with self.subTest(text):
                r = run(f"class A:\n    def __repr__(self): return {text}\nA()")
                self.assertTrue(r.ok, r)
                with self.assertRaises(ValueError):
                    r.value

    def test_errors(self):
        r = run("def f():\n    return 1 / 0\nf()")
        self.assertEqual((r.ok, r.stop, r.error_type), (False, "exception", "ZeroDivisionError"))
        self.assertIn("line 2, in f", r.error)
        self.assertEqual(run("def f(:").error_type, "SyntaxError")
        r = run("import sys; sys.exit(3)")
        self.assertEqual((r.ok, r.stop, r.exit_code), (False, "exit", 3))
        self.assertTrue(run("import sys; sys.exit()").ok)
        self.assertIn("standard library", run("import numpy").hint)

    def test_session_and_inputs(self):
        with Sandbox() as box:
            box.run("x = 1")
            self.assertEqual(box.run("x + y['a']", inputs={"y": {"a": 2}}).value, 3)
            text = "\"'\\\n\u2028é\ud800</script>"
            self.assertTrue(box.run("s == '\"\\'\\\\\\n\\u2028é\\ud800</script>'", inputs={"s": text}).value)
            self.assertIn("line 1,", box.run("1/0", inputs={"z": 1}).error)
            with self.assertRaises(ValueError):
                box.run("1", inputs={"a b": 1})
            with self.assertRaises(TypeError):
                box.run("1", inputs={"a": object()})
        self.assertEqual(box.run("'x' in globals()").value, False)  # a new session
        box.close()

    def test_wrong_settings(self):
        for bad in ({"read": "/tmp"}, {"net": "example.com"}, {"tools": [lambda *a: a]}):
            with self.assertRaises(TypeError):
                Sandbox(**bad)
        for bad in ({"timeout": 0}, {"memory_mb": 0}):
            with self.assertRaises(ValueError):
                Sandbox(**bad)
        with self.assertRaises(OrochiError):
            run("1", read=["/does/not/exist"])
        self.assertEqual(run("1").value, 1)


class Tools(unittest.TestCase):
    def test_calls(self):
        def search(query, limit=2):
            "Search the documents."
            return [f"{query} {i}" for i in range(limit)]

        def only(a, b, /, *, c=0):
            return [a, b, c]

        def broken():
            raise KeyError("no table")

        def odd():
            return object()

        with Sandbox(tools={"search": search, "only": only, "broken": broken, "odd": odd, "up": str.upper}) as box:
            self.assertEqual(box.run("import tools\ntools.search('a', limit=1) + tools.search(query='b')").value, ["a 0", "b 0", "b 1"])
            self.assertEqual(box.run("tools.only(1, 2, c=3)").value, [1, 2, 3])
            self.assertEqual(box.run("tools.up('x')").value, "X")
            self.assertEqual(box.run("tools.search.__doc__").value, "Search the documents.")
            self.assertIn("KeyError: 'no table'", box.run("tools.broken()").error)
            self.assertIn("TypeError", box.run("tools.odd()").error)
            self.assertEqual(box.run("try: tools.broken()\nexcept tools.ToolError: r = 'caught'\nr").value, "caught")

    def test_limit_of_calls(self):
        n = []
        with Sandbox(tools={"f": lambda: n.append(1)}, max_tool_calls=5) as box:
            self.assertEqual(box.run("import tools\nwhile True: tools.f()").stop, "tool_calls")
        self.assertEqual(len(n), 5)

    def test_async(self):
        async def fetch(u):
            loops.append(asyncio.get_running_loop())
            started.append(u)
            while len(started) < 3:  # all three run at once, or this never ends
                await asyncio.sleep(0.001)
            return u.upper()

        async def main():
            async with Sandbox(tools=[fetch]) as box:
                r = await box.arun("import asyncio, tools\nawait asyncio.gather(*(tools.fetch(u) for u in 'abc'))")
                self.assertEqual(r.value, ["A", "B", "C"], r)
                self.assertEqual(set(loops), {asyncio.get_running_loop()})

        loops, started = [], []
        asyncio.run(main())
        started.clear()
        r = run("import asyncio, tools\nawait asyncio.gather(*(tools.fetch(u) for u in 'abc'))", tools=[fetch])
        self.assertEqual(r.value, ["A", "B", "C"], r)

    def test_cancel(self):
        async def main():
            running = asyncio.Event()

            async def started():
                running.set()

            async with Sandbox(tools=[started], timeout=300) as box:
                task = asyncio.create_task(box.arun("import tools\nx = 1\nawait tools.started()\nwhile True: pass"))
                await running.wait()
                task.cancel()
                with self.assertRaises(asyncio.CancelledError):
                    await task
                self.assertEqual((await box.arun("x")).value, 1)  # the session goes on

        asyncio.run(main())


class Limits(unittest.TestCase):
    def stops(self, code, *stop, **settings):
        r = run(code, **{"timeout": 2, "memory_mb": 256, **settings})
        self.assertFalse(r.ok, r)
        self.assertIn(r.stop, stop, r)
        return r

    def test_time(self):
        for code in ("while True: pass", "import time; time.sleep(1000)", "len(str(7 ** (7 ** 9)))", "import re; re.match(r'(a+)+$', 'a' * 60 + 'b')",
                     "while True:\n    try:\n        while True: pass\n    except BaseException: pass"):
            with self.subTest(code):
                self.stops(code, "time")
        with Sandbox(timeout=300) as box:
            self.assertEqual(box.run("while True: pass", timeout=0.2).stop, "time")

    def test_memory(self):
        self.stops("a = []\nwhile True: a.append(bytearray(10 ** 6))", "memory", timeout=60)
        self.stops("b'x' * 10 ** 12", "memory", timeout=60)
        self.stops("a = []\nwhile True:\n    try: a.append([0] * 10 ** 6)\n    except MemoryError: pass", "time", "memory", "crash")
        self.stops("import threading, time\nfor i in range(100000): threading.Thread(target=time.sleep, args=(100,), daemon=True).start()",
                   "time", "memory", "exception", "crash")

    def test_others(self):
        self.stops("def f(): return f()\nf()", "exception", timeout=60)
        self.stops("while True: print('x' * 10000)", "result_size", timeout=60)
        self.stops("while True: pass", "steps", max_steps=100000, timeout=60)
        r = run("print('x' * 1000)", max_output=100)
        self.assertEqual((r.ok, r.truncated, len(r.stdout)), (True, True, 100))


class Confinement(unittest.TestCase):
    def refused(self, code, error="PermissionError", **settings):
        r = run(code, timeout=30, **settings)
        self.assertEqual((r.ok, r.stop), (False, "exception"), r)
        self.assertEqual(r.error_type, error, r)
        return r

    def test_files(self):
        with tempfile.TemporaryDirectory() as d:
            secret, box = os.path.join(d, "secret"), os.path.join(d, "box")
            with open(secret, "w") as f:
                f.write("SECRET")
            os.mkdir(box)
            self.refused(f"open({secret!r})")
            self.refused("open('/etc/passwd')")
            self.refused(f"open({os.path.join(d, 'new')!r}, 'w')")
            self.refused(f"open({os.path.join(box, 'new')!r}, 'w')", read=[box])
            self.refused(f"import os; os.symlink({secret!r}, {os.path.join(box, 'link')!r})", write=[box])
            self.assertEqual(run(f"open({secret!r}).read()", read=[secret]).value, "SECRET")
            r = run(f"p = {os.path.join(box, 'new')!r}\nwith open(p, 'w') as f: f.write('text')\nopen(p).read()", write=[box])
            self.assertEqual(r.value, "text", r)
            self.assertEqual(sorted(os.listdir(d) + os.listdir(box)), ["box", "new", "secret"])

    def test_network(self):
        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                hits.append(self.path)
                self.send_response(200)
                self.end_headers()
                self.wfile.write(b"SECRET")

            def log_message(self, *args):
                pass

        hits = []
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            host = f"127.0.0.1:{server.server_port}"
            get = f"import urllib.request; urllib.request.urlopen('http://{host}/', timeout=30).read()"
            self.refused(get, "urllib.error.URLError")
            self.refused("import urllib.request; urllib.request.urlopen('http://169.254.169.254/', timeout=30)", "urllib.error.URLError")
            self.assertEqual(hits, [])
            self.assertEqual(run(get, net=[host]).value, b"SECRET")
        finally:
            server.shutdown()
            server.server_close()

    def test_processes_and_environment(self):
        self.refused("import subprocess; subprocess.run(['id'])")
        self.refused("import os; os.system('id')")
        self.refused("import os; os._exit(0)")
        self.refused("import os, signal; os.kill(os.getppid(), signal.SIGKILL)")
        os.environ["ANOTHER_SECRET"] = "x"
        try:
            self.assertEqual(run("import os; dict(os.environ)", env={"A": "1"}).value, {"A": "1"})
        finally:
            del os.environ["ANOTHER_SECRET"]

    def test_packages(self):
        with tempfile.TemporaryDirectory() as d:
            with open(os.path.join(d, "helper_for_test.py"), "w") as f:
                f.write("def double(x): return x * 2\n")
            self.assertEqual(run("import helper_for_test\nhelper_for_test.double(4)", packages=[d]).value, 8)


class Processes(unittest.TestCase):
    def test_many_at_once(self):
        with concurrent.futures.ThreadPoolExecutor(8) as pool:
            got = list(pool.map(lambda i: run(f"sum(range({i}))").value, range(60)))
        self.assertEqual(got, [sum(range(i)) for i in range(60)])

    def test_runtime_that_is_killed(self):
        box = Sandbox(timeout=300, tools={"die": lambda: os.kill(_client._runtime.proc.pid, signal.SIGKILL)})
        with self.assertRaises(OrochiError):
            box.run("import tools\ntools.die()\nwhile True: pass")
        with self.assertRaises(OrochiError):
            box.run("1")
        box.close()
        self.assertEqual(run("6 * 7").value, 42)

    def test_sandbox_that_is_dropped(self):
        box = Sandbox(warm=0)
        box.run("1")
        name, runtime = box._name, box._runtime
        asked, ask = [], runtime.ask
        runtime.ask = lambda op, **f: (asked.append((op, f.get("session"))), ask(op, **f))[1]
        try:
            del box
            gc.collect()
            self.assertEqual(asked, [("close", name)])
        finally:
            del runtime.ask

    def test_nothing_is_left(self):
        # The program that uses the package is killed while its code runs: the processes of orochi end too.
        code = ("import orochi_sandbox, sys\nfrom orochi_sandbox import _client\n"
                "b = orochi_sandbox.Sandbox(timeout=300, tools={'up': lambda: print(_client._runtime.proc.pid, flush=True)})\n"
                "b.run('import tools\\ntools.up()\\nwhile True: pass')")
        host = subprocess.Popen([sys.executable, "-c", code], stdout=subprocess.PIPE, text=True)
        group = int(host.stdout.readline())  # start_new_session makes the runtime the leader of its session
        host.kill()
        host.wait()
        host.stdout.close()

        def ended():
            r = subprocess.run(["ps", "-ax", "-o", "pid=,ppid=,command="], capture_output=True, text=True).stdout
            return not any(str(group) in line.split()[:2] for line in r.splitlines())
        wait(ended)

    def test_commands(self):
        bin = os.path.dirname(sys.executable)
        code = "try: open('/etc/passwd').close(); print('read')\nexcept PermissionError: print('refused')"
        for name, want in (("orochi", "read"), ("orochi-sandbox", "refused")):
            r = subprocess.run([os.path.join(bin, name), "-c", code], capture_output=True, text=True)
            self.assertEqual(r.stdout.strip(), want, r)
        r = subprocess.run([sys.executable, "-m", "orochi_sandbox", "-c", code], capture_output=True, text=True)
        self.assertEqual(r.stdout.strip(), "refused", r)


if __name__ == "__main__":
    unittest.main()
