"""SQLAlchemy's asyncio engine through asyncpg with a real PostgreSQL server: types, Core, errors, transactions, sessions, streams, pools, reflection, lost connections.

It works in a schema with a name of its own in the database of --postgresql. CPython needs greenlet and the compiled asyncpg, which orochi must not have on its
path, since both are parts of it. So compare.py runs twice: with --save for CPython, and with --against for orochi without these two on a --path.
"""
import asyncio
import builtins
import datetime as dt
import decimal
import enum
import ipaddress
import secrets
import sys
import uuid

import asyncpg
import sqlalchemy as sa
from sqlalchemy import ForeignKey, String, func, insert, select, text, update
from sqlalchemy.dialects import postgresql as pg
from sqlalchemy.ext.asyncio import AsyncAttrs, async_scoped_session, async_sessionmaker, create_async_engine
from sqlalchemy.orm import DeclarativeBase, Mapped, joinedload, mapped_column, relationship, selectinload

import common
from common import real, show, title


def print(*values):
    builtins.print(common.clean(' '.join(map(str, values))))


class Color(enum.Enum):
    RED = 1
    BLUE = 2


class Base(AsyncAttrs, DeclarativeBase):
    pass


class User(Base):
    __tablename__ = 'users'
    id: Mapped[int] = mapped_column(primary_key=True)
    name: Mapped[str] = mapped_column(String(50), unique=True)
    born: Mapped[dt.date | None]
    money: Mapped[decimal.Decimal | None] = mapped_column(sa.Numeric(12, 2))
    more: Mapped[dict | None] = mapped_column(pg.JSONB)
    color: Mapped[Color | None]
    tags: Mapped[list[str] | None] = mapped_column(pg.ARRAY(String))
    posts: Mapped[list['Post']] = relationship(back_populates='user', order_by='Post.id', cascade='all, delete-orphan')
    __table_args__ = (sa.CheckConstraint('money >= 0', name='money_positive'), sa.Index('by_born', 'born', postgresql_where=text('born IS NOT NULL')))


class Post(Base):
    __tablename__ = 'posts'
    id: Mapped[int] = mapped_column(sa.BigInteger, sa.Identity(), primary_key=True)
    title: Mapped[str] = mapped_column(String(100), comment='what it is')
    user_id: Mapped[int] = mapped_column(ForeignKey('users.id', ondelete='CASCADE'))
    user: Mapped[User] = relationship(back_populates='posts')


UTC = dt.timezone.utc
VALUES = [
    (sa.SmallInteger, [-32768, 32767]), (sa.Integer, [-2**31, 0]), (sa.BigInteger, [2**63 - 1]), (sa.Boolean, [True, False]),
    (sa.Float, [0.1, float('inf'), -0.0]), (pg.REAL, [0.5]), (sa.Numeric(20, 5), [decimal.Decimal('-12345.67890'), decimal.Decimal('0E-5')]), (sa.Numeric(10, 2, asdecimal=False), [1.25]), (sa.Numeric, [decimal.Decimal('NaN'), decimal.Decimal('1E+50')]),
    (sa.String, ["it's é 😀 %s :x \\ \"", '']), (sa.Text, ['x' * 50]), (pg.CHAR(5), ['ab']), (sa.LargeBinary, [bytes(range(256)), b'']), (pg.BYTEA, [b'\0\xff']),
    (sa.Date, [dt.date(1, 1, 1), dt.date(9999, 12, 31)]), (sa.Time, [dt.time(23, 59, 59, 999999)]), (sa.Time(timezone=True), [dt.time(1, 2, tzinfo=UTC)]), (sa.DateTime, [dt.datetime(2026, 1, 2, 3, 4, 5, 6)]),
    (sa.DateTime(timezone=True), [dt.datetime(2026, 7, 1, 12, tzinfo=dt.timezone(dt.timedelta(hours=9)))]), (sa.Interval, [dt.timedelta(days=-3, seconds=5, microseconds=7)]), (pg.INTERVAL, [dt.timedelta(400)]),
    (sa.Uuid, [uuid.UUID(int=5)]), (sa.Uuid(as_uuid=False), ['00000000-0000-0000-0000-00000000000a']), (sa.JSON, [{'a': [1, None, 'é😀', 1.5]}, [], 'text', None]), (pg.JSONB, [{'b': {'c': True}}]),
    (pg.ARRAY(sa.Integer), [[1, None, 3], []]), (pg.ARRAY(sa.Integer, dimensions=2), [[[1, 2], [3, 4]]]), (pg.ARRAY(sa.Numeric(10, 2)), [[decimal.Decimal('1.50')]]), (pg.ARRAY(sa.Uuid), [[uuid.UUID(int=1)]]), (pg.ARRAY(sa.Enum(Color, name='color')), [[Color.RED, None]]), (sa.Enum(Color, name='color'), [Color.BLUE]),
    (pg.INET, ['10.0.0.1', ipaddress.ip_address('::1')]), (pg.CIDR, ['10.0.0.0/8']), (pg.MACADDR, ['08:00:2b:01:02:03']), (pg.BIT(4), [asyncpg.BitString('1010')]), (pg.BIT(varying=True), [asyncpg.BitString('1')]), (pg.OID, [4000000000]),
    (pg.INT4RANGE, [pg.Range(1, 5), pg.Range(None, 5), pg.Range(empty=True)]), (pg.NUMRANGE, [pg.Range(decimal.Decimal('1.5'), None, bounds='()')]), (pg.TSTZRANGE, [pg.Range(dt.datetime(2026, 1, 1, tzinfo=UTC), None)]), (pg.DATERANGE, [pg.Range(dt.date(2026, 1, 1), dt.date(2026, 2, 1), bounds='[]')]),
    (pg.INT8MULTIRANGE, [[pg.Range(1, 3), pg.Range(5, 9)], []]), (pg.TSVECTOR, ["'a':1 'b':2"]), (pg.DOMAIN('positive', sa.Integer, check=text('VALUE > 0'), create_type=False), [5]),
]


def sorts(e):
    orig = getattr(e, 'orig', None)
    first = f'{type(e).__module__}.{type(e).__qualname__}'
    if orig is None:
        return f'{first}: {str(e).splitlines()[0] if str(e) else ""}'
    cause = orig.__cause__
    return f'{first} {getattr(orig, "sqlstate", None)} {getattr(orig, "pgcode", None)} lost {getattr(e, "connection_invalidated", None)} ({orig}) from {type(cause).__qualname__} {getattr(cause, "constraint_name", None)} {getattr(cause, "detail", None)}'


async def tried(name, wait):
    try:
        result = await wait
        print(f'  {name}: {show(result)}')
        return result
    except Exception as e:
        print(f'  {name}: !', common.clean(sorts(e)))


async def rows_of(wait):
    return (await wait).all()


async def types(engine):
    title('types')
    async with engine.connect() as c:
        await c.execute(text('CREATE DOMAIN positive AS int CHECK (VALUE > 0)'))
        for kind, values in VALUES:
            kind = sa.types.to_instance(kind)
            for value in values:
                async def there_and_back():
                    v = (await c.execute(select(sa.cast(sa.bindparam('v', value, kind), kind)))).scalar()
                    return v == value, v if len(repr(v)) < 200 else len(v), type(v).__name__
                async with c.begin_nested():
                    await tried(repr(kind)[:60], there_and_back())
        for name, kind, value in [('text for int', sa.Integer, 'x'), ('int too large', sa.Integer, 2**31), ('int for text', sa.String, 5), ('naive', sa.DateTime(timezone=True), 'now'), ('domain', pg.DOMAIN('positive', sa.Integer, create_type=False), -1), ('member', sa.Enum(Color, name='color'), 'GREEN')]:
            point = await c.begin_nested()
            await tried(name, c.scalar(select(sa.cast(sa.bindparam('v', value, kind), kind))))
            await point.rollback()
        await c.commit()


async def core(engine):
    title('core')
    async with engine.connect() as c:
        r = await c.execute(insert(User), [{'name': f'u{i}', 'born': dt.date(2000, 1, i + 1), 'money': decimal.Decimal(i) / 4, 'more': {'n': [i, None, 'é😀']}, 'color': Color.RED, 'tags': [str(i)]} for i in range(20)])
        print(' ', r.rowcount)
        r = await c.execute(insert(User).returning(User.id, User.name, sort_by_parameter_order=True), [{'name': f'r{i}'} for i in range(2500)])
        rows = r.all()
        print(' ', len(rows), rows[0], rows[-1], [b.id - a.id for a, b in zip(rows, rows[1:])] == [1] * 2499)
        await c.commit()
        print(' ', (await c.execute(select(User.name, User.born, User.money, User.more, User.color, User.tags).where(User.id < 4).order_by(User.id))).all())
        q = pg.insert(User).values(name='u1', money=9)
        await tried('conflict', rows_of(c.execute(q.on_conflict_do_update(index_elements=['name'], set_={'money': q.excluded.money}).returning(User.id, User.money))))
        await tried('nothing', c.scalar(pg.insert(User).values(name='u1').on_conflict_do_nothing().returning(User.id)))
        async with c.stream(select(User.id).where(User.id < 21).order_by(User.id).execution_options(yield_per=7)) as rows:
            print(' ', [list(p) async for p in rows.scalars().partitions()])
        async with c.stream(select(User.id)) as rows:
            print(' ', await rows.fetchone(), len(await rows.fetchmany(100)))  # and the rest is not read
        for name, q in [('json', select(User.more['n'][0].as_integer()).where(User.more.contains({'n': [3]}))), ('array', select(User.id).where(User.tags.contains(['5']))), ('any', select(User.id).where(User.id == sa.any_(sa.cast([1, 2, 999999], pg.ARRAY(sa.Integer))))), ('in', select(User.id).where(User.name.in_(['u1', 'u2'])).order_by(User.id)),
                        ('empty', select(User.id).where(User.id.in_([]))), ('interval', select(func.date_trunc('day', sa.literal(dt.datetime(2026, 1, 2, 3, tzinfo=UTC))) - dt.timedelta(1))), ('aggregate', select(func.array_agg(pg.aggregate_order_by(User.name, User.name.desc()))).where(User.id < 4)),
                        ('row', select(sa.tuple_(User.id, User.name)).where(User.id == 1)), ('percent', text("SELECT 5 % 3, '%s', '\\:y'")), ('cast', text('SELECT CAST(:a AS int) + 1').bindparams(a=4)), ('unknown type', text('SELECT :a').bindparams(a='x')), ('window', select(User.id, func.row_number().over(order_by=User.id.desc())).where(User.id < 4).order_by(User.id))]:
            point = await c.begin_nested()
            await tried(name, rows_of(c.execute(q)))
            await point.rollback()
        await tried('raw', rows_of(c.exec_driver_sql('SELECT $1::int + 1', (4,))))
        await c.rollback()


async def errors(engine):
    title('errors')
    async with engine.connect() as c:
        for name, q in [('unique', insert(User).values(name='u1')), ('foreign', insert(Post).values(title='x', user_id=10**6)), ('not null', insert(Post).values(user_id=1)), ('check', insert(User).values(name='minus', money=-1)), ('too long', insert(User).values(name='x' * 51)),
                        ('syntax', text('SELEC 1')), ('no table', text('SELECT * FROM nothing')), ('no column', text('SELECT nothing FROM users')), ('division', select(sa.literal(1) / sa.literal_column('0'))), ('two statements', text('SELECT 1; SELECT 2')), ('overflow', select(sa.cast(10**10, sa.BigInteger).cast(sa.Integer)))]:
            await tried(name, c.execute(q))
            await tried('  after it', c.scalar(select(1)))
            await c.rollback()
        # A statement that is prepared before its table changes.
        await c.execute(text('CREATE TABLE changing AS SELECT 1 AS a'))
        await c.commit()
        q = text('SELECT * FROM changing')
        print(' ', (await c.execute(q)).all())
        await c.commit()
        async with engine.connect() as other:
            await other.execute(text('ALTER TABLE changing ALTER a TYPE text, ADD b int'))
            await other.commit()
        for _ in range(2):
            await tried('changed', rows_of(c.execute(q)))
            await c.rollback()
        await c.execute(text('DROP TABLE changing'))
        await c.commit()


async def transactions(engine):
    title('transactions')
    for level in ('SERIALIZABLE', 'REPEATABLE READ', 'READ COMMITTED', 'AUTOCOMMIT'):
        async with engine.connect() as c:
            c = await c.execution_options(isolation_level=level)
            print(' ', level, await c.scalar(text('SHOW transaction_isolation')), await c.get_isolation_level(), (await c.get_raw_connection()).driver_connection.is_in_transaction())
    async with engine.connect() as c:
        c = await c.execution_options(isolation_level='SERIALIZABLE', postgresql_readonly=True, postgresql_deferrable=True)
        print(' ', await c.scalar(text('SHOW transaction_read_only')), await c.scalar(text('SHOW transaction_deferrable')))
        await tried('read only', c.execute(insert(User).values(name='no')))
    async with engine.connect() as a, engine.connect() as b:
        await a.execution_options(isolation_level='SERIALIZABLE'), await b.execution_options(isolation_level='SERIALIZABLE')
        for c in a, b:
            await c.scalar(select(func.sum(User.money)))
        await a.execute(update(User).where(User.id == 1).values(money=1))
        await b.execute(update(User).where(User.id == 2).values(money=1))
        await a.commit()
        await tried('serialization', b.commit())
    async with engine.connect() as c:
        async with c.begin():
            async with c.begin_nested() as point:
                await c.execute(update(User).values(money=5))
                await point.rollback()
            print(' ', await c.scalar(select(func.sum(User.money))))
        c.sync_connection.info['mine'] = 1
        await c.execute(select(1).with_for_update())
        print(' ', c.in_transaction(), c.in_nested_transaction())
    async with engine.connect() as a, engine.connect() as b:
        await a.execute(select(User.id).where(User.id == 1).with_for_update())
        await tried('nowait', b.execute(select(User.id).where(User.id == 1).with_for_update(nowait=True)))
        await b.rollback()
        print(' ', (await b.execute(select(User.id).where(User.id < 3).with_for_update(skip_locked=True))).all())


async def sessions(engine):
    title('sessions')
    make = async_sessionmaker(engine, expire_on_commit=False)
    async with make() as s:
        s.add(User(name='new', color=Color.BLUE, posts=[Post(title=f't{i}') for i in range(3)]))
        await s.commit()
    async with make() as s:
        for option in (selectinload(User.posts), joinedload(User.posts)):
            u = (await s.scalars(select(User).where(User.name == 'new').options(option).execution_options(populate_existing=True))).unique().one()
            print(' ', u.name, u.color, [p.title for p in u.posts])
    async with make() as s:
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
        s.add_all([User(name=f'bulk{i}', posts=[Post(title='p')]) for i in range(300)])
        await s.flush()
        print(' ', await s.scalar(select(func.count(Post.id))), await s.scalar(select(func.count()).select_from(User).where(User.name.like('bulk%'))))
        await s.rollback()
        print(' ', sum([1 async for _ in await s.stream_scalars(select(User).where(User.id < 400).execution_options(yield_per=50))]))
    scoped = async_scoped_session(make, scopefunc=asyncio.current_task)

    async def work(who):
        for i in range(5):
            scoped.add(Post(title=f'w{who}', user_id=1))
            await scoped.commit()
        n = await scoped.scalar(select(func.count(Post.id)).where(Post.title == f'w{who}'))
        await scoped.remove()
        return n
    print(' ', await asyncio.gather(*map(work, range(12))), engine.pool.checkedout(), engine.pool.size())


async def driver(engine):
    """What an application does with asyncpg's own connection."""
    title('driver')
    async with engine.connect() as c:
        raw = (await c.get_raw_connection()).driver_connection
        print(' ', type(raw).__mro__[1].__name__, type(raw).__name__, raw.get_server_version().major)
        heard = asyncio.get_running_loop().create_future()
        await raw.add_listener('news', lambda *a: heard.set_result(a[2:]))
        async with engine.begin() as other:
            await other.execute(select(func.pg_notify('news', 'hello')))
        print(' ', await asyncio.wait_for(heard, 20))
        await raw.reset()
        print(' ', await raw.copy_records_to_table('posts', records=[(f'c{i}', 1) for i in range(1000)], columns=['title', 'user_id']), await c.scalar(select(func.count(Post.id)).where(Post.title.like('c%'))))
        await c.rollback()


async def reflection(engine):
    title('reflection')
    async with engine.connect() as c:
        def look(c):
            i = sa.inspect(c)
            for t in sorted(i.get_table_names()):
                print(' ', t, [(k['name'], repr(k['type']), k['nullable'], k.get('comment'), k.get('identity')) for k in i.get_columns(t)])
                print('   ', i.get_pk_constraint(t), i.get_foreign_keys(t), i.get_indexes(t), i.get_unique_constraints(t), i.get_check_constraints(t))
            print(' ', i.get_enums(), i.get_domains(), i.has_table('nothing'), i.get_view_names())
            m = sa.MetaData()
            m.reflect(c)
            print(' ', [t.name for t in m.sorted_tables])
        await c.run_sync(look)


async def ends(engine, url, options):
    title('ends')
    try:
        async with asyncio.timeout(0.4), engine.connect() as c:
            await c.execute(text('SELECT pg_sleep(5)'))
    except TimeoutError:
        print('  timeout', engine.pool.checkedout())
    async with engine.connect() as c:
        task = asyncio.create_task(c.execute(text('SELECT pg_sleep(5)')))
        await asyncio.sleep(0.2)
        task.cancel()
        print('  cancelled', (await asyncio.gather(task, return_exceptions=True))[0].__class__.__name__)
        await tried('after it', c.scalar(select(1)))
    async with engine.connect() as c, engine.connect() as other:
        n = await c.scalar(select(func.pg_backend_pid()))
        print(' ', await other.scalar(select(func.pg_terminate_backend(n, 5000))))
        await tried('killed', c.execute(select(1)))
        await c.rollback()
        print(' ', await c.scalar(select(1)), await c.scalar(select(func.pg_backend_pid())) != n)

    async def new(name, change=None, sql='SELECT 1', **more):
        e = create_async_engine(change or url, **{'connect_args': options} | more)

        async def ask():
            async with e.connect() as c:
                return await c.scalar(text(sql))
        await tried(name, ask())
        return e, ask
    e, ask = await new('ping', pool_size=1, max_overflow=0, pool_pre_ping=True, sql='SELECT pg_backend_pid() > 0')
    async with e.connect() as c:
        n = await c.scalar(select(func.pg_backend_pid()))
    async with engine.connect() as other:
        await other.scalar(select(func.pg_terminate_backend(n, 5000)))
    await tried('after a killed one', ask())
    async with e.connect():
        await e.dispose()
    for name, more in [('command_timeout', {'connect_args': options | {'command_timeout': 0.3}, 'sql': 'SELECT pg_sleep(5)'}), ('no cache', {'connect_args': options | {'statement_cache_size': 0, 'prepared_statement_cache_size': 0, 'prepared_statement_name_func': lambda: f'__{uuid.uuid4()}__'}}), ('settings', {'connect_args': {'server_settings': {'application_name': 'mine'}}, 'sql': 'SHOW application_name'}),
                       ('null pool', {'poolclass': sa.pool.NullPool}), ('no TLS there', {'connect_args': options | {'ssl': 'require'}}), ('TLS if there', {'connect_args': options | {'ssl': 'prefer'}}), ('bad option', {'connect_args': {'nothing': 1}})]:
        await (await new(name, **more))[0].dispose()
    for name, change in [('sslmode', url.update_query_dict({'sslmode': 'require'})), ('ssl', url.update_query_dict({'ssl': 'disable'})), ('wrong password', url.set(password='wrong')), ('no database', url.set(database='nothing_of_this_name')), ('no server', url.set(port=1))]:
        await (await new(name, change))[0].dispose()
    small = create_async_engine(url, pool_size=1, max_overflow=0, pool_timeout=0.2, connect_args=options)
    async with small.connect():
        await tried('pool is empty', small.connect().start())
    await small.dispose()


async def main(place):
    schema = 'alchemy_' + secrets.token_hex(6)
    common.HIDDEN[schema] = 'SCHEMA'
    url = sa.URL.create('postgresql+asyncpg', place.user, place.password, place.host, place.port, place.database)
    options = {'server_settings': {'search_path': schema}}
    once = await asyncpg.connect(host=place.host, port=place.port, user=place.user, password=place.password, database=place.database)
    before = await once.fetchval("SELECT count(*) FROM pg_stat_activity WHERE datname = $1", place.database)
    await once.execute('CREATE SCHEMA ' + schema)
    engine = create_async_engine(url, pool_size=3, max_overflow=1, connect_args=options)
    try:
        async with engine.begin() as c:
            await c.run_sync(Base.metadata.create_all)
        print(' ', engine.dialect.name, engine.dialect.driver, engine.dialect.server_version_info[0], engine.dialect.default_schema_name.replace(schema, 'SCHEMA'), engine.dialect.paramstyle)
        for part in types, core, errors, transactions, sessions, driver, reflection:
            await part(engine)
        await ends(engine, url, options)
        async with engine.begin() as c:
            await c.run_sync(Base.metadata.drop_all)
            print(' ', await c.run_sync(lambda c: sa.inspect(c).get_table_names()))
    finally:
        await engine.dispose()
        await once.execute(f'DROP SCHEMA {schema} CASCADE')
        for _ in range(100):  # a session of the server ends a little later than its connection
            left = await once.fetchval("SELECT count(*) FROM pg_stat_activity WHERE datname = $1", place.database) - before
            if not left:
                break
            await asyncio.sleep(0.05)
        print('  connections left', left)
        await once.close()


server = real('postgresql')
if server is None:
    sys.exit('this program needs compare.py --postgresql')
asyncio.run(main(server))
