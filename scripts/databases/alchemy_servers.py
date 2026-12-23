"""SQLAlchemy's Core and ORM through PyMySQL and pg8000, against the servers of this directory: types, transactions, errors, streaming and lost connections."""
import builtins
import datetime
import decimal
import enum
import logging
import re
import threading

import sqlalchemy as sa
from sqlalchemy import Column, ForeignKey, String, Table, create_engine, delete, func, insert, select, text, update
from sqlalchemy.dialects import mysql, postgresql
from sqlalchemy.orm import DeclarativeBase, Mapped, Session, joinedload, mapped_column, relationship, selectinload, sessionmaker

import mysqlserver
import pgserver
from common import attempt, clean, describe, title


def print(*values):
    builtins.print(clean(' '.join(map(str, values))))


class Lines(logging.Handler):
    def emit(self, record):
        message = re.sub(r'(generated in|cached since|no key) [0-9.e-]+s( ago)?', r'\1', record.getMessage())
        print('      sql', re.sub(r'\s*\n\s*', ' ', message))


log = logging.getLogger('sqlalchemy.engine.Engine')
log.addHandler(Lines())
log.propagate = False


class Base(DeclarativeBase):
    pass


class Color(enum.Enum):
    RED = 1
    BLUE = 2


liked = Table('liked', Base.metadata, Column('user_id', ForeignKey('users.id'), primary_key=True), Column('post_id', ForeignKey('posts.id'), primary_key=True))


class User(Base):
    __tablename__ = 'users'
    id: Mapped[int] = mapped_column(primary_key=True)
    name: Mapped[str] = mapped_column(String(30), unique=True)
    age: Mapped[int | None]
    balance: Mapped[decimal.Decimal | None] = mapped_column(sa.Numeric(10, 2))
    born: Mapped[datetime.date | None]
    seen: Mapped[datetime.datetime | None]
    active: Mapped[bool] = mapped_column(default=True)
    score: Mapped[float | None]
    photo: Mapped[bytes | None]
    color: Mapped[Color | None] = mapped_column(sa.Enum(Color, native_enum=False, length=10))
    posts: Mapped[list['Post']] = relationship(back_populates='user', cascade='all, delete-orphan', order_by='Post.id')


class Post(Base):
    __tablename__ = 'posts'
    id: Mapped[int] = mapped_column(primary_key=True)
    title: Mapped[str] = mapped_column(String(50))
    user_id: Mapped[int] = mapped_column(ForeignKey('users.id'))
    user: Mapped[User] = relationship(back_populates='posts')
    likers: Mapped[list[User]] = relationship(secondary=liked, order_by=User.id)


def everything(e):
    log.setLevel(logging.INFO)
    attempt('create', Base.metadata.create_all, e, checkfirst=False)
    print(' ', e.dialect.name, e.dialect.driver, e.dialect.server_version_info, e.dialect.default_schema_name, e.dialect.paramstyle)
    Make = sessionmaker(e)
    with Make() as s:
        u = User(name="it's é 😀 %s :x \\ \"", age=5, balance=decimal.Decimal('12.50'), born=datetime.date(2026, 1, 2), seen=datetime.datetime(2026, 1, 2, 3, 4, 5, 6), score=0.1, photo=bytes(range(256)), color=Color.BLUE, posts=[Post(title='one'), Post(title='two')])
        s.add(u)
        s.flush()
        s.add(v := User(name='second'))
        s.flush()
        u.posts[0].likers = [u, v]
        attempt('commit', s.commit)
        attempt('values', lambda: (u.id, u.name, u.age, u.balance, u.born, u.seen, u.active, u.score, u.photo == bytes(range(256)), u.color, [p.title for p in u.posts], [x.id for x in u.posts[0].likers]))
        attempt('nulls', lambda: (v.age, v.balance, v.born, v.seen, v.active, v.score, v.photo, v.color, v.posts))
        u.age += 1
        u.posts.pop()
        attempt('update', s.commit)
        s.add(User(name='second'))
        attempt('unique', s.commit)
        attempt('inactive', s.scalar, select(1))
        s.rollback()
        s.add(Post(title='x', user_id=99))
        attempt('foreign', s.commit)
        s.rollback()
        with s.begin_nested():
            s.add(User(name='kept'))
        point = s.begin_nested()
        s.add(User(name='dropped'))
        s.flush()
        point.rollback()
        attempt('savepoints', lambda: s.scalars(select(User.name).order_by(User.id)).all())
        s.commit()
        attempt('many', s.execute, insert(User), [{'name': f'm{i}', 'age': i} for i in range(5)])
        s.commit()
    with Make() as s:
        for title_, q in [('joined', select(User).options(joinedload(User.posts)).order_by(User.id)), ('selectin', select(User).options(selectinload(User.posts).selectinload(Post.likers)).order_by(User.id).limit(2)), ('in', select(User).where(User.name.in_(['m1', 'm2'])).order_by(User.id)), ('like', select(User).where(User.name.like("it's%")))]:
            attempt(title_, lambda: [(x.name, [p.title for p in x.posts]) for x in s.scalars(q).unique()])
            s.expunge_all()  # with reference counts they are gone by now
        for title_, q in [('group', select(User.active, func.count(User.id), func.max(User.age)).group_by(User.active)), ('compare', select(User.id).where(User.balance == decimal.Decimal('12.50'), User.born == datetime.date(2026, 1, 2))), ('literal', select(sa.literal('%s %% \\'), sa.literal(None), sa.literal(5))),
                          ('percent', select(User.id % 2, (User.id + 1) * 2).where(User.id < 3).order_by(User.id)), ('text', text("SELECT id, name FROM users WHERE id = :i AND name <> '\\:no'").bindparams(i=2)), ('exists', select(User.id).where(User.posts.any(Post.title == 'one'))), ('lock', select(User.id).where(User.id == 1).with_for_update()),
                          ('empty', select(User.id).where(User.id.in_([]))), ('wrong', text('SELECT nothing FROM users')), ('no table', text('SELECT 1 FROM nowhere')), ('syntax', text('SELEC 1'))]:
            attempt(title_, lambda: s.execute(q).all())
            s.rollback()
        attempt('bulk', lambda: (s.execute(update(User).where(User.age > 2).values(age=User.age * 10)).rowcount, s.execute(delete(User).where(User.name == 'm0')).rowcount))
        s.commit()
        attempt('stream', lambda: [len(p) for p in s.scalars(select(User).execution_options(yield_per=3)).partitions()])
        s.expunge_all()
        attempt('get', lambda: (s.get(User, 1).age, s.get(User, 99)))
    with e.connect() as c:
        attempt('isolation', lambda: c.execution_options(isolation_level='AUTOCOMMIT').scalar(select(func.count()).select_from(User)))
        r = c.execute(insert(User).values(name='core'))
        print(' ', r.inserted_primary_key, r.rowcount)
        attempt('raw', lambda: c.exec_driver_sql('SELECT name FROM users WHERE id = %s', (2,)).all())
        attempt('cursor', lambda: [d[0] for d in c.exec_driver_sql('SELECT id, name FROM users').cursor.description])


def threads(url, **options):
    """A pool that is smaller than the number of threads."""
    log.setLevel(logging.WARNING)
    e = create_engine(url, pool_size=2, max_overflow=1, pool_timeout=20, **options)
    problems, numbers = [], []

    def work(n):
        try:
            for k in range(8):
                with Session(e) as s:
                    numbers.append(s.scalar(select(sa.literal(n * 100 + k))))
        except Exception as problem:
            problems.append(describe(problem))
    all_ = [threading.Thread(target=work, args=(n,)) for n in range(6)]
    for t in all_:
        t.start()
    for t in all_:
        t.join()
    print('  threads', problems, len(set(numbers)), e.pool.checkedout(), e.pool.size())
    e.dispose()


VARIABLES = {'transaction_isolation': 'REPEATABLE-READ', 'sql_mode': 'STRICT_TRANS_TABLES', 'lower_case_table_names': '0'}


def variable(session, m):
    return mysqlserver.Rows([mysqlserver.Column('@@' + m[1], 253)], [[VARIABLES[m[1].lower()]]])


title('mysql+pymysql')
with mysqlserver.Server(path='alchemy_mysql.db', password='secret', answers=[(r'SELECT @@(\w+)', variable), (r'SELECT broken', mysqlserver.Broken()), (r'SELECT big', lambda session, m: mysqlserver.Rows([mysqlserver.Column('n', 3)], [[str(i)] for i in range(5000)]))]) as server:
    url = sa.URL.create('mysql+pymysql', 'root', 'secret', '127.0.0.1', server.port, 'test', {'charset': 'utf8mb4'})
    print(' ', url, url.render_as_string(hide_password=False))
    e = create_engine(url)
    everything(e)
    q = mysql.insert(User).values(name='core', age=1)
    with e.connect() as c:
        attempt('duplicate', lambda: c.execute(q.on_duplicate_key_update(age=q.inserted.age)).rowcount)
        c.rollback()
        attempt('lost', c.execute, text('SELECT broken'))
        print(' ', c.invalidated)
        c.rollback()
        attempt('again', c.scalar, select(1))
        attempt('server side', lambda: sum(r[0] for r in c.execution_options(stream_results=True).execute(text('SELECT big'))))
    e.dispose()
    threads(url)
    attempt('refused', lambda: create_engine(url.set(password='wrong')).connect())

title('postgresql+pg8000')
with pgserver.Server(path='alchemy_pg.db', password='secret', method='scram') as server:
    url = sa.URL.create('postgresql+pg8000', 'postgres', 'secret', '127.0.0.1', server.port, 'test')
    e = create_engine(url)
    everything(e)
    q = postgresql.insert(User).values(name='core', age=1)
    with e.connect() as c:
        attempt('conflict', lambda: c.execute(q.on_conflict_do_update(index_elements=['name'], set_={'age': q.excluded.age}).returning(User.age)).all())
        c.rollback()
        attempt('read only', lambda: c.execution_options(isolation_level='SERIALIZABLE', postgresql_readonly=True).scalar(select(1)))
        c.rollback()
    e.dispose()
    threads(url)
    attempt('refused', lambda: create_engine(url.set(password='wrong')).connect())
