# Databases: SQLite, PostgreSQL and MySQL

Python programs on orochi can use SQLite, PostgreSQL and MySQL, directly or through SQLAlchemy, also with asyncio and under FastAPI. The drivers in this table work; the name in the last column goes into the URL of SQLAlchemy:

| Database | Driver | How to get it | SQLAlchemy URL |
|---|---|---|---|
| SQLite | `sqlite3` | A part of orochi | `sqlite:///file.db` |
| | aiosqlite, for asyncio | `pip install aiosqlite` | `sqlite+aiosqlite:///file.db` |
| PostgreSQL | asyncpg, for asyncio | A part of orochi | `postgresql+asyncpg://` |
| | pg8000 | `pip install pg8000` | `postgresql+pg8000://` |
| MySQL | PyMySQL | `pip install pymysql` | `mysql+pymysql://` |
| | aiomysql, for asyncio | `pip install aiomysql` | `mysql+aiomysql://` |

psycopg, psycopg2 and mysqlclient do not work, because they are C extensions. They are also what SQLAlchemy takes when the URL names no driver: `postgresql://` ends with `No module named 'psycopg'` and `mysql://` with `No module named 'MySQLdb'`. Write the driver into the URL.

asyncpg has compiled parts, and so have greenlet, which SQLAlchemy uses for asyncio, and cryptography, which the MySQL drivers use for some logins. orochi has these three [built in](packages.md#compiled-packages-that-work), so there is nothing to install for them.

## PostgreSQL

```python
import asyncio
import os

import asyncpg


async def main():
    db = await asyncpg.connect(os.environ["DATABASE_URL"])  # postgresql://user:password@host/database
    await db.execute("CREATE TABLE tea (name text, price integer)")
    await db.executemany("INSERT INTO tea VALUES ($1, $2)", [("sencha", 300), ("matcha", 900)])
    for row in await db.fetch("SELECT name, price FROM tea WHERE price > $1", 400):
        print(row["name"], row["price"])
    await db.close()


asyncio.run(main())
```

pg8000 is the driver for programs without asyncio:

```python
import os
from contextlib import closing

import pg8000.dbapi

with closing(pg8000.dbapi.connect(host=os.environ["DB_HOST"], user=os.environ["DB_USER"],
                                  password=os.environ["DB_PASSWORD"], database=os.environ["DB_NAME"])) as db:
    with closing(db.cursor()) as cursor:
        cursor.execute("SELECT name, price FROM tea WHERE price > %s", (400,))
        print(cursor.fetchall())
```

## MySQL

```python
import os

import pymysql

with pymysql.connect(host=os.environ["DB_HOST"], user=os.environ["DB_USER"],
                     password=os.environ["DB_PASSWORD"], database=os.environ["DB_NAME"]) as db:
    with db.cursor() as cursor:
        cursor.execute("CREATE TABLE tea (name VARCHAR(20), price INT)")
        cursor.executemany("INSERT INTO tea VALUES (%s, %s)", [("sencha", 300), ("matcha", 900)])
        db.commit()
        cursor.execute("SELECT name, price FROM tea WHERE price > %s", (400,))
        print(cursor.fetchall())
```

aiomysql has the same methods as coroutines, and a pool (`aiomysql.create_pool`). Its extra for SQLAlchemy, `aiomysql.sa`, does not work with SQLAlchemy 2, on CPython either; use SQLAlchemy's own asyncio engine.

## SQLAlchemy

SQLAlchemy 2.1 and 2.0 work with Core, the ORM, reflection, pools, and the asyncio extension. Its optional compiled modules are not used.

```python
import os

from sqlalchemy import String, create_engine, select
from sqlalchemy.orm import DeclarativeBase, Mapped, Session, mapped_column


class Base(DeclarativeBase):
    pass


class Item(Base):
    __tablename__ = "items"
    name: Mapped[str] = mapped_column(String(50), primary_key=True)
    price: Mapped[int]


engine = create_engine(os.environ["DATABASE_URL"])  # mysql+pymysql://... or postgresql+pg8000://...
Base.metadata.create_all(engine)
with Session(engine) as session:
    session.add_all([Item(name="tea", price=300), Item(name="coffee", price=450)])
    session.commit()
    print(session.scalars(select(Item.name).where(Item.price > 400)).all())
```

### With asyncio and FastAPI

`create_async_engine` and `AsyncSession` work as on CPython, with asyncpg, aiomysql and aiosqlite:

```python title="main.py"
import os
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from typing import Annotated

from fastapi import Depends, FastAPI
from sqlalchemy import String, select
from sqlalchemy.ext.asyncio import AsyncSession, async_sessionmaker, create_async_engine
from sqlalchemy.orm import DeclarativeBase, Mapped, mapped_column


class Base(DeclarativeBase):
    pass


class Item(Base):
    __tablename__ = "items"
    name: Mapped[str] = mapped_column(String(50), primary_key=True)
    price: Mapped[int]


engine = create_async_engine(os.environ["DATABASE_URL"])  # postgresql+asyncpg://...
sessions = async_sessionmaker(engine, expire_on_commit=False)


async def create_tables() -> None:
    async with engine.begin() as db:
        await db.run_sync(Base.metadata.create_all)
    await engine.dispose()


async def session() -> AsyncIterator[AsyncSession]:
    async with sessions() as s:
        yield s


@asynccontextmanager
async def lifespan(app: FastAPI):
    yield
    await engine.dispose()  # close the connections at the end


app = FastAPI(lifespan=lifespan)


@app.post("/items/{name}")
async def add(name: str, price: int, db: Annotated[AsyncSession, Depends(session)]) -> None:
    db.add(Item(name=name, price=price))
    await db.commit()


@app.get("/items")
async def items(db: Annotated[AsyncSession, Depends(session)], above: int = 0) -> list[str]:
    return list(await db.scalars(select(Item.name).where(Item.price > above)))
```

```console
$ .venv/bin/orochi -c "import asyncio, main; asyncio.run(main.create_tables())"
$ .venv/bin/orochi -m orochi.serve --interpreters 4 main:app
```

[Several interpreters](web.md#several-interpreters-share-the-requests) are like several worker processes of another server:

- Create the tables once, before the server starts, as here or with a migration tool. Interpreters that all do it when the application starts get in each other's way.
- Each interpreter has an engine and a pool of its own. SQLAlchemy's pool opens up to 15 connections, so 4 interpreters can open 60. Compare that with the limit of the server.

A query that waits holds a greenlet, which takes about 28 KB in orochi. Ten thousand queries that wait at the same time take about 280 MB.

## Check the server's certificate

The drivers do the same as on CPython here, and that is less than one may expect: by default, none of them checks the server's certificate. A context from `ssl.create_default_context` checks the authority, the dates and the host name:

```python
import ssl

context = ssl.create_default_context(cafile="ca.pem")

pymysql.connect(..., ssl=context)
aiomysql.connect(..., ssl=context)
pg8000.dbapi.connect(..., ssl_context=context)
asyncpg.connect(..., ssl=context)
create_engine("mysql+pymysql://...", connect_args={"ssl": context})
create_engine("postgresql+pg8000://...", connect_args={"ssl_context": context})
create_async_engine("postgresql+asyncpg://...", connect_args={"ssl": context})
```

- With `ssl_ca="ca.pem"` alone, PyMySQL accepts the certificate of any authority. It checks only with `ssl_verify_cert=True`, and the host name only with `ssl_verify_identity=True` too.
- pg8000 and asyncpg encrypt the connection when the server offers that, but without any check. For pg8000 that holds with `ssl_context=True` too.
- A URL for asyncpg itself takes `?sslmode=require`. In a URL for SQLAlchemy it is `?ssl=require` instead.

## In a sandbox

A sandbox can reach one database server and nothing else. `Net` names its address and port, and `Read` the folder of the packages:

```go
interp, err := orochi.New(orochi.Options{
	Path: []string{"/srv/packages"},
	Sandbox: &orochi.Sandbox{
		Read: []string{"/srv/packages"},
		Net:  []string{"10.0.0.5:5432"},
	},
})
```

- The rule is for the host and the port. Which databases and tables the code can reach on that server is decided by the rights of the database user, so give the sandbox a user of its own.
- `localhost` needs two entries, `localhost:5432` and `127.0.0.1:5432`: a name alone allows public addresses only.
- A refused connection is a `PermissionError`. asyncpg raises it as it is. The other drivers wrap it in an error of their own, and with pg8000 and aiomysql it is the `__cause__` of that error.
- `Read` has to name the real folder. A package that is a symbolic link to a place outside of it is not found.
- asyncpg looks for certificates in `~/.postgresql`. In a sandbox that may not read that folder they count as missing, so `sslmode=require` encrypts the connection without a check of the server's certificate. To have it checked, name the file with `sslrootcert` and add it to `Read`, or pass a context.

## In a Go program

The `orochi` command has the built-in packages. A Go program that embeds orochi names those that it needs:

```go
import (
	_ "github.com/i2y/orochi/asyncpg"
	_ "github.com/i2y/orochi/cryptography"
	_ "github.com/i2y/orochi/greenlet"
)
```

## What is different from CPython

- **Close what you open.** orochi has no reference counts, so a cursor or a connection that you just drop stays open until the garbage collector finds it. Use `with` or `close()`. This matters most for unbuffered cursors (`SSCursor`), which keep the connection busy.
- For the same reason, an ORM session can know objects for longer that nothing else refers to any more. Within one transaction, such an object may keep the values with which it was read. `session.expire_all()` or a new session reads them again.
- Each `commit()` goes through all objects that the session knows, also through those. Give each request or job a session of its own, as SQLAlchemy recommends. orochi runs its garbage collector more often while a program makes many such objects, but a session that lives long and commits often still gets slower with those that wait; `session.expunge_all()` after a commit forgets them.
- SQLObject works, except for `sqlobject.versioning` with a versioned class that has subclasses.

## What was tested

The outputs of the same programs on orochi and on CPython were compared line by line, with PostgreSQL 17 and MySQL 8.0.46:

| Package | Version | What was compared |
|---|---|---|
| PyMySQL, aiomysql | 1.1.2, 0.3.2 | Logins, types, cursors, transactions, errors, TLS |
| pg8000 | 1.31.8 | The same |
| asyncpg | 0.32.0 | Queries, prepared statements, cursors, `COPY`, listeners, pools, types, errors |
| SQLAlchemy | 2.1.10 and 2.0.44 | The SQL of Core and DDL for six databases, the ORM on SQLite, programs on both servers, and SQLAlchemy's own tests for dialects |
| SQLObject | 3.14.0 | Its own test suite: 274 of 282 tests pass; the 8 others are those of `sqlobject.versioning` |

Each of SQLAlchemy's tests for dialects gives the same result on both interpreters. On each database, about 700 of them run, and 50 to 60 of these fail on both.

SQLObject's tests ran on SQLite. The checks of certificates ran against small test servers, not against PostgreSQL and MySQL themselves. MariaDB and other versions of the servers were not tested.
