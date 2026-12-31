# Web applications: FastAPI, ASGI and WSGI

orochi runs FastAPI, Starlette and other web applications that are written in Python. You can serve them in two ways:

- **From the command line**, with `orochi -m orochi.serve main:app`, or with uvicorn.
- **From a Go program**, where the application is an `http.Handler` beside your Go routes. The program stays one binary, and no Python has to be installed where it runs.

A Python application can become [one executable](#put-it-into-one-executable) too, without any Go code.

## Install FastAPI

```console
$ orochi -m venv .venv
$ .venv/bin/pip install --only-binary pydantic-core fastapi
```

FastAPI needs Pydantic, whose core (`pydantic-core`) is a compiled extension written in Rust. orochi cannot load such extensions. It has its own `pydantic_core`, translated to Go, as a part of the executable, and pip sees it as installed.

orochi has pydantic-core 2.50.5, which Pydantic 2.14.4 asks for. `--only-binary pydantic-core` tells pip to choose the newest Pydantic that fits it. Without the option, pip tries to build the core of a newer Pydantic and stops with an error.

## Serve it from the command line

```python title="main.py"
from typing import Annotated

from fastapi import FastAPI, HTTPException, Path
from pydantic import BaseModel, Field


class Item(BaseModel):
    name: str = Field(min_length=1)
    price: float = Field(gt=0)


app = FastAPI()
items: dict[int, Item] = {1: Item(name="pen", price=1.5)}


@app.get("/items/{item_id}")
async def read(item_id: Annotated[int, Path(ge=1)]) -> Item:
    if item_id not in items:
        raise HTTPException(404, "no such item")
    return items[item_id]
```

```console
$ .venv/bin/orochi -m orochi.serve main:app
2026/12/23 03:29:00 orochi.serve: main:app runs in 1 interpreter at http://127.0.0.1:8000 (Ctrl-C ends it)
```

Run the `orochi` of the environment, which finds the packages in it. `orochi.serve` is a part of orochi, so there is nothing to install for the server. It is Go's `net/http`, with HTTP/1.1 and keep-alive, websockets, and HTTPS with HTTP/2 when you give it a certificate. The most useful options are these; `--help` lists all of them.

| Option | What it does |
|---|---|
| `--host`, `--port` | The address. The default is `127.0.0.1` and `8000`. |
| `--interpreters N` | Runs the application in N interpreters at once; 0 is one for each CPU. The default is 1. [Several interpreters](#several-interpreters-share-the-requests) says what that means for the application. |
| `--access-log` | Writes a line to stdout for each request. |
| `--certfile`, `--keyfile` | Serves HTTPS and HTTP/2 with this certificate and key. |
| `--h2c` | Serves HTTP/2 without TLS beside HTTP/1.1, for a proxy that ends TLS and speaks HTTP/2 to your server. The proxy has to begin with HTTP/2 at once ("prior knowledge"): the server does not switch from HTTP/1.1. |
| `--root-path`, `--forwarded-allow-ips` | For a server behind a proxy, as in uvicorn. |
| `--wsgi`, `--threads N` | The application is a WSGI application, and each interpreter runs N requests at once. |

Ctrl-C and SIGTERM end the server: it takes no more requests, gives those that run up to 30 seconds (`--timeout-graceful-shutdown`), and then runs the code after `yield` in the application's `lifespan`.

A program can start the server itself, and runs with the same `.venv/bin/orochi`:

```python
import orochi.serve

if __name__ == "__main__":
    orochi.serve.run("main:app", port=8080, interpreters=4)
```

uvicorn works too, as in CPython: `.venv/bin/pip install uvicorn`, then `.venv/bin/uvicorn main:app`. It is written in Python, so a good part of the interpreter's time goes into HTTP itself, which `orochi.serve` does in Go ([Speed](#speed)). `orochi.serve` does not restart when a file changes. For that, use `.venv/bin/uvicorn main:app --reload` while you develop.

## Serve it from a Go program

```go title="main.go"
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/asgi"
	_ "github.com/i2y/orochi/pydantic" // pydantic_core, for FastAPI
	"github.com/i2y/orochi/stdlib"
)

func main() {
	// Ctrl-C, and the signal of systemd, Docker and Kubernetes.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app, err := asgi.New(ctx, asgi.Config{
		App: "main:app",
		Options: orochi.Options{
			Stdlib: stdlib.FS,
			Path:   []string{".", ".venv/lib/python3.15/site-packages"},
		},
	})
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.Handle("/", app) // everything else is FastAPI's

	srv := &http.Server{Addr: "127.0.0.1:8000", Handler: mux}
	go func() {
		if err := srv.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()

	<-ctx.Done()
	end, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv.Shutdown(end) // finish the requests
	app.Shutdown(end) // then what the application began at its start
}
```

`asgi.New` imports the application and lets it start; it returns an error when that fails. The `http.Server` is yours, so TLS, HTTP/2, time limits and logging work as for any handler in Go. For HTTP/2 without TLS, set its `Protocols`: `SetHTTP1(true)` and `SetUnencryptedHTTP2(true)`. The size of request bodies has no limit unless you set one, with `http.MaxBytesHandler` for example.

Wait for `app.Shutdown` before `main` returns, as above. It finishes the background tasks of the requests and then runs the code after `yield` in the application's `lifespan`.

The import of `github.com/i2y/orochi/pydantic` adds `pydantic_core` to the interpreters. An application without Pydantic does not need it.

## Put it into one executable

[`orochi.bundle`](bundle.md) makes one executable of the application, its packages, its templates and static files, and the web server. It needs no Go, and works with [`orochi` from pip](bundle.md#with-pip-without-go) too:

```python title="main.py"
from pathlib import Path

from fastapi import FastAPI, Request
from fastapi.staticfiles import StaticFiles
from fastapi.templating import Jinja2Templates

HERE = Path(__file__).parent
app = FastAPI()
app.mount("/static", StaticFiles(directory=HERE / "static"), name="static")
templates = Jinja2Templates(HERE / "templates")


@app.get("/")
def index(request: Request, name: str = "world"):
    return templates.TemplateResponse(request, "index.html", {"name": name})
```

```console
$ .venv/bin/pip install jinja2
$ .venv/bin/orochi -m orochi.bundle -o server --data templates --data static -m orochi.serve main:app
$ ./server --port 8080 --interpreters 4
```

What stands behind `-m orochi.serve` is built in, and the command line of `./server` adds to it. `server` needs nothing else on the machine where it runs: no Python, no packages and no other file. It has about 87 MB, and is made in about a quarter of a second.

- Build paths from `Path(__file__).parent`, as above. A relative path such as `Jinja2Templates("templates")` is looked for in the working directory, as always.
- The application can read the files that `--data` names, and not write them. Files that change, such as uploads and a SQLite database, belong outside the executable.
- Do not put secrets into it: whoever has the executable can take its files out.
- It can hold its permissions too: with `--allow-net 0.0.0.0:8000`, for example, it [always runs in a sandbox](bundle.md#a-program-with-its-permissions) that allows nothing but this address.

An application whose own functions compute much can gain from [`orochi-compile`](compile.md), which translates them to Go. It takes a script, which starts the server with `orochi.serve.run("main:app", interpreters=4)` under `if __name__ == "__main__":`, because each interpreter imports the script.

## Several interpreters share the requests

One interpreter runs Python code on one processor at a time. To use more of them, let several interpreters run the application, with `--interpreters 4` on the command line, or in Go:

```go
app, err := asgi.New(ctx, asgi.Config{
	App:          "main:app",
	Interpreters: 4, // runtime.GOMAXPROCS(0) is one for each processor
	// ...
})
```

They live in one process. Each has its own lock, its own event loop and its own copy of the application, and a request goes to the interpreter that has the fewest.

This is what other servers do with worker processes, and the same rule follows: **a global variable of the application exists once per interpreter**. If `main.py` keeps its items in a `dict`, an item that a `POST` adds is in the interpreter that got the request, and the next `GET` may ask another one. Before you raise the number, move shared state into a database, or into your Go program, as the next section shows.

Each further interpreter with FastAPI takes about 50 to 80 MB of memory when it starts, as a further worker of uvicorn does, and about 140 MB under full load, where such a worker takes 80, because Go lets the heap grow before it collects. The interpreters start at the same time: a small application gives its first answer after 0.18 s with one of them, and after 0.24 s with four.

**Processors.** Even one interpreter uses more than one processor: Go reads the requests, writes the answers and collects memory beside the interpreter, and functions in threads that hash, compress or ask SQLite run at the same time. The environment variable `GOMAXPROCS` sets how many processors the whole server uses at most; without it, Go takes what the machine or the container has. With `GOMAXPROCS=2` and one interpreter, a request to FastAPI took 25 to 31% less processor time on a Mac with 14 processors and 4 to 11% less in a Linux container with 4, at 0 to 11% fewer requests per second. But an endpoint that hashes 1 MB in a thread then answered 5,600 requests per second instead of 25,000 on the Mac, and 5,600 instead of 9,700 in the container. So `orochi.serve` leaves the number alone. Set it when many small servers share a machine and none of them does such work.

## Give the application Go functions

Endpoints can call functions of your Go program. This program keeps the items in a Go map that all interpreters use:

```go
// A store holds the items for all interpreters.
type store struct {
	mu    sync.Mutex
	items map[int]map[string]any
}

func (s *store) get(id int) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.items[id]
}

func (s *store) put(id int, item map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[id] = item
}
```

`Options.Modules` makes a Python module of it:

```go
items := &store{items: map[int]map[string]any{}}
app, err := asgi.New(ctx, asgi.Config{
	App: "main:app",
	Options: orochi.Options{
		Stdlib: stdlib.FS,
		Path:   []string{".", ".venv/lib/python3.15/site-packages"},
		Modules: []*orochi.Module{orochi.NewModule("store", orochi.Members{
			"get": orochi.FuncOf("get", items.get),
			"put": orochi.FuncOf("put", items.put),
		})},
	},
})
```

```python title="main.py"
from typing import Annotated

import store  # the module of the Go program
from fastapi import FastAPI, HTTPException, Path
from pydantic import BaseModel, Field


class Item(BaseModel):
    name: str = Field(min_length=1)
    price: float = Field(gt=0)


app = FastAPI()


@app.get("/items/{item_id}")
async def read(item_id: Annotated[int, Path(ge=1)]) -> Item:
    item = store.get(item_id)
    if item is None:
        raise HTTPException(404, "no such item")
    return item


@app.put("/items/{item_id}")
async def write(item_id: Annotated[int, Path(ge=1)], item: Item) -> Item:
    store.put(item_id, item.model_dump())
    return item
```

Requests of different interpreters call these functions at the same time, hence the mutex.

### Go functions that wait

A Go function that waits for something slow, such as a database, would hold up the other requests of its interpreter. Make it with [`AsyncFuncOf`](go-python.md#go-functions-that-async-code-awaits), and `await` it in the endpoint. It runs on a goroutine of its own, and the interpreter answers other requests meanwhile:

```go
"load": orochi.AsyncFuncOf("load", func(ctx context.Context, id int) (map[string]any, error) {
	return db.Load(ctx, id)
}),
```

```python
@app.get("/orders/{order_id}")
async def order(order_id: int):
    return await store.load(order_id)
```

The `ctx` is done when the endpoint cancels the `await`, with `asyncio.timeout` for example, and when the server stops. A client that goes away does not end it.

In an endpoint that is written with `def`, which FastAPI runs in a thread, use a function that lets go of the interpreter's lock around the wait with [`Detach`](go-python.md#go-code-that-blocks).

## Functions in threads

FastAPI runs `def` endpoints and dependencies in a thread, Django its views under ASGI, and an MCP server its `def` tools. Your own code does it with `asyncio.to_thread()` or `loop.run_in_executor()`. On the event loop of `orochi.serve` and package `asgi`, such a call is cheaper than on other loops: the loop lets the thread run at once and waits for a moment. The result of a short function is there before the loop goes on. When the function sleeps, waits for a database or computes for longer, the loop goes on with the other requests, as on any server.

There is nothing to switch on. It works for the threads of a `ThreadPoolExecutor`, which `asyncio` and Django use, and for those of AnyIO, which Starlette, FastAPI and the MCP SDK use, **with AnyIO 4.16.0 and 4.17.0**. For these two, orochi runs a function of its own in the place of one of AnyIO's.

**The same as with AnyIO's own threads:** results and exceptions, context variables, cancellation, the limit on the number of threads (`CapacityLimiter`), the calls back into the loop with `anyio.from_thread`, the name of the threads, and whether the end of the server waits for a function that still runs. The tests run the same program on CPython with AnyIO's own threads and compare the output, for both versions.

**What differs:**

- The future that `run_in_executor()` returns can be done already, and then `cancel()` returns `False`. Code that awaits it sees no difference.
- A traceback shows `<frozen orochi._anyio>` for the lines between your function and its caller, where it otherwise shows AnyIO's file.
- An event loop that has only short functions to run looks at its other tasks less often: every 7 to 13 ms at the latest in our measurements, where it was 2 to 6 ms before. Beside a `def` endpoint that keeps the loop busy, other endpoints answer later.

**With another version of AnyIO**, AnyIO's own function runs. Everything works, and a call costs as much as on other event loops. orochi compares the source text of AnyIO's functions, not the version number, so a release that leaves them alone gets the faster way too. The same holds when a tool for tracing has replaced one of these functions, for calls with `abandon_on_cancel=True`, and for other servers, such as uvicorn, which bring their own event loop.

## Errors, limits and the end

**Exceptions.** An exception that the application does not handle gives a response with status 500, and the traceback goes to `Config.Logf` (`log.Printf` unless you set it). When the response has already begun, the connection is cut instead, so the client can tell that something is missing.

**A client that leaves** does not stop the endpoint, as in uvicorn. The application can see it: `await request.is_disconnected()` is true, and the next part of a streaming response raises an exception.

**Time limits.** `http.TimeoutHandler` answers a client after a fixed time, but the endpoint goes on, and so does code that computes without an `await`: it holds up the requests of its interpreter until it returns. `Config.MaxRequests` limits how many requests one interpreter takes at once; the others wait.

**The end.** `App.Shutdown` answers new requests with status 503 and waits for those that run. When its context ends first, it cancels them, and interrupts code that does not stop.

**When an interpreter ends.** Some errors end the interpreter that they happen in, such as `SystemExit` in a task that the application started itself, a lack of memory in the event loop, or [a bug in orochi](go-python.md#when-orochi-itself-makes-a-mistake). The requests of that interpreter get a response with status 500, or a cut connection when the response had begun, and a new interpreter takes its place. The others go on. `os._exit()` ends the whole Go program, as it ends a process in CPython, unless the application runs in a [sandbox](safety.md): there it raises `PermissionError`.

## Limit what the application can reach

With the command, put the flags of [the sandbox](command.md#run-a-program-in-a-sandbox) before `-m`:

```bash
orochi --allow-net 127.0.0.1:8000 --allow-net db:5432 --allow-env DATABASE_URL --allow-read templates -m orochi.serve main:app
```

The application, in each of its interpreters, and all its packages can serve at `127.0.0.1:8000`, connect to `db:5432`, and read `DATABASE_URL`, the files in `templates` and their own code. The key of `--keyfile` stays out of their reach.

In a Go program, `Options.Sandbox` works for web applications as for any other code. This one may read its own files and packages, and nothing else: no other files, no network, no subprocesses.

```go
Sandbox: &orochi.Sandbox{
	Read: []string{".", ".venv/lib/python3.15/site-packages"},
},
```

Requests and responses are not affected, because the Go server has the sockets. See [Running untrusted code](safety.md) for what the sandbox covers.

## WSGI: Django and others

Package `wsgi` is the same for [WSGI](https://peps.python.org/pep-3333/) applications. For a Django project, these parts of the program above change:

```go
app, err := wsgi.New(ctx, wsgi.Config{
	App:     "mysite.wsgi:application",
	Threads: 4,
	Options: orochi.Options{
		Stdlib: stdlib.FS,
		Path:   []string{".", ".venv/lib/python3.15/site-packages"},
		Env:    append(os.Environ(), "DJANGO_SETTINGS_MODULE=mysite.settings"),
		Stderr: os.Stderr, // Django's log
	},
})
if err != nil {
	log.Fatal(err)
}

mux := http.NewServeMux()
// Go serves STATIC_ROOT, which "manage.py collectstatic" fills.
mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.Dir("static"))))
mux.Handle("/", app)
```

The commands of `manage.py` run with orochi as they do with CPython: `.venv/bin/orochi manage.py migrate`. From the command line, `.venv/bin/orochi -m orochi.serve --wsgi --threads 4 mysite.wsgi:application` serves the same application.

An interpreter runs one request at a time, or `Config.Threads` at once. The threads of one interpreter take turns, so they help an application that waits, for a database for example, and not one that computes. For that there are the interpreters. The rest is as for `asgi`: `app` is an `http.Handler`, each interpreter has its own copy of the application, and `app.Shutdown` ends it.

## What was tested

These gave the same output on orochi as on CPython 3.14.6 with the original pydantic-core, line by line:

- **FastAPI** 0.121.0 with Pydantic 2.14.4: applications with dependencies, forms, files, streams, background tasks and websockets. The tests of the packages pass too: 2338 of FastAPI, 10,897 of Pydantic, 6042 of pydantic-core and 518 of Starlette.
- **FastAPI with SQLAlchemy** 2.1.10 (SQLite; PostgreSQL and MySQL are in [Databases](databases.md#what-was-tested)) and Jinja2 3.1.6.
- **Django** 3.2.4 over WSGI and ASGI: forms, sessions, uploads, translations, the admin site and the commands of `manage.py`. This version is older than Python 3.12 and needs a small compatibility module there, with CPython too. `manage.py test` also needs a stand-in for `ctypes`. Newer versions were not tried.
- **Tornado** 6.5.2 on its own server.

Packages that need a compiled extension do not work, except those that orochi [has built in](packages.md#compiled-packages-that-work). For web applications this means:

- **Install `fastapi`, not `fastapi[standard]`.** The second also asks for uvloop, httptools and watchfiles, which are such extensions. Add what you use by name, such as `uvicorn`, `jinja2` or `python-multipart`. FastAPI's `ORJSONResponse` and `UJSONResponse` need extensions too.
- **Databases.** SQLite, PostgreSQL and MySQL work, with SQLAlchemy and its asyncio engine too. [Databases](databases.md) names the drivers: psycopg and mysqlclient are not among them, because they are C extensions.

## What is different from uvicorn

`orochi.serve` and package `asgi` follow the same specification (ASGI 3.0) as uvicorn, and give the application the same `scope` and messages. These points are different:

- **Interpreters take the place of worker processes.** They share one port, one process and the code of Go, but no Python objects.
- **Go's `net/http` reads the requests.** It decides about malformed ones, answers `HTTP/1.0` clients that ask for keep-alive with it, and has HTTP/2 over TLS, or without it when you ask for that (`--h2c`).
- **The access log is off by default**, and has the Common Log Format.
- **Requests have 30 seconds to end** at a graceful shutdown. uvicorn waits without a limit unless you set one.
- **Websockets** are not compressed, and work over HTTP/1.1 only, to which browsers switch by themselves.

In a Go program there is one more rule for websockets: `http.Server.Shutdown` does not wait for them and does not close them. `app.Shutdown` closes them, or earlier `srv.RegisterOnShutdown(app.CloseWebSockets)`.

## Speed

FastAPI answers 1.3 to 2.8 times as many requests on orochi as on CPython with the fastest setup of uvicorn, and takes more memory. These are requests per second on an Apple M4 Max, from a client on the same machine that keeps 64 connections busy (medians of three rounds):

| | orochi.serve, 1 interpreter | uvicorn, 1 worker | orochi.serve, 4 interpreters | uvicorn, 4 workers |
|---|---:|---:|---:|---:|
| FastAPI, `async def` | 29,000 | 18,900 | 95,700 | 72,200 |
| FastAPI, `def` | 20,400 | 11,000 | 82,000 | 29,600 |
| FastAPI, `POST` of a model | 27,700 | 17,700 | 92,600 | 67,000 |
| ASGI without a framework | 111,000 | 64,300 | 114,000 | 96,800 |
| Memory after the load | 172 MB | 65 MB | 473 MB | 309 MB |

uvicorn 0.38.0 ran on CPython 3.14.6 with its optional C parts, httptools 0.9.0 and uvloop 0.24.0, and with the original pydantic-core. Without these two parts, it answered about half as many requests to FastAPI. Around 115,000 requests per second, the client is the limit.

`orochi.serve` gains where Go does the work: it reads the request and writes the answer beside the interpreter. Python code of large libraries takes longer in orochi than in CPython (see [Performance](../benchmarks.md)), so an endpoint that spends its time there can be faster with uvicorn on CPython.

An endpoint that is written with `def` runs in a thread, on every server, and the way there and back costs time, so write `async def` where nothing blocks. [Functions in threads](#functions-in-threads) says what `orochi.serve` does about it.

For WSGI, a view of Django 3.2.4 that returns JSON:

| | orochi.serve | uvicorn, WSGI mode | gunicorn |
|---|---:|---:|---:|
| 1 interpreter or worker | 16,000 | 14,000 | 3,100 |
| 4 interpreters or workers | 55,600 | 34,700 | 7,700 |
| Memory after the load, 1 and 4 | 146 and 366 MB | 57 and 277 MB | 77 and 162 MB |

gunicorn 27.0.1 ran with its default worker, which closes the connection after each answer. With threads, which keep the connections, it answered about as many.

`orochi.serve` runs with `GOGC=200` unless you set `GOGC` yourself. A higher value gives more requests and takes more memory. With `GOGC=300`, one interpreter on one processor answers 7 to 13% more requests and takes 22 to 25% more memory, 30 to 80 MB in our measurements. On many processors it answers at most 2% more, as Go's garbage collector runs beside it. In a Go program these settings belong to the program: `debug.SetGCPercent` and `GOMEMLIMIT`, with Go's default of 100.
