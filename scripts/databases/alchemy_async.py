"""SQLAlchemy's asyncio engine through aiomysql with a real MySQL server: Core, sessions, streams, pools, errors, cancellation, lost connections. It needs greenlet."""
import asyncio
import datetime
import decimal
import ssl
import sys

import pymysql
import sqlalchemy as sa
from sqlalchemy import ForeignKey, String, func, insert, select, text, update
from sqlalchemy.ext.asyncio import AsyncAttrs, async_scoped_session, async_sessionmaker, create_async_engine
from sqlalchemy.orm import DeclarativeBase, Mapped, joinedload, mapped_column, relationship, selectinload

from common import database, number, real, show, title


class Base(AsyncAttrs, DeclarativeBase):
    pass


class User(Base):
    __tablename__ = 'users'
    id: Mapped[int] = mapped_column(primary_key=True)
    name: Mapped[str] = mapped_column(String(50), unique=True)
    born: Mapped[datetime.date | None]
    money: Mapped[decimal.Decimal | None] = mapped_column(sa.Numeric(12, 2))
    more: Mapped[dict | None] = mapped_column(sa.JSON)
    posts: Mapped[list['Post']] = relationship(back_populates='user', order_by='Post.id', cascade='all, delete-orphan')


class Post(Base):
    __tablename__ = 'posts'
    id: Mapped[int] = mapped_column(primary_key=True)
    title: Mapped[str] = mapped_column(String(100))
    user_id: Mapped[int] = mapped_column(ForeignKey('users.id'))
    user: Mapped[User] = relationship(back_populates='posts')


async def tried(name, wait):
    try:
        result = await wait
        print(f'  {name}: {show(result)}')
        return result
    except Exception as e:
        print(f'  {name}: ! {type(e).__qualname__}', number(e.orig) if getattr(e, 'orig', None) else '')


async def main(place):
    context = ssl.create_default_context()
    context.check_hostname, context.verify_mode = False, ssl.CERT_NONE
    url = sa.URL.create('mysql+aiomysql', place.user, place.password, place.host, place.port, place.database, {'charset': 'utf8mb4'})
    engine = create_async_engine(url, pool_size=3, max_overflow=1, connect_args={'ssl': context})
    sessions = async_sessionmaker(engine, expire_on_commit=False)

    title('core')
    async with engine.begin() as c:
        await c.run_sync(Base.metadata.create_all)
        print(' ', await c.run_sync(lambda c: sorted(sa.inspect(c).get_table_names())), [k['name'] for k in await c.run_sync(lambda c: sa.inspect(c).get_columns('users'))])
        r = await c.execute(insert(User), [{'name': f'u{i}', 'born': datetime.date(2000, 1, i + 1), 'money': decimal.Decimal(i) / 4, 'more': {'n': [i, None, 'é😀']}} for i in range(20)])
        print(' ', r.rowcount)
    async with engine.connect() as c:
        print(' ', (await c.execute(select(User.name, User.born, User.money, User.more).where(User.id < 4).order_by(User.id))).all())
        async with c.stream(select(User.id).order_by(User.id).execution_options(yield_per=7)) as rows:
            print(' ', [list(p) async for p in rows.scalars().partitions()])
        await tried('unique', c.execute(insert(User).values(name='u1')))
        await tried('after it', c.scalar(select(func.count(User.id))))
        await c.rollback()
        await tried('syntax', c.execute(text('SELEC 1')))
        await tried('no table', c.execute(text('SELECT * FROM nothing')))
        async with c.begin_nested() as nested:
            await c.execute(update(User).values(money=5))
            await nested.rollback()
        print(' ', await c.scalar(select(func.sum(User.money))))

    title('sessions')
    async with sessions() as s:
        s.add(User(name='new', posts=[Post(title=f't{i}') for i in range(3)]))
        await s.commit()
    async with sessions() as s:
        for option in (selectinload(User.posts), joinedload(User.posts)):
            u = (await s.scalars(select(User).where(User.name == 'new').options(option).execution_options(populate_existing=True))).unique().one()
            print(' ', u.name, [p.title for p in u.posts])
    async with sessions() as s:
        u = (await s.scalars(select(User).where(User.name == 'new'))).one()

        async def lazy():
            return u.posts
        await tried('lazy', lazy())
        print(' ', [p.title for p in await u.awaitable_attrs.posts], await s.run_sync(lambda s: len(s.identity_map)))
        await s.delete(u.posts[0])
        await s.flush()
        await s.refresh(u, ['posts'])
        print(' ', len(u.posts))
        await s.rollback()
        s.add(User(name='new'))
        await tried('flush', s.flush())
        await tried('inactive', s.execute(select(1)))
        await s.rollback()
        print(' ', await s.scalar(select(func.count(Post.id))))
    scoped = async_scoped_session(sessions, scopefunc=asyncio.current_task)

    async def work(who):
        for i in range(5):
            scoped.add(Post(title=f'w{who}', user_id=1))
            await scoped.commit()
        n = await scoped.scalar(select(func.count(Post.id)).where(Post.title == f'w{who}'))
        await scoped.remove()
        return n
    print(' ', await asyncio.gather(*map(work, range(12))), engine.pool.checkedout(), engine.pool.size())

    title('ends')
    try:
        async with asyncio.timeout(0.4), engine.connect() as c:
            await c.execute(text('SELECT SLEEP(3)'))
    except TimeoutError:
        print('  timeout', engine.pool.checkedout())
    async with engine.connect() as c, engine.connect() as other:
        n = await c.scalar(text('SELECT CONNECTION_ID()'))
        await other.execute(text(f'KILL {n}'))
        try:
            await c.execute(text('SELECT 1'))
        except sa.exc.OperationalError as e:
            print('  killed', e.connection_invalidated)
        await c.rollback()
        print(' ', await c.scalar(text('SELECT 1')), await c.scalar(text('SELECT CONNECTION_ID()')) != n)
    full = [await engine.connect() for _ in range(4)]
    small = create_async_engine(url, pool_size=1, max_overflow=0, pool_timeout=0.2, connect_args={'ssl': context})
    async with small.connect():
        await tried('pool is empty', small.connect().start())
    await small.dispose()
    for c in full:
        await c.close()
    wrong = create_async_engine(url.set(password='wrong'), connect_args={'ssl': context})
    await tried('refused', wrong.connect().start())
    await wrong.dispose()
    await engine.dispose()


def once(statement):
    c = pymysql.connect(host=server.host, port=server.port, user=server.user, password=server.password, ssl={'verify_mode': 'none'}, autocommit=True)
    c.cursor().execute(statement)
    c.close()


server = real('mysql')
if server is None:
    sys.exit('this program needs compare.py --mysql')
with database(server, once) as place:
    asyncio.run(main(place))
