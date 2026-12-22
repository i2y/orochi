"""Measures the start and the memory of an application that webserve serves.

    go build -o /tmp/webserve ./scripts/webserve
    python3 -I scripts/webserve/startup.py [--runs 11] [--interpreters 1,4] /tmp/webserve asgi main:app /docs DIR [DIR ...]

For each number of interpreters it starts the server, asks for the path until
the application answers, sends 100 requests more on each interpreter, and
prints the medians of the runs: the time from the start of the process to the
first answer, the resident memory after the requests, and the memory of each
further interpreter. The first run, which fills the cache of the bytecode in
the directory of --cache, is not counted. With --settle seconds, the memory is
read that long after the last request."""

import argparse
import http.client
import os
import re
import signal
import statistics
import subprocess
import tempfile
import threading
import time


def get(port, path):
    connection = http.client.HTTPConnection("127.0.0.1", port, timeout=60)
    try:
        connection.request("GET", path)
        response = connection.getresponse()
        response.read()
        return response.status
    finally:
        connection.close()


def run(args, interpreters, cache):
    command = [args.webserve, "-kind", args.kind, "-app", args.app, "-interpreters", str(interpreters), "-cache", cache]
    for directory in args.directory:
        command += ["-path", directory]
    env = {"PATH": "/usr/bin:/bin", "HOME": cache, "PYTHONPYCACHEPREFIX": os.path.join(cache, "pycache")}
    env.update({name: os.environ[name] for name in ("GOGC", "GOMAXPROCS", "GOMEMLIMIT") if name in os.environ})
    start = time.perf_counter()
    process = subprocess.Popen(command, env=env, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
    try:
        for line in process.stdout:
            if found := re.match(r"listening on .*:(\d+)$", line):
                break
        else:
            raise SystemExit("webserve ended before it listened")
        port = int(found[1])
        status = get(port, args.path)
        answered = time.perf_counter() - start
        if status != 200:
            raise SystemExit(f"GET {args.path} gives status {status}")
        threads = [threading.Thread(target=lambda: [get(port, args.path) for _ in range(100)]) for _ in range(interpreters)]
        for thread in threads:
            thread.start()
        for thread in threads:
            thread.join()
        time.sleep(args.settle)
        resident = subprocess.run(["ps", "-o", "rss=", "-p", str(process.pid)], capture_output=True, text=True).stdout
        return answered * 1000, int(resident) / 1024
    finally:
        process.send_signal(signal.SIGTERM)
        process.stdout.close()
        process.wait(30)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--runs", type=int, default=11)
    parser.add_argument("--interpreters", default="1,4")
    parser.add_argument("--settle", type=float, default=0.5)
    parser.add_argument("--cache")
    parser.add_argument("webserve")
    parser.add_argument("kind", choices=["asgi", "wsgi"])
    parser.add_argument("app")
    parser.add_argument("path")
    parser.add_argument("directory", nargs="+")
    args = parser.parse_args()
    numbers = [int(n) for n in args.interpreters.split(",")]
    with tempfile.TemporaryDirectory() as scratch:
        cache = args.cache or scratch
        run(args, 1, cache)
        results = {n: [] for n in numbers}
        for _ in range(args.runs):
            for n in numbers:
                results[n].append(run(args, n, cache))
    first = None
    for n in numbers:
        answered, resident = (statistics.median(values) for values in zip(*results[n]))
        line = f"{n} interpreters: {answered:.0f} ms until the first answer, {resident:.0f} MiB resident"
        if first:
            line += f", {(resident - first[1]) / (n - first[0]):.0f} MiB for each further interpreter"
        first = first or (n, resident)
        print(line)


if __name__ == "__main__":
    main()
