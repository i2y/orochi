"""SQLAlchemy's ORM on SQLite: relationships, loading, cascades, events, inheritance, sessions, pools and pickling, with every statement that is sent."""
import builtins
import datetime
import decimal
import enum
import gc
import logging
import pickle
import re
import sqlite3
import threading
import uuid
import warnings
from typing import Annotated, Any

import sqlalchemy as sa
from sqlalchemy import JSON, Column, Enum, ForeignKey, Integer, LargeBinary, MetaData, Numeric, PickleType, String, Table, TypeDecorator, create_engine, delete, event, exc, func, insert, inspect, select, text, update
from sqlalchemy.ext import serializer
from sqlalchemy.ext.associationproxy import association_proxy
from sqlalchemy.ext.automap import automap_base
from sqlalchemy.ext.declarative import AbstractConcreteBase
from sqlalchemy.ext.hybrid import hybrid_method, hybrid_property
from sqlalchemy.ext.indexable import index_property
from sqlalchemy.ext.mutable import MutableDict, MutableList, MutableSet
from sqlalchemy.ext.orderinglist import ordering_list
from sqlalchemy.orm import (
    DeclarativeBase, DynamicMapped, Mapped, MappedAsDataclass, Session, WriteOnlyMapped, aliased, attribute_keyed_dict, composite, configure_mappers, contains_eager, declared_attr, defer, immediateload, joinedload, lazyload,
    load_only, mapped_column, noload, object_session, raiseload, reconstructor, relationship, scoped_session, selectinload, sessionmaker, subqueryload, undefer, validates, with_polymorphic,
)
from sqlalchemy.pool import NullPool, QueuePool, SingletonThreadPool, StaticPool

from common import attempt, clean, describe, show, title



def print(*values):
    builtins.print(clean(' '.join(show(v) if isinstance(v, (set, frozenset)) else str(v) for v in values)))


warnings.showwarning = lambda message, category, *a, **k: print('    warning', category.__name__, clean(str(message))[:300])
warnings.simplefilter('always', exc.SAWarning)


class Lines(logging.Handler):
    """Statements as they are sent, without the times."""

    def emit(self, record):
        message = re.sub(r'(generated in|cached since|no key) [0-9.e-]+s( ago)?', r'\1', record.getMessage())
        if re.search(r'\] \[(\(\d+, \d+\)(, )?)+\]$', message):
            # Rows of the table between two others come from sets, in the order of addresses.
            start, _, rows = message.partition('] [')
            message = f"{start}] [{', '.join(sorted(re.findall(r'[(][^)]*[)]', rows)))}]"
        print('      sql ' + clean(re.sub(r'\s*\n\s*', ' ', message)))


log = logging.getLogger('sqlalchemy.engine.Engine')
log.addHandler(Lines())
log.setLevel(logging.INFO)
log.propagate = False


def engine(url='sqlite://', **kw):
    e = create_engine(url, **kw)

    @event.listens_for(e, 'connect')
    def connect(connection, record):
        connection.isolation_level = None
        connection.execute('PRAGMA foreign_keys=ON')

    @event.listens_for(e, 'begin')
    def begin(connection):
        connection.exec_driver_sql('BEGIN')
    return e


class Base(DeclarativeBase):
    type_annotation_map = {dict[str, Any]: JSON, decimal.Decimal: Numeric(12, 2)}


key = Annotated[int, mapped_column(primary_key=True)]


class Stamp:
    made: Mapped[datetime.datetime] = mapped_column(default=lambda: datetime.datetime(2026, 1, 1))
    version: Mapped[int]

    @declared_attr.directive
    def __mapper_args__(cls):
        return {'version_id_col': cls.__table__.c.version if '__table__' in cls.__dict__ else cls.version}


class Color(enum.Enum):
    RED = 1
    BLUE = 2


class Money:
    def __init__(self, amount, unit):
        self.amount, self.unit = amount, unit

    def __composite_values__(self):
        return self.amount, self.unit

    def __eq__(self, other):
        return isinstance(other, Money) and vars(self) == vars(other)

    def __repr__(self):
        return f'Money({self.amount}, {self.unit})'


class Cents(TypeDecorator):
    impl = Integer
    cache_ok = True

    def process_bind_param(self, value, dialect):
        return None if value is None else int(value * 100)

    def process_result_value(self, value, dialect):
        return None if value is None else decimal.Decimal(value) / 100

    def coerce_compared_value(self, op, value):
        return self


member = Table('member', Base.metadata, Column('user_id', ForeignKey('user.id'), primary_key=True), Column('club_id', ForeignKey('club.id'), primary_key=True))


class User(Stamp, Base):
    __tablename__ = 'user'
    id: Mapped[key]
    name: Mapped[str] = mapped_column(String(30), unique=True)
    nick: Mapped[str | None]
    color: Mapped[Color | None]
    data: Mapped[dict[str, Any] | None] = mapped_column(MutableDict.as_mutable(JSON))
    marks: Mapped[list | None] = mapped_column(MutableList.as_mutable(PickleType))
    flags: Mapped[set | None] = mapped_column(MutableSet.as_mutable(PickleType))
    amount: Mapped[int] = mapped_column(default=0)
    unit: Mapped[str] = mapped_column(default='EUR')
    money: Mapped[Money] = composite('amount', 'unit')
    fee: Mapped[decimal.Decimal | None] = mapped_column(Cents)
    big: Mapped[bytes | None] = mapped_column(LargeBinary, deferred=True, deferred_group='large')
    token: Mapped[uuid.UUID] = mapped_column(default=lambda: uuid.UUID(int=9))
    chief_id: Mapped[int | None] = mapped_column(ForeignKey('user.id'))
    chief: Mapped['User | None'] = relationship(back_populates='team', remote_side='User.id')
    team: Mapped[list['User']] = relationship(back_populates='chief', order_by='User.id')
    mails: Mapped[list['Mail']] = relationship(back_populates='user', cascade='all, delete-orphan', order_by='Mail.id')
    by_kind: Mapped[dict[str, 'Mail']] = relationship(collection_class=attribute_keyed_dict('kind'), viewonly=True)
    clubs: Mapped[set['Club']] = relationship(secondary=member, back_populates='users')
    card: Mapped['Card | None'] = relationship(back_populates='user', cascade='save-update, merge, delete', passive_deletes=True)
    notes: DynamicMapped['Note'] = relationship(order_by='Note.place')
    hits: WriteOnlyMapped['Hit'] = relationship(cascade='all, delete-orphan', passive_deletes=True)
    addresses = association_proxy('mails', 'address', creator=lambda a: Mail(address=a))
    club_names = association_proxy('clubs', 'name')
    size = index_property('data', 'size', default=None)

    @validates('nick')
    def check(self, name, value):
        if value == 'bad':
            raise ValueError(f'{name} is {value}')
        return value and value.strip()

    @reconstructor
    def loaded(self):
        self.was_loaded = True

    @hybrid_property
    def label(self):
        return self.name + '!'

    @label.inplace.setter
    def _label(self, value):
        self.name = value.rstrip('!')

    @label.inplace.expression
    @classmethod
    def _label_sql(cls):
        return cls.name + '!'

    @hybrid_method
    def longer(self, n):
        return len(self.name) > n

    @longer.inplace.expression
    @classmethod
    def _longer(cls, n):
        return func.length(cls.name) > n

    def __repr__(self):
        return f"User({self.__dict__.get('name')})"


class Mail(Base):
    __tablename__ = 'mail'
    id: Mapped[key]
    address: Mapped[str]
    kind: Mapped[str] = mapped_column(default='home')
    user_id: Mapped[int] = mapped_column(ForeignKey('user.id'))
    user: Mapped[User] = relationship(back_populates='mails')

    def __repr__(self):
        return f'Mail({self.address})'


class Club(Base):
    __tablename__ = 'club'
    id: Mapped[key]
    name: Mapped[str]
    users: Mapped[list[User]] = relationship(secondary=member, back_populates='clubs', order_by=User.id)

    def __repr__(self):
        return f'Club({self.name})'


class Card(Base):
    __tablename__ = 'card'
    id: Mapped[key]
    user_id: Mapped[int] = mapped_column(ForeignKey('user.id', ondelete='CASCADE'), unique=True)
    user: Mapped[User] = relationship(back_populates='card', single_parent=True)


class Note(Base):
    __tablename__ = 'note'
    id: Mapped[key]
    place: Mapped[int | None]
    text: Mapped[str]
    user_id: Mapped[int | None] = mapped_column(ForeignKey('user.id'))


class Hit(Base):
    __tablename__ = 'hit'
    id: Mapped[key]
    n: Mapped[int]
    user_id: Mapped[int] = mapped_column(ForeignKey('user.id', ondelete='cascade'))


class Item(Base):
    __tablename__ = 'item'
    a: Mapped[int] = mapped_column(primary_key=True)
    b: Mapped[str] = mapped_column(primary_key=True)
    made: Mapped[str] = mapped_column(server_default=text("'server'"))
    up: Mapped[str | None] = mapped_column(server_onupdate=sa.FetchedValue(), onupdate='touched')
    twice: Mapped[int] = mapped_column(sa.Computed('a * 2'))
    parts: Mapped[list['Part']] = relationship(order_by='Part.position', collection_class=ordering_list('position'), cascade='all, delete-orphan')


class Part(Base):
    __tablename__ = 'part'
    id: Mapped[key]
    a: Mapped[int]
    b: Mapped[str]
    position: Mapped[int]
    name: Mapped[str]
    __table_args__ = (sa.ForeignKeyConstraint(['a', 'b'], ['item.a', 'item.b'], onupdate='CASCADE'), sa.Index('ix_part', 'name', 'position'), {'comment': 'parts'})


class Shape(Base):
    __tablename__ = 'shape'
    id: Mapped[key]
    kind: Mapped[str]
    name: Mapped[str | None]
    holder_id: Mapped[int | None] = mapped_column(ForeignKey('user.id'))
    __mapper_args__ = {'polymorphic_on': 'kind', 'polymorphic_identity': 'shape'}

    def __repr__(self):
        return f'{type(self).__name__}({self.name})'


class Circle(Shape):
    __tablename__ = 'circle'
    id: Mapped[int] = mapped_column(ForeignKey('shape.id'), primary_key=True)
    radius: Mapped[int]
    __mapper_args__ = {'polymorphic_identity': 'circle', 'polymorphic_load': 'selectin'}


class Square(Shape):
    side: Mapped[int | None]
    __mapper_args__ = {'polymorphic_identity': 'square', 'polymorphic_load': 'inline'}


class Ring(Circle):
    hole: Mapped[int | None]
    __mapper_args__ = {'polymorphic_identity': 'ring'}


class Data(MappedAsDataclass, Base, kw_only=True):
    __tablename__ = 'data'
    id: Mapped[int] = mapped_column(primary_key=True, init=False)
    x: Mapped[int]
    y: Mapped[int] = mapped_column(default=5)
    z: Mapped[str] = mapped_column(default='z', repr=False)


title('tables')
e = engine()
Base.metadata.create_all(e)
Base.metadata.create_all(e)
configure_mappers()
for m in sorted(Base.registry.mappers, key=lambda m: m.class_.__name__):
    print(' ', m, m.local_table.name, [c.key for c in m.column_attrs], [(r.key, r.direction.name, r.lazy, r.uselist, sorted(r.cascade)) for r in m.relationships], m.polymorphic_identity)
Make = sessionmaker(e)

title('unit of work')
with Make() as s:
    # The order of rows of tables that do not refer to each other is the order of a set.
    chess = Club(name='chess')
    s.add(chess)
    s.flush()
    chief = User(name='chief', nick=' c ', color=Color.RED, data={'a': [1, 'é']}, marks=[1], flags={1}, money=Money(5, 'USD'), fee=decimal.Decimal('1.25'), big=b'\x00' * 5)
    u = User(name='u', chief=chief, mails=[Mail(address='a@x'), Mail(address='b@x', kind='work')], clubs={chess})
    print(' ', s.new, inspect(u).transient, u.mails[0].user is u, chief.team)
    s.add(u)
    print(' ', sorted(map(repr, s.new)), inspect(u).pending, chief in s)
    s.flush()
    u.card = Card()
    s.flush()
    print(' ', inspect(u).persistent, inspect(u).identity_key, u.version, s.dirty)
    u.nick = 'new'
    print(' ', s.dirty, s.is_modified(u), inspect(u).attrs.nick.history, inspect(u).attrs.name.history)
    s.commit()
    print(' ', u.nick, u.chief.money, u.chief.fee, u.version, u.token, u.chief.big)
    u.chief.data['b'] = 2
    u.chief.marks.append(2)
    u.chief.flags.add(3)
    u.chief.money = Money(7, 'GBP')
    s.commit()
    print(' ', u.chief.data, u.chief.marks, sorted(u.chief.flags), u.chief.money, u.chief.size)
    u.chief.size = 9
    s.commit()
    print(' ', u.chief.data)
    attempt('validates', setattr, u, 'nick', 'bad')
    attempt('unknown', User, nothing=5)
    attempt('wrong', setattr, u, 'mails', [5])
    attempt('wrong', setattr, u, 'chief', Mail())
    s.rollback()
    attempt('expired', lambda: (s.expire(u), u.name, s.refresh(u, ['nick']), u.nick))
    u.mails.pop()
    u.clubs.clear()
    u.card = None
    u.nick = 'x'
    attempt('flush', s.commit)
    s.rollback()
    print(' ', u.nick, u.mails, u.clubs)
    s.add(User(name='u'))
    attempt('unique', s.commit)
    attempt('inactive', s.execute, select(1))
    s.rollback()
    s.add(Mail(address='nobody'))
    attempt('not null', s.flush)
    s.rollback()
    s.add(Mail(address='nobody', user_id=99))
    attempt('foreign', s.flush)
    s.rollback()
    u.addresses.append('c@x')
    del u.mails[0]
    s.flush()
    print(' ', u.addresses, list(u.addresses), u.by_kind, u.club_names)
    attempt('proxy', u.club_names.add, 'go')
    s.commit()

title('dynamic and write only')
with Make() as s:
    u = s.scalars(select(User).where(User.name == 'u')).one()
    u.notes.append(Note(text='n1', place=2))
    u.notes.extend([Note(text='n2', place=1), Note(text='n3', place=3)])
    print(' ', [n.text for n in u.notes], u.notes.count(), u.notes.filter(Note.place > 1).first().text, [n.text for n in u.notes[1:3]])
    u.notes.remove(u.notes[0])
    print(' ', [n.text for n in u.notes])
    u.hits.add(Hit(n=1))
    u.hits.add_all([Hit(n=2), Hit(n=3)])
    s.flush()
    s.execute(u.hits.insert(), [{'n': 4}, {'n': 5}])
    print(' ', s.scalars(u.hits.select().where(Hit.n > 1).with_only_columns(Hit.n)).all(), s.execute(u.hits.delete().where(Hit.n == 2)).rowcount, s.execute(u.hits.update().values(n=Hit.n * 10)).rowcount)
    attempt('iterate', iter, u.hits)
    s.commit()

title('loading')
# Objects that nothing refers to leave a session at once with reference counts. gc.collect() makes it so everywhere, where it shows.
with Make() as s:
    names = [f'n{i}' for i in range(6)]
    clubs = [Club(name=n) for n in ('red', 'blue', 'green')]
    s.add_all(clubs)
    for i, n in enumerate(names):
        s.add(x := User(name=n, amount=i * 10, mails=[Mail(address=f'{n}{j}@x', kind=f'k{j}') for j in range(i % 3)], clubs=set(clubs[:i % 4])))
        s.flush()
        x.card = Card() if i % 2 else None
    s.commit()
for name, option in [('lazy', None), ('joined', joinedload(User.mails)), ('selectin', selectinload(User.mails).joinedload(Mail.user)), ('subquery', subqueryload(User.mails)), ('immediate', immediateload(User.mails)), ('raise', raiseload(User.mails)), ('noload', noload(User.mails)), ('joined many', joinedload(User.clubs)),
                     ('selectin many', selectinload(User.clubs).selectinload(Club.users)), ('selectin one', selectinload(User.card)), ('and', selectinload(User.mails.and_(Mail.kind == 'k1'))), ('recursive', selectinload(User.team, recursion_depth=2)), ('only', load_only(User.name)), ('defer', defer(User.name)), ('undefer', undefer(User.big)),
                     ('group', sa.orm.undefer_group('large')), ('raise column', load_only(User.name, raiseload=True)), ('dict', selectinload(User.by_kind)), ('wildcard', lazyload('*')), ('nothing', joinedload(Mail.user))]:
    print('--', name)
    with Make() as s:
        def rows():
            q = select(User).where(User.name.like('n%')).order_by(User.id).limit(4)
            q = q if option is None else q.options(option)
            return [(x.name, list(map(repr, x.mails)), sorted(map(repr, x.clubs)), x.card is not None, sorted(x.by_kind), x.nick, sorted(inspect(x).unloaded)) for x in s.scalars(q).unique()]
        attempt('rows', rows)
with Make() as s:
    attempt('contains eager', lambda: [(x.name, x.mails) for x in s.scalars(select(User).join(User.mails).where(Mail.kind == 'k1').options(contains_eager(User.mails))).unique()])
    attempt('not unique', lambda: s.scalars(select(User).options(joinedload(User.mails))).all())
    attempt('populate', lambda: [x.mails for x in s.scalars(select(User).options(selectinload(User.mails)).execution_options(populate_existing=True))])
    gc.collect()
    attempt('get', lambda: (s.get(User, 1), s.get(User, 99), s.get(User, 1, with_for_update=True), s.get_one(User, 1).name))
    attempt('get one', s.get_one, User, 99)
    attempt('composite key', s.get, Item, (1,))
detached = None
with Make() as s:
    detached = s.scalars(select(User).where(User.name == 'n1')).one()
attempt('detached', lambda: detached.mails)
attempt('detached', lambda: (inspect(detached).detached, object_session(detached), detached.name))

title('queries')
with Make() as s:
    other = aliased(User)
    for name, q in [
        ('rows', select(User.name, func.count(Mail.id).label('n')).outerjoin(User.mails).group_by(User.name).order_by(User.name)), ('hybrid', select(User.label).where(User.label == 'n1!')), ('method', select(User.name).where(User.longer(2))), ('alias', select(User.name, other.name).join(User.chief.of_type(other))),
        ('exists', select(User.name).where(User.mails.any(Mail.kind == 'k1'))), ('composite', select(User.money).where(User.money == Money(10, 'EUR'))), ('decorator', select(User.fee).where(User.fee > 1)), ('bundle', select(sa.orm.Bundle('b', User.name, User.amount)).limit(2)), ('entity and column', select(User, User.amount).limit(2)),
        ('window', select(User.name, func.row_number().over(order_by=User.amount.desc())).limit(3)), ('cte', select((c := select(User.name).where(User.amount > 20).cte('c')).c.name)), ('json', select(User.data['a'][1].as_string(), User.data['b'].as_integer()).where(User.data.is_not(None))), ('text', select(User).from_statement(text('SELECT * FROM user WHERE amount = :a').bindparams(a=20))),
        ('union', select(User.name).where(User.amount == 10).union(select(Club.name)).order_by('name')), ('enum', select(User.color, User.token).where(User.color == Color.RED)), ('in', select(User.name).where(User.name.in_(['n1', 'n2']))), ('in empty', select(User.name).where(User.name.in_([]))), ('proxy', select(User.name).where(User.addresses.contains('n20@x'))),
    ]:
        attempt(name, lambda: s.execute(q).all())
        attempt('  again', lambda: s.execute(q).first())
    r = s.execute(select(User.name, User.amount).order_by(User.id))
    print(' ', r.keys(), r.fetchone()._asdict(), r.fetchmany(2), r.mappings().first(), r.closed)
    for how in ('one', 'one_or_none', 'scalar_one', 'scalar', 'first'):
        for wanted in ('n1', 'none', 'n%'):
            attempt(f'{how} {wanted}', lambda: getattr(s.execute(select(User.name).where(User.name.like(wanted))), how)())
    print(' ', [len(p) for p in s.scalars(select(User).execution_options(yield_per=3)).partitions()], [len(p) for p in s.execute(select(Mail.id)).partitions(4)], [n for n in s.scalars(select(User.name).execution_options(stream_results=True, max_row_buffer=2))])
    attempt('yield joined', lambda: s.scalars(select(User).options(joinedload(User.mails)).execution_options(yield_per=3)).unique().all())
    q = s.query(User).filter(User.amount > 10).filter_by(unit='EUR').order_by(User.name.desc())
    print(' ', q.count(), q[1:3], q.first(), q.with_entities(User.name).all(), q.exists(), s.query(q.exists()).scalar())
    attempt('query one', q.one)
    gc.collect()
    attempt('query', lambda: (s.query(User.name, Mail.address).join(User.mails).slice(0, 2).all(), s.query(func.max(User.amount)).scalar(), s.query(User).get(1)))
    frozen = s.execute(select(User.name).limit(2)).freeze()
    print(' ', frozen().all(), frozen().scalars().all(), s.execute(select(User.name, User.id).limit(2)).tuples().all(), s.execute(select(User.id, User.name).limit(3)).columns('name').all())

title('merge, states and identity')
with Make() as s:
    m = s.merge(User(id=1, name='chief', nick='merged', mails=[Mail(address='m@x')]))
    print(' ', m.nick, s.dirty, m.mails)
    s.rollback()
    x = s.get(User, 1)
    print(' ', x is s.get(User, 1), len(s.identity_map), x in s, list(map(repr, s)))
    s.expunge(x)
    print(' ', x in s, inspect(x).detached)
    s.add(x)
    sa.orm.make_transient(x)
    print(' ', inspect(x).transient, x.id)
    gc.collect()
    attempt('two sessions', lambda: (s.add(y := s.get(User, 2)), Make().add(y)))
    gc.collect()
    s.delete(s.get(User, 2))
    print(' ', s.deleted)
    s.flush()
    print(' ', s.execute(text('SELECT count(*) FROM mail')).scalar(), s.execute(text('SELECT count(*) FROM card')).scalar())
    s.rollback()
    attempt('delete pending', s.delete, User(name='never'))
with Make() as s:
    a = s.get(User, 1)
    a.nick
    s.execute(text('UPDATE user SET version = version + 5 WHERE id = 1'))
    a.nick = 'stale'
    attempt('version', s.flush)
    s.rollback()

title('transactions')
with Make() as s:
    with s.begin():
        s.add(Club(name='outer'))
        with s.begin_nested() as nested:
            s.add(Club(name='inner'))
            nested.rollback()
        with s.begin_nested():
            s.add(Club(name='inner2'))
    print(' ', s.scalars(select(Club.name).order_by(Club.id)).all(), s.in_transaction(), s.in_nested_transaction())
    s.rollback()

    def fails():
        with s.begin():
            s.add(Club(name='never'))
            raise KeyError('x')
    attempt('fails', fails)
    attempt('twice', lambda: (s.begin(), s.begin()))
    s.rollback()
    print(' ', s.scalar(select(func.count()).select_from(Club)))
with e.connect() as c:
    t = c.begin()
    s = Session(c, join_transaction_mode='create_savepoint')
    s.add(Club(name='test'))
    s.commit()
    s.rollback()
    s.close()
    t.rollback()
    print(' ', c.execute(select(func.count()).select_from(Club)).scalar())
    attempt('begun', c.begin)
    c.rollback()
    with c.begin():
        p = c.begin_nested()
        c.execute(insert(Club), {'name': 'z'})
        p.commit()
    attempt('two phase', c.begin_twophase)
    c.rollback()
    attempt('isolation', lambda: (c.get_isolation_level(), c.default_isolation_level))
attempt('closed', c.execute, select(1))

title('bulk')
with Make() as s:
    s.execute(insert(Club), [{'name': f'b{i}'} for i in range(3)])
    print(' ', s.scalars(insert(Club).returning(Club), [{'name': f'r{i}'} for i in range(3)]).all())
    print(' ', s.scalars(insert(Club).returning(Club.id, sort_by_parameter_order=True), [{'name': f'o{i}'} for i in range(3)]).all())
    s.execute(update(Club), [{'id': 1, 'name': 'first'}, {'id': 2, 'name': 'second'}])
    c1 = s.get(Club, 1)
    for how in ('evaluate', 'fetch', 'auto', False):
        r = s.execute(update(Club).where(Club.id == 1).values(name=Club.name + '+'), execution_options={'synchronize_session': how})
        print(' ', how, r.rowcount, c1.name)
    print(' ', s.execute(delete(Club).where(Club.name.like('b_')).returning(Club.name)).all())
    attempt('evaluate', s.execute, update(Club).where(func.lower(Club.name) == 'x').values(name='y'), execution_options={'synchronize_session': 'evaluate'})
    s.bulk_save_objects([Club(name='s1'), Club(name='s2')], return_defaults=True)
    s.bulk_insert_mappings(Club, [{'name': 'm1'}])
    s.bulk_update_mappings(Club, [{'id': 1, 'name': 'back'}])
    s.add_all([Club(name=f'x{i}') for i in range(1100)])
    s.flush()
    print(' ', s.scalar(select(func.count(Club.id))))
    from sqlalchemy.dialects.sqlite import insert as upsert
    q = upsert(User).values(name='n1', version=1, made=datetime.datetime(2026, 1, 1))
    print(' ', s.scalars(q.on_conflict_do_update(index_elements=['name'], set_={'nick': 'up'}).returning(User), execution_options={'populate_existing': True}).one().nick)
    s.rollback()

title('keys, defaults and lists')
with Make() as s:
    i = Item(a=1, b='x', parts=[Part(name='p0'), Part(name='p1')])
    s.add(i)
    s.commit()
    print(' ', i.made, i.up, i.twice, [(p.name, p.position) for p in i.parts])
    i.parts.insert(0, Part(name='first'))
    i.parts.pop()
    i.a = 5
    attempt('key', s.commit)
    s.rollback()
    print(' ', s.get(Item, (5, 'x')) is i, [(p.name, p.position) for p in i.parts], i.up, i.twice)
    d = Data(x=1)
    print(' ', d, d == Data(x=1))
    s.add(d)
    s.commit()
    print(' ', d.z, d)

title('inheritance')
with Make() as s:
    s.add_all([Shape(name='s'), Circle(name='c', radius=5), Square(name='q', side=2), Ring(name='r', radius=3, hole=1)])
    s.commit()
with Make() as s:
    print(' ', s.scalars(select(Shape).order_by(Shape.id)).all(), s.scalars(select(Circle)).all(), s.scalars(select(Square.side)).all())
    everything = with_polymorphic(Shape, '*')
    print(' ', [(type(x).__name__, sorted(k for k in x.__dict__ if k[0] != '_')) for x in s.scalars(select(everything).where(sa.or_(everything.Circle.radius > 4, everything.Square.side == 2)))])
    ring = s.scalars(select(Ring)).one()
    ring.radius, ring.hole = 9, 2
    s.commit()
    s.delete(ring)
    s.commit()
    print(' ', s.execute(update(Square).values(side=7)).rowcount, s.execute(delete(Shape).where(Shape.name == 's')).rowcount)
    gc.collect()
    s.execute(text("INSERT INTO shape (kind, name) VALUES ('alien', 'a')"))
    attempt('unknown kind', lambda: s.scalars(select(Shape)).all())
    gc.collect()
    attempt('wrong kind', s.get, Square, 2)
    s.rollback()


class Old(DeclarativeBase):
    pass


class Animal(AbstractConcreteBase, Old):
    strict_attrs = True
    name = mapped_column(String)


class Dog(Animal):
    __tablename__ = 'dog'
    id = mapped_column(Integer, primary_key=True)
    bark = mapped_column(String)
    __mapper_args__ = {'polymorphic_identity': 'dog', 'concrete': True}


class Cat(Animal):
    __tablename__ = 'cat'
    id = mapped_column(Integer, primary_key=True)
    lives = mapped_column(Integer)
    __mapper_args__ = {'polymorphic_identity': 'cat', 'concrete': True}


Old.registry.configure()
Old.metadata.create_all(e)
with Make() as s:
    s.add_all([Dog(name='d', bark='w'), Cat(name='c', lives=9)])
    s.commit()
    print(' ', sorted((type(a).__name__, a.name) for a in s.scalars(select(Animal))))

title('events')
hearing = True


def listener(name):
    def hear(*a, **k):
        # Users only: objects of different classes come in the order of a set.
        if hearing and not any(isinstance(x, Base) and not isinstance(x, User) for x in a):
            print('    event', name, [show(x) for x in a if isinstance(x, (User, str))])
    return hear


for target, names in ((User, ('init', 'load', 'refresh', 'expire')), (sa.orm.Mapper, ('before_insert', 'after_insert', 'before_update', 'after_update', 'before_delete', 'after_delete')),
                      (Session, ('before_flush', 'after_flush', 'after_flush_postexec', 'before_commit', 'after_commit', 'after_rollback', 'after_soft_rollback', 'after_begin', 'transient_to_pending', 'pending_to_persistent', 'persistent_to_deleted', 'persistent_to_detached', 'deleted_to_detached', 'loaded_as_persistent', 'pending_to_transient', 'after_transaction_create', 'after_transaction_end'))):
    for name in names:
        event.listen(target, name, listener(name))
event.listen(User.nick, 'set', lambda target, value, old, initiator: print('    set', show(value), show(old)) or value.upper(), retval=True)
event.listen(User.mails, 'append', lambda target, value, initiator: print('    append', value))
event.listen(User.mails, 'remove', lambda target, value, initiator: print('    remove', value))


@event.listens_for(Session, 'do_orm_execute')
def execute(state):
    print('    execute', state.is_select, state.is_orm_statement, state.is_relationship_load, state.is_column_load)


with Make() as s:
    z = User(name='events')
    s.add(z)
    z.nick = 'low'
    z.mails.append(Mail(address='e@x'))
    s.commit()
    print(' ', z.nick)
    z.mails.clear()
    s.commit()
    s.delete(z)
    s.commit()
    s.add(z2 := User(name='gone'))
    s.flush()
    s.rollback()
    print(' ', inspect(z2).transient)
sa.event.remove(Session, 'do_orm_execute', execute)
hearing = False
print(' ', sa.event.contains(Session, 'do_orm_execute', execute))

title('pickling')
with Make() as s:
    n = s.scalars(select(User).where(User.name == 'n2').options(selectinload(User.mails), defer(User.color))).one()
    n.data = {'k': 1}
    copied = pickle.loads(pickle.dumps(n))
    print(' ', copied, copied.mails, sorted(inspect(copied).unloaded), inspect(copied).detached, copied.data, type(copied.data).__name__)
    s.rollback()
with Make() as s:
    s.add(copied)
    copied.data['k'] = 2
    s.flush()
    print(' ', copied.data, copied.color)
    rows = s.execute(select(User.id, User.name).limit(2)).all()
    print(' ', pickle.loads(pickle.dumps(rows)), copied.mails)
    q = select(User).where(User.name == 'n2').options(selectinload(User.mails))
    attempt('serializer', lambda: s.execute(serializer.loads(serializer.dumps(q, 5), Base.metadata, Session)).scalars().all())
    attempt('expression', lambda: pickle.loads(pickle.dumps(User.__table__.c.name == 'x')))
    attempt('metadata', lambda: sorted(pickle.loads(pickle.dumps(MetaData())).tables))
    attempt('table', lambda: [(t.name, [repr(c) for c in t.c][:3]) for t in pickle.loads(pickle.dumps(Club.__table__.metadata)).sorted_tables][:3])
    attempt('error', lambda: pickle.loads(pickle.dumps(exc.IntegrityError('SELECT 1', {'a': 1}, sqlite3.IntegrityError('x')))))
    s.rollback()

title('reflection')
i = inspect(e)
for t in i.get_table_names():
    print(' ', t, [(c['name'], str(c['type']), c['nullable'], c['default'], c['primary_key'], c.get('computed')) for c in i.get_columns(t)])
    print('   ', i.get_pk_constraint(t), i.get_foreign_keys(t), i.get_indexes(t), i.get_unique_constraints(t), i.get_check_constraints(t))
attempt('missing', i.get_columns, 'nothing')
print(' ', i.get_view_names(), i.has_table('user'), i.get_schema_names(), i.get_sorted_table_and_fkc_names()[-1][0], attempt('options', i.get_table_options, 'user'))
reflected = MetaData()
reflected.reflect(e, only=['user', 'mail', 'member'])
print(' ', sorted(reflected.tables), repr(reflected.tables['mail']))
attempt('no table', Table, 'nothing', MetaData(), autoload_with=e)
Auto = automap_base()
Auto.prepare(autoload_with=e)
print(' ', sorted(k for k in Auto.classes.keys()), sorted(r.key for r in inspect(Auto.classes.mail).relationships), sorted(r.key for r in inspect(Auto.classes.club).relationships))
with Make() as s:
    print(' ', [(m.address, m.user.name) for m in s.scalars(select(Auto.classes.mail).limit(2))])

title('pools')
events = []
for cls, options in ((QueuePool, {'pool_size': 1, 'max_overflow': 1, 'pool_timeout': 0.05}), (NullPool, {}), (StaticPool, {}), (SingletonThreadPool, {'pool_size': 2})):
    p = create_engine('sqlite://', poolclass=cls, connect_args={'check_same_thread': False}, **options)
    for name in ('connect', 'first_connect', 'checkout', 'checkin', 'reset', 'invalidate', 'close', 'detach', 'soft_invalidate', 'close_detached'):
        event.listen(p, name, (lambda name: lambda *a: events.append(name))(name))
    a = p.connect()
    b = p.connect()
    attempt('third', lambda: p.connect().close())
    print(' ', clean(re.sub(r'id:\d+', 'id:N', p.pool.status())), a.connection.dbapi_connection is b.connection.dbapi_connection, a.closed, a.invalidated)
    a.invalidate()
    attempt('invalid', lambda: a.execute(select(1)).scalar())
    a.close()
    b.detach()
    b.close()
    with p.connect() as x:
        print(' ', x.info, x.scalar(select(5)))
    p.dispose()
    print(' ', events)
    events.clear()
p = create_engine('sqlite://', pool_pre_ping=True, pool_recycle=0, pool_use_lifo=True, poolclass=QueuePool)
for i in range(2):
    with p.connect() as x:
        print(' ', x.scalar(text('SELECT sqlite_version() IS NOT NULL')))
p.dispose()

title('threads')
f = engine('sqlite:///threads.db', connect_args={'timeout': 20})
log.setLevel(logging.WARNING)
Base.metadata.create_all(f)
Scoped = scoped_session(sessionmaker(f))
problems = []


@event.listens_for(f, 'begin')
def immediate(connection):
    connection.exec_driver_sql('COMMIT')
    connection.exec_driver_sql('BEGIN IMMEDIATE')


def work(n):
    try:
        for k in range(10):
            Scoped.add(Club(name=f't{n}-{k}'))
            Scoped.commit()
            Scoped.scalars(select(Club).where(Club.name == f't{n}-{k}')).one()
        Scoped.remove()
    except Exception as problem:
        problems.append(describe(problem))


threads = [threading.Thread(target=work, args=(n,)) for n in range(6)]
for t in threads:
    t.start()
for t in threads:
    t.join()
print(' ', problems, Scoped.scalar(select(func.count(Club.id))), Scoped() is Scoped())
Scoped.remove()
f.dispose()
log.setLevel(logging.INFO)

title('Core')
with e.connect() as c:
    t = Table('kinds', MetaData(), Column('id', Integer, primary_key=True), Column('d', sa.Date), Column('t', sa.Time), Column('dt', sa.DateTime), Column('i', sa.Interval), Column('n', Numeric(10, 3)), Column('f', sa.Float), Column('b', sa.Boolean), Column('bin', LargeBinary), Column('j', JSON), Column('u', sa.Uuid), Column('e', Enum(Color)), Column('p', PickleType))
    t.create(c)
    values = dict(d=datetime.date(2026, 1, 2), t=datetime.time(1, 2, 3, 4), dt=datetime.datetime(2026, 1, 2, 3, 4, 5, 6), i=datetime.timedelta(days=2, microseconds=5), n=decimal.Decimal('1.234'), f=0.1, b=True, bin=b'\x00\xff', j={'a': [None, 1.5]}, u=uuid.UUID(int=77), e=Color.BLUE, p=(1, {2}))
    r = c.execute(insert(t).values(**values))
    print(' ', r.inserted_primary_key, r.lastrowid, r.rowcount, r.returns_rows)
    row = c.execute(select(t)).one()
    print(' ', row, row[1:] == tuple(values.values()), row.d, row._mapping['n'], row._fields)
    for k, wrong in (('d', 'x'), ('dt', 5), ('b', 7), ('e', 'GREEN'), ('n', 'x'), ('u', 'x'), ('j', object()), ('bin', 5)):
        attempt(k, c.execute, insert(t).values(**{k: wrong}))
    c.exec_driver_sql("INSERT INTO kinds (d, dt, e, j, n) VALUES ('no', 'no', 'GREEN', '{', 'x')")
    for k in ('d', 'dt', 'e', 'j', 'n'):
        attempt(k, lambda: c.execute(select(t.c[k]).order_by(t.c.id.desc())).first())
    attempt('missing', c.execute, text('SELECT nothing'))
    attempt('value', c.execute, text('SELECT :x'))
    attempt('column', lambda: row.nothing)
    attempt('many', lambda: c.execute(insert(t), [{'f': 1.0}, {'b': True}]))
    r = c.execute(select(t.c.id))
    print(' ', r.fetchall(), r.fetchone() if not r.closed else 'closed')
    attempt('after close', r.fetchone)
    attempt('no rows', c.execute(update(t).values(f=2)).fetchall)
    print(' ', c.execute(text('SELECT 1 AS a, 2 AS a')).all(), c.execute(text('SELECT 1 AS a, 2 AS b')).mappings().all())
    attempt('ambiguous', lambda: c.execute(text('SELECT 1 AS a, 2 AS a')).one().a)
    c.rollback()

title('cache')
cache = {}
with e.connect().execution_options(compiled_cache=cache) as c:
    for i in range(3):
        c.execute(select(User.name).where(User.id == i)).all()
        c.execute(select(User.name).where(User.id.in_(range(i)))).all()
    print(' ', len(cache))
small = create_engine('sqlite://', query_cache_size=2)
with small.connect() as c:
    for i in range(12):
        c.execute(select(sa.literal(i).label(f'c{i % 5}'))).all()
    print(' ', len(small._compiled_cache))
Base.metadata.drop_all(e)
e.dispose()
