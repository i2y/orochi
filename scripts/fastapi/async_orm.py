"""An application whose routes use an AsyncSession over aiosqlite, in process and behind uvicorn.

It needs sqlalchemy and aiosqlite, and greenlet for the original: compare.py --path DIR ... async_orm
"""
import asyncio
import os
import tempfile
import threading
from contextlib import asynccontextmanager
from typing import Annotated

import httpx
import uvicorn
from fastapi import BackgroundTasks, Depends, FastAPI, HTTPException, Request
from fastapi.responses import StreamingResponse
from pydantic import BaseModel, ConfigDict, Field
from sqlalchemy import ForeignKey, func, select
from sqlalchemy.exc import IntegrityError, MissingGreenlet
from sqlalchemy.ext.asyncio import AsyncSession, async_sessionmaker, create_async_engine
from sqlalchemy.orm import DeclarativeBase, Mapped, mapped_column, relationship, selectinload

log = []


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
    author_id: Mapped[int] = mapped_column(ForeignKey("authors.id"))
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


def make_app(path):
    engine = create_async_engine(f"sqlite+aiosqlite:///{path}", pool_size=4, max_overflow=2)
    Session = async_sessionmaker(engine, expire_on_commit=False)

    @asynccontextmanager
    async def lifespan(app):
        async with engine.begin() as conn:
            await conn.run_sync(Base.metadata.create_all)
        log.append("started")
        yield
        await engine.dispose()
        log.append("stopped")

    app = FastAPI(lifespan=lifespan)

    async def session():
        async with Session() as s:
            try:
                yield s
            except Exception as e:
                log.append("rolled back for " + type(e).__name__)
                await s.rollback()
                raise
    Db = Annotated[AsyncSession, Depends(session)]

    @app.post("/authors", response_model=AuthorOut, status_code=201)
    async def create(author: AuthorIn, db: Db, tasks: BackgroundTasks):
        a = Author(name=author.name, books=[Book(title=b.title) for b in author.books])
        db.add(a)
        try:
            await db.commit()
        except IntegrityError:
            raise HTTPException(409, "the name is taken")
        tasks.add_task(count, author.name)
        return a

    async def count(name):
        async with Session() as s:
            await s.scalar(select(func.count(Author.id)))
            log.append("task for " + name)

    @app.get("/authors", response_model=list[AuthorOut])
    async def authors(db: Db, skip: int = 0, limit: int = 3):
        return (await db.scalars(select(Author).options(selectinload(Author.books)).order_by(Author.id).offset(skip).limit(limit))).all()

    @app.get("/authors/{id}", response_model=AuthorOut)
    async def author(id: int, db: Db):
        a = await db.get(Author, id, options=[selectinload(Author.books)])
        if a is None:
            raise HTTPException(404, "no such author")
        return a

    @app.get("/lazy/{id}")
    async def lazy(id: int, db: Db):
        a = await db.get(Author, id)
        try:
            return len(a.books)
        except MissingGreenlet as e:
            return {"error": type(e).__name__}

    @app.delete("/authors/{id}", status_code=204)
    async def remove(id: int, db: Db):
        await db.delete(await db.get_one(Author, id))
        await db.commit()

    @app.get("/titles")
    async def titles():
        async def lines():
            async with Session() as s:
                async for title in await s.stream_scalars(select(Book.title).order_by(Book.id)):
                    yield title + "\n"
        return StreamingResponse(lines(), media_type="text/plain")

    @app.get("/sync")
    def in_thread(request: Request):
        return {"main": threading.current_thread() is threading.main_thread()}

    @app.get("/slow")
    async def slow(db: Db):
        try:
            async with asyncio.timeout(0.02):
                await db.scalar(select(func.count(Author.id)))
                await asyncio.sleep(5)
        except TimeoutError:
            return {"timeout": True, "in": db.in_transaction()}
    return app


def show(label, r):
    text = r.text
    print(label, r.status_code, r.headers.get("content-type"), text if len(text) < 700 else text[:700] + "...")


async def requests(client):
    for name, books in ("ann", ["A", "B"]), ("bob", []), ("cid", ["C"]), ("dan", ["D", "E", "F"]):
        show("post", await client.post("/authors", json={"name": name, "books": [{"title": b} for b in books]}))
    show("taken", await client.post("/authors", json={"name": "ann"}))
    show("invalid", await client.post("/authors", json={"name": "x", "books": [{"title": ""}, {}]}))
    show("list", await client.get("/authors"))
    show("page", await client.get("/authors?skip=3&limit=10"))
    show("one", await client.get("/authors/1"))
    show("none", await client.get("/authors/99"))
    show("lazy", await client.get("/lazy/1"))
    show("titles", await client.get("/titles"))
    show("delete", await client.delete("/authors/4"))
    show("titles", await client.get("/titles"))
    show("sync", await client.get("/sync"))
    show("slow", await client.get("/slow"))
    many = await asyncio.gather(*[client.get(f"/authors/{i % 3 + 1}") for i in range(60)])
    print("many", [r.json()["id"] for r in many] == [i % 3 + 1 for i in range(60)])
    made = await asyncio.gather(*[client.post("/authors", json={"name": f"name {i}", "books": [{"title": "t"}]}) for i in range(20)])
    print("made", sorted({r.status_code for r in made}), len({r.json()["id"] for r in made}))
    show("openapi", await client.get("/openapi.json"))


async def in_process(path):
    app = make_app(path)
    async with app.router.lifespan_context(app):
        async with httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url="http://test") as client:
            await requests(client)


async def behind_uvicorn(path):
    server = uvicorn.Server(uvicorn.Config(make_app(path), host="127.0.0.1", port=0, log_level="error"))
    task = asyncio.create_task(server.serve())
    while not server.started:
        await asyncio.sleep(0.01)
    port = server.servers[0].sockets[0].getsockname()[1]
    async with httpx.AsyncClient(base_url=f"http://127.0.0.1:{port}", trust_env=False, timeout=30) as client:
        await requests(client)
    server.should_exit = True
    await task


with tempfile.TemporaryDirectory() as d:
    for f in in_process, behind_uvicorn:
        print("##", f.__name__)
        asyncio.run(f(os.path.join(d, f.__name__ + ".db")))
        print(sorted(log))
        log.clear()
print("threads", threading.active_count())
