"""An application whose routes use an AsyncSession over asyncpg and a real PostgreSQL server, behind orochi.serve on orochi and behind uvicorn on CPython.

    orochi -B scripts/fastapi/async_pg.py --password-file FILE postgresql+asyncpg://user@127.0.0.1:port/database > a
    python3.12 -B scripts/fastapi/async_pg.py --password-file FILE postgresql+asyncpg://user@127.0.0.1:port/database > b

prints what the routes answer, which must be the same. With --load N it asks N times, 60 requests at a time, in parts of at most 50 seconds, and writes the memory of the server and the
connections that are left to stderr. PYTHONPATH has fastapi, sqlalchemy, httpx and uvicorn, and for CPython pydantic_core, greenlet and the compiled asyncpg.
The program works in a schema of its own in the database.
"""
import argparse
import asyncio
import json
import os
import random
import re
import secrets
import signal
import subprocess
import sys
import time
from contextlib import asynccontextmanager
from typing import Annotated

import asyncpg
import httpx
from fastapi import BackgroundTasks, Depends, FastAPI, HTTPException
from fastapi.responses import StreamingResponse
from pydantic import BaseModel, ConfigDict, Field
from sqlalchemy import ForeignKey, func, make_url, select, text
from sqlalchemy.exc import DBAPIError, IntegrityError
from sqlalchemy.ext.asyncio import AsyncSession, async_sessionmaker, create_async_engine
from sqlalchemy.orm import DeclarativeBase, Mapped, mapped_column, relationship, selectinload

NAME = "async_pg"
URL, FILE, SCHEMA = (os.environ.get("ASYNC_PG_" + k, "") for k in ("URL", "PASSWORD_FILE", "SCHEMA"))


def address(url, file):
    url = make_url(url)
    if file:
        with open(file) as f:
            url = url.set(password=f.read().strip())
    return url


class Base(DeclarativeBase):
    pass


class Author(Base):
    __tablename__ = "authors"
    id: Mapped[int] = mapped_column(primary_key=True)
    name: Mapped[str] = mapped_column(unique=True)
    books: Mapped[list["Book"]] = relationship(back_populates="author", cascade="all, delete-orphan", order_by="Book.id")


class Book(Base):
    __tablename__ = "books"
    id: Mapped[int] = mapped_column(primary_key=True)
    title: Mapped[str]
    author_id: Mapped[int] = mapped_column(ForeignKey("authors.id"), index=True)
    author: Mapped[Author] = relationship(back_populates="books")


class BookIn(BaseModel):
    title: str = Field(min_length=1, max_length=40)


class BookOut(BookIn):
    model_config = ConfigDict(from_attributes=True)
    id: int


class AuthorIn(BaseModel):
    name: str = Field(min_length=2)
    books: list[BookIn] = []


class AuthorOut(BaseModel):
    model_config = ConfigDict(from_attributes=True)
    id: int
    name: str
    books: list[BookOut]


def make_app():
    engine = create_async_engine(address(URL, FILE), pool_size=8, max_overflow=4, connect_args={"server_settings": {"search_path": SCHEMA, "application_name": SCHEMA}})
    Session = async_sessionmaker(engine, expire_on_commit=False)
    tasks_done = []

    @asynccontextmanager
    async def lifespan(app):
        async with engine.begin() as conn:
            await conn.run_sync(Base.metadata.create_all)
        yield
        await engine.dispose()

    app = FastAPI(lifespan=lifespan)

    async def session():
        async with Session() as s:
            yield s
    Db = Annotated[AsyncSession, Depends(session)]

    @app.post("/authors", response_model=AuthorOut, status_code=201)
    async def create(author: AuthorIn, db: Db, tasks: BackgroundTasks):
        a = Author(name=author.name, books=[Book(title=b.title) for b in author.books])
        db.add(a)
        try:
            await db.commit()
        except IntegrityError as e:
            raise HTTPException(409, f"{e.orig.sqlstate}: the name is taken")
        tasks.add_task(after, a.id)
        return a

    async def after(id):
        async with Session() as s:
            tasks_done.append(await s.scalar(select(func.count(Book.id)).where(Book.author_id == id)))

    @app.get("/authors", response_model=list[AuthorOut])
    async def authors(db: Db, skip: int = 0, limit: int = 3):
        return (await db.scalars(select(Author).options(selectinload(Author.books)).order_by(Author.id).offset(skip).limit(limit))).all()

    @app.get("/authors/{id}", response_model=AuthorOut)
    async def author(id: int, db: Db):
        a = await db.get(Author, id, options=[selectinload(Author.books)])
        if a is None:
            raise HTTPException(404, "no such author")
        return a

    @app.put("/authors/{id}/books", response_model=AuthorOut)
    async def add(id: int, book: BookIn, db: Db):
        async with db.begin():
            a = await db.get_one(Author, id, options=[selectinload(Author.books)], with_for_update=True)
            a.books = a.books[-3:] + [Book(title=book.title)]
        return a

    @app.delete("/authors/{id}", status_code=204)
    async def remove(id: int, db: Db):
        a = await db.get(Author, id, options=[selectinload(Author.books)])
        if a is None:
            raise HTTPException(404, "no such author")
        await db.delete(a)
        await db.commit()

    @app.get("/numbers")
    async def numbers(n: int = 100):
        async def lines():
            async with Session() as s:
                async for part in (await s.stream_scalars(select(func.generate_series(1, n)))).partitions(100):
                    yield "".join(f"{k}," for k in part)
        return StreamingResponse(lines(), media_type="text/plain")

    @app.get("/slow")
    async def slow(db: Db):
        try:
            async with asyncio.timeout(0.05):
                await db.scalar(text("SELECT pg_sleep(5)"))
        except TimeoutError:
            return {"timeout": True}

    @app.get("/wrong")
    async def wrong(db: Db):
        try:
            await db.execute(text("SELECT * FROM nothing"))
        except DBAPIError as e:
            await db.rollback()
            return {"error": e.orig.sqlstate, "then": await db.scalar(select(1))}

    @app.get("/state")
    async def state():
        await asyncio.sleep(0.1)
        return {"checked out": engine.pool.checkedout(), "tasks": len(tasks_done)}
    return app


if URL:
    app = make_app()


def show(label, r):
    print(label, r.status_code, r.headers.get("content-type"), r.text if len(r.text) < 700 else r.text[:700] + "...")


async def answers(client):
    for name, books in ("ann", ["A", "B"]), ("bob", []), ("cid é😀", ["C"]), ("dan", ["D", "E", "F"]):
        show("post", await client.post("/authors", json={"name": name, "books": [{"title": b} for b in books]}))
    show("taken", await client.post("/authors", json={"name": "ann"}))
    show("invalid", await client.post("/authors", json={"name": "x", "books": [{"title": ""}, {}]}))
    for path in "/authors", "/authors?skip=3&limit=10", "/authors/1", "/authors/99", "/numbers", "/numbers?n=5000", "/wrong", "/slow", "/state":
        show(path, await client.get(path))
    # uvicorn closes the connection after this answer, so it has a client of its own.
    async with httpx.AsyncClient(base_url=client.base_url, trust_env=False) as other:
        show("too large", await other.get("/authors/9999999999"))
    show("add", await client.put("/authors/1/books", json={"title": "new"}))
    show("delete", await client.delete("/authors/4"))
    show("again", await client.delete("/authors/4"))
    many = await asyncio.gather(*[client.get(f"/authors/{i % 3 + 1}") for i in range(60)])
    print("many", [r.json()["id"] for r in many] == [i % 3 + 1 for i in range(60)])
    made = await asyncio.gather(*[client.post("/authors", json={"name": f"name {i}", "books": [{"title": "t"}]}) for i in range(60)])
    print("made", sorted({r.status_code for r in made}), len({r.json()["id"] for r in made}))
    same = await asyncio.gather(*[client.post("/authors", json={"name": "only one"}) for i in range(60)])
    print("same", sorted(r.status_code for r in same))
    slow = await asyncio.gather(*[client.get("/slow") for i in range(30)])
    print("slow", {r.text for r in slow})
    show("state", await client.get("/state"))
    show("openapi", await client.get("/openapi.json"))


class Client:
    """One connection with keep-alive. httpx takes more time for a request than the server."""
    def __init__(self, port):
        self.port, self.writer = port, None

    async def ask(self, method, path, body=None):
        if self.writer is None:
            self.reader, self.writer = await asyncio.open_connection("127.0.0.1", self.port)
        data = b"" if body is None else json.dumps(body).encode()
        self.writer.write(f"{method} {path} HTTP/1.1\r\nHost: test\r\nContent-Type: application/json\r\nContent-Length: {len(data)}\r\n\r\n".encode() + data)
        head = (await self.reader.readuntil(b"\r\n\r\n")).decode().lower()
        status, answer = int(head.split(" ", 2)[1]), b""
        if m := re.search(r"\r\ncontent-length: (\d+)", head):
            answer = await self.reader.readexactly(int(m[1]))
        elif "\r\ntransfer-encoding: chunked" in head:
            while size := int(await self.reader.readline(), 16):
                answer += await self.reader.readexactly(size)
                await self.reader.readexactly(2)
            await self.reader.readexactly(2)
        if "\r\nconnection: close" in head:
            self.close()
        return status, answer.decode()

    def close(self):
        if self.writer is not None:
            self.writer.close()
            self.writer = None


async def load(port, n, first):
    """n requests of every kind, 60 at a time; each answer is checked."""
    numbers = iter(range(first, first + n))
    wrong = []

    async def worker(who):
        c = Client(port)
        r = random.Random(first + who)
        while time.perf_counter() - start < 50 and (k := next(numbers, None)) is not None:
            match r.randrange(20):
                case 0 | 1:
                    status, a = await c.ask("POST", "/authors", {"name": f"load {k}", "books": [{"title": f"t{j}"} for j in range(3)]})
                    ok = status == 201 and len(json.loads(a)["books"]) == 3 and (await c.ask("DELETE", f"/authors/{json.loads(a)['id']}"))[0] == 204
                case 2:
                    status, a = await c.ask("GET", "/numbers?n=500")
                    ok = a == "".join(f"{j}," for j in range(1, 501))
                case 3:
                    status, a = await c.ask("GET", "/wrong")
                    ok = json.loads(a) == {"error": "42P01", "then": 1}
                case 4 | 5:
                    status, a = await c.ask("PUT", "/authors/2/books", {"title": str(k)})
                    ok = status == 200 and json.loads(a)["books"][-1]["title"] == str(k)
                case 6 if k % 5 == 0:
                    status, a = await c.ask("GET", "/slow")
                    ok = json.loads(a) == {"timeout": True}
                case 7 | 8 | 9:
                    status, a = await c.ask("GET", "/authors?limit=10")
                    ok = status == 200 and len(json.loads(a)) == 10
                case _:
                    status, a = await c.ask("GET", f"/authors/{k % 3 + 1}")
                    ok = status == 200 and json.loads(a)["id"] == k % 3 + 1
            if not ok:
                wrong.append((k, status, a[:200]))
        c.close()
    start = time.perf_counter()
    await asyncio.gather(*map(worker, range(60)))
    seconds = time.perf_counter() - start
    if next(numbers, None) is not None:
        raise RuntimeError(f"too slow: {seconds:.0f} s were not enough for {n} requests")
    return n / seconds, wrong


def memory(pid):
    return int(subprocess.run(["/bin/ps", "-o", "rss=", "-p", str(pid)], capture_output=True, text=True).stdout) / 1024


async def main():
    a = argparse.ArgumentParser()
    a.add_argument("url", help="without a password")
    a.add_argument("--password-file", default="")
    a.add_argument("--load", type=int, default=0)
    a.add_argument("--uvicorn", action="store_true", help="on orochi, too")
    o = a.parse_args()
    url = address(o.url, o.password_file)
    schema = "web_" + secrets.token_hex(6)
    db = await asyncpg.connect(host=url.host, port=url.port, user=url.username, password=url.password, database=url.database)
    await db.execute("CREATE SCHEMA " + schema)
    serve = ["-m", "uvicorn", "--no-access-log"] if o.uvicorn or sys.implementation.name != "orochi" else ["-m", "orochi.serve"]
    here = os.path.dirname(os.path.abspath(__file__))
    env = os.environ | {"ASYNC_PG_URL": o.url, "ASYNC_PG_PASSWORD_FILE": o.password_file, "ASYNC_PG_SCHEMA": schema, "PYTHONPATH": here + os.pathsep + os.environ.get("PYTHONPATH", "")}
    server = await asyncio.create_subprocess_exec(sys.executable, "-B", *serve, "--host", "127.0.0.1", "--port", "0", NAME + ":app", env=env, stderr=asyncio.subprocess.PIPE, stdout=asyncio.subprocess.DEVNULL)
    log, there = [], asyncio.get_running_loop().create_future()

    async def read():
        async for line in server.stderr:
            log.append(line.decode())
            if (m := re.search(r"http://127\.0\.0\.1:(\d+)", log[-1])) and not there.done():
                there.set_result(int(m[1]))
        if not there.done():
            there.set_exception(RuntimeError("the server did not start:\n" + "".join(log)))
    reader = asyncio.create_task(read())
    left = "SELECT count(*) FROM pg_stat_activity WHERE application_name = $1"
    try:
        port = await asyncio.wait_for(there, 60)
        async with httpx.AsyncClient(base_url=f"http://127.0.0.1:{port}", trust_env=False, timeout=60, limits=httpx.Limits(max_connections=60)) as client:
            await answers(client)
            done = 0
            for goal in [2000, *range(5000, o.load + 1, 5000)] if o.load else []:
                rate, wrong = await load(port, goal - done, done)
                done = goal
                await asyncio.sleep(10)  # the server gets a rest between two parts
                state = (await client.get("/state")).json()
                print(f"{done} requests, {rate:.0f} per second, {memory(server.pid):.0f} MB, wrong {len(wrong)} {wrong[:2]}, checked out {state['checked out']}, sessions of the server {await db.fetchval(left, schema)}", file=sys.stderr, flush=True)
    finally:
        if server.returncode is None:
            server.send_signal(signal.SIGTERM)
        await asyncio.wait_for(server.wait(), 60)
        await reader
        for _ in range(100):
            if not (n := await db.fetchval(left, schema)):
                break
            await asyncio.sleep(0.05)
        print("connections left", n, "rows", await db.fetchval(f"SELECT count(*) FROM {schema}.authors") if not o.load else "")
        problems = [line for line in log if re.search("error|exception|traceback|warning", line, re.I)]
        print("problems in the log", len(problems), file=sys.stderr if problems else sys.stdout)
        sys.stderr.write("".join(log[-60:]) if problems else "")
        await db.execute(f"DROP SCHEMA {schema} CASCADE")
        await db.close()


if __name__ == "__main__":
    asyncio.run(main())
