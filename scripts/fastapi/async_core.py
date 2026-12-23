"""SQLAlchemy's asyncio extension over aiosqlite, without a web application: queries, streams, sessions, events, pools, cancellation.

It needs sqlalchemy and aiosqlite, and greenlet for the original: compare.py --path DIR ... async_core
"""
import asyncio
import contextvars
import os
import sys
import tempfile
import warnings
from sqlalchemy import ForeignKey, String, event, exc, func, insert, select, text, update, delete, bindparam
from sqlalchemy.ext.asyncio import (AsyncAttrs, AsyncSession, async_object_session, async_scoped_session,
    async_sessionmaker, create_async_engine, close_all_sessions)
from sqlalchemy.orm import DeclarativeBase, Mapped, mapped_column, relationship, selectinload, joinedload
from sqlalchemy.pool import AsyncAdaptedQueuePool, NullPool, StaticPool
from sqlalchemy.util import await_only, greenlet_spawn


def show(label, *values):
    print(label, *[repr(v) for v in values])


class Base(AsyncAttrs, DeclarativeBase):
    pass


class User(Base):
    __tablename__ = "users"
    id: Mapped[int] = mapped_column(primary_key=True)
    name: Mapped[str] = mapped_column(String(50), unique=True)
    addresses: Mapped[list["Address"]] = relationship(back_populates="user", cascade="all, delete-orphan",
        order_by="Address.id")

    def __repr__(self):
        return f"User({self.id}, {self.name!r})"


class Address(Base):
    __tablename__ = "addresses"
    id: Mapped[int] = mapped_column(primary_key=True)
    email: Mapped[str]
    user_id: Mapped[int] = mapped_column(ForeignKey("users.id"))
    user: Mapped[User] = relationship(back_populates="addresses")

    def __repr__(self):
        return f"Address({self.id}, {self.email!r})"


async def raises(label, awaitable):
    try:
        r = await awaitable
    except BaseException as e:
        text_ = str(e).split("\n")[0]
        show(label + " raises " + type(e).__name__, text_, type(e.__cause__).__name__)
    else:
        show(label + " gives", r)


async def core(engine):
    print("## core")
    async with engine.begin() as conn:
        await conn.run_sync(Base.metadata.create_all)
        r = await conn.execute(insert(User), [{"name": n} for n in ("ann", "bob", "cid")])
        show("rowcount", r.rowcount)
        r = await conn.execute(insert(User).values(name="dan").returning(User.id, User.name))
        show("returning", r.all())
    async with engine.connect() as conn:
        r = await conn.execute(select(User.id, User.name).order_by(User.id))
        show("columns", list(r.keys()))
        show("first", r.first())
        show("scalar", await conn.scalar(select(func.count()).select_from(User)))
        show("scalars", (await conn.scalars(select(User.name).order_by(User.name.desc()))).all())
        show("in a transaction", conn.in_transaction(), conn.closed)
        await conn.rollback()
        show("after", conn.in_transaction())
        raw = await conn.get_raw_connection()
        show("driver", type(raw.driver_connection).__module__)
        show("sync", type(conn.sync_connection).__name__, conn.sync_engine is engine.sync_engine)
        await raises("duplicate", conn.execute(insert(User).values(name="ann")))
        await raises("no table", conn.execute(text("select * from nothing")))
        await raises("syntax", conn.exec_driver_sql("selec 1"))
    # A rollback, and savepoints.
    try:
        async with engine.begin() as conn:
            await conn.execute(insert(User).values(name="eve"))
            raise KeyError("rolls back")
    except KeyError as e:
        show("rolled back", e)
    async with engine.connect() as conn:
        async with conn.begin() as trans:
            await conn.execute(insert(User).values(name="fay"))
            nested = await conn.begin_nested()
            await conn.execute(insert(User).values(name="gus"))
            await nested.rollback()
            show("nested", nested.is_active, trans.is_active)
        show("names", (await conn.scalars(select(User.name).order_by(User.id))).all())


async def streaming(engine):
    print("## streaming")
    async with engine.connect() as conn:
        await conn.execute(text("create table numbers (n integer)"))
        await conn.execute(text("insert into numbers values (:n)"), [{"n": i} for i in range(2500)])
        await conn.commit()
        total = count = 0
        async with conn.stream(text("select n from numbers order by n")) as result:
            async for row in result:
                total += row.n
                count += 1
        show("rows", count, total)
        result = await conn.stream(text("select n from numbers order by n"))
        show("partitions", [len(p) async for p in result.partitions(1000)])
        result = await conn.stream(text("select n from numbers order by n"))
        show("fetchmany", [r[0] for r in await result.fetchmany(3)], (await result.fetchone())[0])
        show("scalars", [n async for n in result.scalars().yield_per(500)][-1])
        await result.close()
        result = await conn.stream_scalars(text("select n from numbers order by n limit 5"))
        show("all", await result.all())
        result = await conn.stream(text("select n, n * 2 as d from numbers limit 3"))
        show("mappings", [dict(m) async for m in result.mappings()])
        # Left before the end.
        async for row in await conn.stream(text("select n from numbers order by n")):
            if row.n == 10:
                break
        show("broken off at", row.n)
        await raises("one", (await conn.stream(text("select n from numbers"))).one())


async def orm(engine):
    print("## orm")
    Session = async_sessionmaker(engine, expire_on_commit=False)
    async with Session() as s, s.begin():
        s.add_all([User(name="kim", addresses=[Address(email="k1@x"), Address(email="k2@x")]),
                   User(name="lea", addresses=[Address(email="l1@x")])])
    async with Session() as s:
        r = await s.execute(select(User).options(selectinload(User.addresses)).where(User.name.in_(["kim", "lea"])).order_by(User.id))
        for u in r.scalars():
            show("user", u, u.addresses)
        r = await s.stream(select(User).order_by(User.id))
        show("stream", [u.name async for u in r.scalars()])
        kim = await s.scalar(select(User).where(User.name == "kim"))
        kim.name = "kimberly"
        show("dirty", list(s.dirty), s.in_transaction())
        await s.flush()
        await s.commit()
        show("object session", async_object_session(kim) is s)
        show("get", await s.get(User, kim.id), await s.get(User, 1000))
        await s.refresh(kim, ["addresses"])
        show("refreshed", kim.addresses)
        await s.delete(kim)
        await s.commit()
        show("addresses left", await s.scalar(select(func.count(Address.id))))
        merged = await s.merge(User(id=1, name="anna"))
        show("merged", merged)
        await s.rollback()
        show("run_sync", await s.run_sync(lambda sync: sorted(sync.scalars(select(User.name)))))
        r = await s.execute(update(User).where(User.name == "bob").values(name="bobby"))
        show("updated", r.rowcount)
        r = await s.execute(delete(User).where(User.name == "cid"))
        show("deleted", r.rowcount)
        await s.commit()
    # A lazy load outside the greenlet is refused; awaitable_attrs load it.
    async with AsyncSession(engine) as s:
        lea = await s.scalar(select(User).where(User.name == "lea"))
        try:
            lea.addresses
        except (exc.MissingGreenlet, exc.StatementError) as e:  # as it is in SQLAlchemy 2.0, or in one with the statement
            show("lazy load", "greenlet_spawn has not been called" in str(e))
        show("awaitable", await lea.awaitable_attrs.addresses)
        await s.commit()
        try:
            lea.name
        except (exc.MissingGreenlet, exc.StatementError) as e:
            show("expired", "greenlet_spawn has not been called" in str(e))
        show("awaitable", await lea.awaitable_attrs.name)
        await raises("integrity", failing(s))
        show("active", s.is_active)
        await s.rollback()
        show("active", s.is_active)
        async with s.begin_nested():
            s.add(User(name="mia"))
        show("mia", await s.scalar(select(User.id).where(User.name == "mia")) is not None)
    scoped = async_scoped_session(async_sessionmaker(engine), scopefunc=asyncio.current_task)

    async def in_task(name):
        s = scoped()
        same = scoped() is s
        n = await s.scalar(select(func.count()).select_from(User))
        await scoped.remove()
        return name, same, n
    show("scoped", await asyncio.gather(*[in_task(i) for i in range(3)]))
    await close_all_sessions()


async def failing(s):
    s.add(User(name="lea"))
    await s.flush()


async def events(engine):
    print("## events")
    seen = []

    @event.listens_for(engine.sync_engine, "before_cursor_execute")
    def before(conn, cursor, statement, parameters, context, executemany):
        # A listener is synchronous, but runs in the greenlet.
        cursor.execute("select 'from the listener'")
        seen.append((statement, cursor.fetchall()))

    @event.listens_for(engine.sync_engine, "connect")
    def connect(dbapi, record):
        async def collation(driver):
            await driver.create_function("twice", 1, lambda x: x * 2)
            return "ran"
        seen.append(dbapi.run_async(collation))
    async with engine.connect() as conn:
        show("twice", await conn.scalar(text("select twice(21)")))
    event.remove(engine.sync_engine, "before_cursor_execute", before)
    show("seen", seen)


async def pools(path):
    print("## pools")
    engine = create_async_engine(f"sqlite+aiosqlite:///{path}", pool_size=2, max_overflow=1, pool_timeout=0.05)
    show("pool", type(engine.pool).__name__, engine.pool.size())
    conns = [await engine.connect() for i in range(3)]
    show("out", engine.pool.checkedout(), engine.pool.overflow())
    await raises("a fourth", engine.connect().start())
    waiting = asyncio.ensure_future(use(engine))
    await asyncio.sleep(0)
    await conns.pop().close()
    show("waited", await waiting)
    for c in conns:
        await c.close()
    show("in", engine.pool.checkedin(), engine.pool.checkedout())
    show("many", sum(await asyncio.gather(*[use(create_async_engine(f"sqlite+aiosqlite:///{path}", poolclass=NullPool)) for i in range(10)])))
    engine2 = create_async_engine(f"sqlite+aiosqlite:///{path}", pool_size=3, pool_timeout=20)
    show("many of one pool", sum(await asyncio.gather(*[use(engine2) for i in range(40)])))
    show("in", engine2.pool.checkedin() <= 13, engine2.pool.checkedout())
    await engine2.dispose()
    await engine.dispose()
    static = create_async_engine("sqlite+aiosqlite://", poolclass=StaticPool)
    async with static.begin() as c:
        await c.execute(text("create table t (x)"))
    show("static", await use(static, "select count(*) + 5 from t"))
    await static.dispose()


async def use(engine, statement="select 1"):
    async with engine.connect() as c:
        await asyncio.sleep(0.001)
        return await c.scalar(text(statement))


async def cancellation(path):
    print("## cancellation")
    engine = create_async_engine(f"sqlite+aiosqlite:///{path}", pool_size=1, max_overflow=0)
    steps = []

    async def works():
        async with engine.connect() as c:
            raw = await c.get_raw_connection()
            await raw.driver_connection.create_function("slow", 1, slow)
            steps.append("began")
            try:
                await c.execute(text("select slow(0.1)"))
            except asyncio.CancelledError:
                steps.append("cancelled")
                raise
            finally:
                steps.append("finally")

    def slow(t):
        import time
        time.sleep(t)
        return t
    t = asyncio.create_task(works())
    while not steps:
        await asyncio.sleep(0.001)
    await asyncio.sleep(0.02)
    t.cancel()
    await raises("the task", t)
    show("steps", steps)
    show("checked out", engine.pool.checkedout())
    show("used again", await use(engine))
    # A time limit.
    steps.clear()
    try:
        async with asyncio.timeout(0.03):
            await works()
    except TimeoutError as e:
        show("timeout", steps, type(e.__cause__ or e.__context__).__name__)
    show("used again", await use(engine))
    # One of a group fails.
    steps.clear()

    async def fails():
        while not steps:
            await asyncio.sleep(0.001)
        raise ValueError("another task")
    try:
        async with asyncio.TaskGroup() as g:
            g.create_task(works())
            g.create_task(fails())
    except* ValueError as e:
        show("group", e.exceptions, steps)
    await engine.dispose()


async def greenlets():
    print("## greenlet_spawn")
    var = contextvars.ContextVar("var", default="unset")

    def sync(n, *, deep=0):
        if deep:
            return sync(n, deep=deep - 1)
        values = []
        for i in range(n):
            values.append(await_only(later(i)))
        var.set("in the greenlet")
        try:
            await_only(later("x", ValueError("from the coroutine")))
        except ValueError as e:
            values.append(repr(e))
        return values

    async def later(x, error=None):
        await asyncio.sleep(0)
        if error:
            raise error
        return x * 2
    show("spawned", await greenlet_spawn(sync, 3, deep=50))
    show("the context", var.get())
    await raises("raises", greenlet_spawn(lambda: 1 // 0))
    await raises("without await", greenlet_spawn(lambda: 1, _require_await=True))
    c = later(1)
    try:
        await_only(c)
    except exc.MissingGreenlet as e:
        show("outside", str(e).split("(Background")[0])
    show("closed", c.cr_frame)
    show("many", sum(sum(v[:3]) for v in await asyncio.gather(*[greenlet_spawn(sync, 3) for i in range(200)])))


async def main():
    with tempfile.TemporaryDirectory() as d:
        path = os.path.join(d, "test.db")
        engine = create_async_engine(f"sqlite+aiosqlite:///{path}")
        show("engine", str(engine.url).replace(d, "D"), engine.dialect.is_async, engine.driver)
        await core(engine)
        await streaming(engine)
        await orm(engine)
        await engine.dispose()
        await events(engine)
        await engine.dispose()
        await pools(path)
        await cancellation(path)
        await greenlets()

warnings.simplefilter("error")
asyncio.run(main())
print("done")
