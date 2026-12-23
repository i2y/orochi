"""The SQL that SQLAlchemy makes: one collection of statements, Core and ORM, for each of its dialects, with parameters, types of the result, literals and errors."""
import datetime
import decimal
import enum
import itertools
import re
import uuid

import sqlalchemy as sa
from sqlalchemy import (
    ARRAY, JSON, BigInteger, Boolean, CheckConstraint, Column, Computed, Date, DateTime, Double, Enum, Float, ForeignKey, ForeignKeyConstraint, Identity, Index, Integer, Interval, LargeBinary, MetaData, Numeric, PrimaryKeyConstraint, Sequence,
    SmallInteger, String, Table, Text, Time, TypeDecorator, Unicode, UnicodeText, UniqueConstraint, Uuid, all_, and_, any_, bindparam, case, cast, collate, column, delete, desc, distinct, except_, exists, extract, false, func, insert,
    intersect, join, lateral, literal, literal_column, not_, null, nulls_first, nulls_last, or_, outerjoin, select, table, tablesample, text, true, try_cast, tuple_, type_coerce, union, union_all, update, values, within_group,
)
from sqlalchemy.dialects import mssql, mysql, oracle, postgresql, sqlite
from sqlalchemy.ext.associationproxy import association_proxy
from sqlalchemy.ext.compiler import compiles
from sqlalchemy.ext.hybrid import hybrid_property
from sqlalchemy.orm import (
    DeclarativeBase, Mapped, aliased, column_property, composite, contains_eager, defer, foreign, joinedload, load_only, mapped_column, raiseload, relationship, remote, selectinload, undefer, with_loader_criteria,
)
from sqlalchemy.schema import AddConstraint, CreateIndex, CreateSchema, CreateSequence, CreateTable, DropConstraint, DropIndex, DropTable
from sqlalchemy.sql import coercions, operators, roles, visitors
from sqlalchemy.sql.expression import ColumnElement

from common import attempt, clean, describe, show, title

DIALECTS = [
    ('sqlite', sqlite.dialect()), ('postgresql', postgresql.dialect()), ('asyncpg', postgresql.asyncpg.dialect()), ('pg8000', postgresql.pg8000.dialect()), ('mysql', mysql.dialect()), ('mariadb', mysql.dialect(is_mariadb=True)), ('oracle', oracle.dialect()), ('mssql', mssql.dialect()),
]
dict(DIALECTS)['mysql'].server_version_info = (8, 0, 36)
dict(DIALECTS)['mssql'].server_version_info = (15, 0)
dict(DIALECTS)['mssql']._supports_offset_fetch = True


class Color(enum.Enum):
    RED = 'r'
    BLUE = 'b'


class Shout(TypeDecorator):
    impl = String
    cache_ok = True

    def process_bind_param(self, value, dialect):
        return None if value is None else value.upper()

    def bind_expression(self, bindvalue):
        return func.trim(bindvalue)

    def column_expression(self, column):
        return func.lower(column)


meta = MetaData(naming_convention={'ix': 'ix_%(column_0_label)s', 'uq': 'uq_%(table_name)s_%(column_0_name)s', 'ck': 'ck_%(table_name)s_%(constraint_name)s', 'fk': 'fk_%(table_name)s_%(column_0_name)s_%(referred_table_name)s', 'pk': 'pk_%(table_name)s'})
users = Table('users', meta, Column('id', Integer, primary_key=True), Column('name', String(50), nullable=False, index=True), Column('age', Integer, CheckConstraint('age >= 0', name='age')), Column('email', String(100), unique=True), Column('data', JSON),
              Column('created', DateTime(timezone=True), server_default=func.now()), Column('balance', Numeric(10, 2), default=decimal.Decimal('0')), Column('active', Boolean, default=True), Column('color', Enum(Color)), Column('shout', Shout(20)))
orders = Table('orders', meta, Column('id', Integer, Identity(start=5, increment=2), primary_key=True), Column('user_id', ForeignKey('users.id', ondelete='CASCADE', onupdate='SET NULL', deferrable=True, initially='DEFERRED')), Column('total', Float), Column('note', Text), Column('when', Date),
               Column('twice', Float, Computed('total * 2', persisted=True)), comment='all "orders"')
lines = Table('order lines', meta, Column('order', Integer, primary_key=True), Column('line', SmallInteger, primary_key=True, autoincrement=False), Column('select', String(10), quote=True), Column('Mixed', Unicode(20), comment="it's"), ForeignKeyConstraint(['order'], ['orders.id']), UniqueConstraint('select', 'Mixed'),
              Index('lower_mixed', func.lower(text('"Mixed"')), unique=True), schema='shop')
types = Table('types', meta, Column('id', BigInteger, Sequence('types_seq', start=3), primary_key=True), Column('b', Boolean(create_constraint=True, name='b')), Column('si', SmallInteger), Column('f', Float(24)), Column('dd', Double), Column('n', Numeric(asdecimal=False)), Column('d', Date), Column('t', Time), Column('dt', DateTime),
              Column('i', Interval), Column('bin', LargeBinary(100)), Column('big', LargeBinary), Column('u', Uuid), Column('us', Uuid(native_uuid=False, as_uuid=False)), Column('j', JSON), Column('ut', UnicodeText), Column('e', Enum('a', 'b', name='letters', create_constraint=True, native_enum=False)), Column('c', sa.CHAR(3)), Column('v', sa.VARCHAR(5, collation='C')))
arrays = Table('arrays', MetaData(), Column('id', postgresql.UUID, primary_key=True), Column('tags', postgresql.ARRAY(String)), Column('grid', postgresql.ARRAY(Integer, dimensions=2)), Column('doc', postgresql.JSONB), Column('ip', postgresql.INET), Column('span', postgresql.INT4RANGE), Column('words', postgresql.TSVECTOR), Column('h', postgresql.HSTORE),
               postgresql.ExcludeConstraint(('span', '&&'), name='no_overlap'), Index('ix_doc', 'doc', postgresql_using='gin', postgresql_ops={'doc': 'jsonb_path_ops'}), Index('ix_part', 'ip', postgresql_where=text('ip IS NOT NULL'), postgresql_include=['id'], postgresql_concurrently=True))
u, o, li, ty = users.c, orders.c, lines.c, types.c


class double(ColumnElement):
    inherit_cache = True
    type = Integer()

    def __init__(self, inner):
        self.inner = coercions.expect(roles.ExpressionElementRole, inner)


@compiles(double)
def compile_double(element, compiler, **kw):
    return f'double({compiler.process(element.inner, **kw)})'


@compiles(double, 'mssql')
def compile_double_mssql(element, compiler, **kw):
    return f'({compiler.process(element.inner, **kw)} * 2)'


def core():
    """Pairs of a name and a function that gives a statement."""
    a, b = users.alias('a'), users.alias()
    old = select(u.id, u.name).where(u.age > 60).subquery('old')
    totals = select(o.user_id, func.sum(o.total).label('sum')).group_by(o.user_id).cte('totals')
    yield 'plain', lambda: select(users)
    yield 'columns', lambda: select(u.id, u.name.label('n'), (u.age + 1).label('next'), literal(5), literal('x').label('x'), null(), true(), false())
    yield 'where', lambda: select(u.id).where(u.name == 'x', u.age > 5).where(or_(u.id == 1, and_(u.id == 2, not_(u.name != 'y'))))
    yield 'null', lambda: select(u.id).where(u.name == None, u.age != None, u.email.is_(None), u.email.is_not(None), u.age.is_distinct_from(5), u.age.is_not_distinct_from(None))  # noqa: E711
    yield 'booleans', lambda: select(u.id).where(u.active, ~u.active, u.active == True, u.active.is_(True), u.active.is_(false()))  # noqa: E712
    yield 'in', lambda: select(u.id).where(u.id.in_([1, 2, 3]), u.id.not_in([4]), u.name.in_([]), u.name.not_in([]), u.id.in_(select(o.user_id)), tuple_(u.id, u.name).in_([(1, 'a'), (2, 'b')]), tuple_(u.id, u.name).in_([]))
    yield 'in bound', lambda: select(u.id).where(u.id.in_(bindparam('ids', expanding=True)), u.name == bindparam('name', 'dflt'), u.age == bindparam('age', type_=Integer, required=True))
    yield 'like', lambda: select(u.id).where(u.name.like('a%'), u.name.ilike('B_'), u.name.not_like('c', escape='/'), u.name.startswith('d%', autoescape=True), u.name.endswith('e'), u.name.contains('f/g', escape='^'), u.name.icontains('H'), u.name.istartswith('I'), u.name.iendswith('J'))
    yield 'match', lambda: select(u.id).where(u.name.match('word'), u.name.regexp_match('^a.*'), u.name.regexp_match('b', flags='i'), ~u.name.regexp_match('c'), u.name.regexp_replace('a', 'b', flags='g') == 'x')
    yield 'numbers', lambda: select(u.age + 1, u.age - 2, u.age * 3, u.age / 4, u.age // 5, u.age % 6, -u.age, 7 - u.age, u.balance / 2, u.age + u.balance, (u.age + 1) * 2, u.age + 1 * 2, u.age.bitwise_and(3), u.age.bitwise_or(4), u.age.bitwise_xor(5), u.age.bitwise_not(), u.age.bitwise_lshift(1), u.age.bitwise_rshift(2))
    yield 'text', lambda: select(u.name + 'x', u.name.concat(u.email), 'y' + u.name, func.length(u.name), func.char_length(u.name), u.name.collate('de_DE'), collate(u.name, 'fr_FR').desc())
    yield 'between', lambda: select(u.id).where(u.age.between(1, 5), ~u.age.between(2, 3), u.age.between(7, 6, symmetric=True))
    yield 'order', lambda: select(u.id).order_by(u.name, desc(u.age), u.id.asc(), nulls_first(u.email), nulls_last(u.age.desc()), 'name', text('1'))
    yield 'order by label', lambda: select((u.age * 2).label('double'), u.name).order_by('double', desc('double'))
    yield 'limit', lambda: select(u.id).order_by(u.id).limit(10)
    yield 'offset', lambda: select(u.id).order_by(u.id).offset(5)
    yield 'limit offset', lambda: select(u.id, u.name).order_by(u.id).limit(10).offset(5)
    yield 'limit expression', lambda: select(u.id).order_by(u.id).limit(bindparam('n') + 1).offset(literal_column('3'))
    yield 'fetch', lambda: select(u.id).order_by(u.id).fetch(5, with_ties=True)
    yield 'fetch percent', lambda: select(u.id).order_by(u.id).offset(1).fetch(5, percent=True)
    yield 'slice', lambda: select(u.id).order_by(u.id).slice(2, 7)
    yield 'limit without order', lambda: select(u.id).limit(3).offset(1)
    yield 'distinct', lambda: select(u.name).distinct()
    yield 'distinct on', lambda: select(u.name, u.age).distinct(u.name)
    yield 'group', lambda: select(u.name, func.count(), func.count(u.id), func.count(distinct(u.age)), func.max(u.age), func.sum(u.balance), func.avg(u.age)).group_by(u.name).having(func.count(u.id) > 2)
    yield 'grouping sets', lambda: union_all(*(select(u.name, func.count()).group_by(g) for g in (func.rollup(u.name, u.age), func.cube(u.name), func.grouping_sets(tuple_(u.name), tuple_(u.age, u.id)))))
    yield 'filter', lambda: select(func.count(u.id).filter(u.age > 5), func.sum(u.age).filter(u.active, u.name == 'x').over(partition_by=u.name))
    yield 'windows', lambda: select(func.row_number().over(order_by=u.id), func.rank().over(partition_by=[u.name, u.age], order_by=[u.id.desc()]), func.sum(u.age).over(order_by=u.id, rows=(None, 0)), func.sum(u.age).over(order_by=u.id, range_=(-5, 10)), func.sum(u.age).over(order_by=u.id, groups=(1, 2)), func.sum(u.age).over(rows=(-3, None)))
    yield 'within group', lambda: select(func.percentile_cont(0.5).within_group(u.age), within_group(func.mode(), u.age.desc()), func.percentile_disc(0.1).within_group(u.age, u.id).over(partition_by=u.name))
    yield 'aggregate order', lambda: select(func.string_agg(u.name, ',').aggregate_order_by(u.name.desc()), func.aggregate_strings(u.name, '; '))
    yield 'functions', lambda: select(func.now(), func.current_timestamp(), func.current_date(), func.coalesce(u.name, 'x'), func.nullif(u.age, 0), func.myschema.thing(1, 'a'), func.concat('a', u.name), func.random(), func.cast(u.age, String) if False else func.lower('X'), func.pow(u.age, 2), func.next_value(Sequence('s')))
    yield 'function types', lambda: select(func.f(type_=Integer) + 1, func.g(u.name, type_=JSON)['a'], func.max(u.created), func.char_length('x') + 5)
    yield 'table functions', lambda: union_all(select(func.generate_series(1, 5).table_valued('value')), select(func.json_each('{}').table_valued('key', 'value', name='j').c.key), select(func.unnest(text("'{1}'")).column_valued('x')))
    yield 'table function with ordinality', lambda: select(func.generate_series(4, 1, -1).table_valued('gen', with_ordinality='ord').render_derived(name='t'))
    yield 'case', lambda: select(case((u.age < 5, 'a'), (u.age < 10, 'b'), else_='c'), case({'x': 1, 'y': 2}, value=u.name), case((u.age == 1, u.name)))
    yield 'cast', lambda: select(cast(u.age, String), cast(u.age, String(5)), cast('5', Integer), cast(u.name, Numeric(8, 3)), cast(u.name, DateTime), cast(u.name, Boolean), cast(u.name, LargeBinary), cast(u.name, Float), cast(u.data, JSON), type_coerce(u.name, Integer) + 5, u.age.cast(Text), cast(u.age, BigInteger), cast(u.age, Date), cast(u.name, Enum(Color)), cast(u.name, Uuid))
    yield 'try cast', lambda: select(try_cast(u.name, Integer))
    yield 'extract', lambda: select(extract('year', u.created), extract('dow', u.created), extract('epoch', u.created), extract('milliseconds', u.created))
    yield 'dates', lambda: select(u.created + datetime.timedelta(days=1), u.created - u.created, u.created > datetime.datetime(2026, 1, 2, 3, 4, 5), o.when == datetime.date(2026, 1, 2))
    yield 'json', lambda: select(u.data['a'], u.data['a']['b'], u.data[5], u.data[('a', 1, 'b')], u.data['a'].as_string(), u.data['b'].as_integer(), u.data['c'].as_float(), u.data['d'].as_boolean(), u.data['e'].as_json(), u.data['f'].as_numeric(10, 2)).where(u.data['a'] == {'x': 1}, u.data['z'].as_string() == 'y')
    yield 'join', lambda: select(u.name, o.total).select_from(join(users, orders))
    yield 'join method', lambda: select(u.name, o.total).join(orders, u.id == o.user_id).join_from(orders, lines, isouter=True)
    yield 'outer join', lambda: select(users, orders).select_from(outerjoin(users, orders, full=True))
    yield 'nested join', lambda: select(u.id).select_from(users.join(orders.join(lines), u.id == o.user_id))
    yield 'aliases', lambda: select(a.c.name, b.c.name).where(a.c.id == b.c.age)
    yield 'subquery', lambda: select(old).where(old.c.name == 'x').order_by(old.c.id)
    yield 'scalar subquery', lambda: select(u.name, select(func.count(o.id)).where(o.user_id == u.id).scalar_subquery().label('orders')).where(u.id > select(func.min(o.id)).scalar_subquery())
    yield 'correlate', lambda: select(u.name).where(exists().where(o.user_id == u.id), ~exists(select(li.order).where(li.order == u.id).correlate(users)), select(o.id).correlate_except(orders).where(o.user_id == u.id).exists())
    yield 'lateral', lambda: select(u.name, lateral(select(o.total).where(o.user_id == u.id).limit(1), name='last').c.total).join(literal_column('x'), true()) if False else select(u.name, select(o.total).where(o.user_id == u.id).lateral('last').c.total)
    yield 'any all', lambda: select(u.id).where(u.age > any_(select(o.id).scalar_subquery()), u.age < all_(select(o.id).scalar_subquery()))
    yield 'sample', lambda: select(tablesample(users, func.bernoulli(5), name='s', seed=func.random()).c.id)
    yield 'cte', lambda: select(u.name, totals.c.sum).join(totals, totals.c.user_id == u.id).where(totals.c.sum > 5)
    yield 'cte hints', lambda: select(totals.prefix_with('MATERIALIZED', dialect='postgresql').suffix_with('X', dialect='oracle'))

    def recursive():
        n = select(literal(1).label('n')).cte('numbers', recursive=True)
        n = n.union_all(select(n.c.n + 1).where(n.c.n < 10))
        return select(n, n.alias('m'))
    yield 'recursive', recursive
    yield 'cte nesting', lambda: select(select(totals.c.sum).cte('outer', nesting=True).c.sum)
    yield 'cte dml', lambda: (lambda c: select(c.c.id))(delete(users).where(u.id == 5).returning(u.id).cte('gone'))
    yield 'union', lambda: union(select(u.id), select(o.id)).order_by('id').limit(5)
    yield 'unions', lambda: union_all(select(u.id).order_by(u.id).limit(1), except_(select(o.id), intersect(select(u.id), select(li.order))))
    yield 'union method', lambda: select(select(u.id).union(select(o.id)).subquery('both'))
    yield 'values', lambda: select(values(column('a', Integer), column('b', String), name='v').data([(1, 'x'), (2, 'y')]))
    yield 'values cte', lambda: select(values(column('a', Integer), name='v').data([(1,), (2,)]).cte('w'))
    yield 'for update', lambda: select(u.id).with_for_update()
    yield 'for update more', lambda: select(u.id, o.id).with_for_update(nowait=True, of=users)
    yield 'for update skip', lambda: select(u.id).with_for_update(skip_locked=True, read=True, key_share=True)
    yield 'for update limit', lambda: select(u.id).order_by(u.id).limit(5).with_for_update(of=u.id)
    yield 'hints', lambda: select(u.id).with_hint(users, 'INDEX(%(name)s ix)', 'oracle').with_hint(users, 'WITH (NOLOCK)', 'mssql').with_hint(users, 'USE INDEX (ix)', 'mysql').with_statement_hint('/*+ x */').prefix_with('HIGH_PRIORITY', dialect='mysql').suffix_with('-- end')
    yield 'text', lambda: text("SELECT * FROM users WHERE id = :id AND name = ':no' AND x::int = \\:y").bindparams(id=5)
    yield 'text columns', lambda: select(text('SELECT id, name FROM users').columns(u.id, u.name).subquery('t').c.name)
    yield 'text parts', lambda: select(text('a, b')).select_from(text('some_table')).where(text('a = :a')).group_by(text('b')).params(a='x')
    yield 'light tables', lambda: select(table('light', column('a'), column('B c'), schema='some.schema'))
    yield 'percent', lambda: select(literal_column("'50%'"), column('100%'), u.name == '%s').where(text('x LIKE \'%y\''))
    yield 'own element', lambda: select(double(u.age), double(double(5)))
    yield 'custom operator', lambda: select(u.name.op('->>')('x'), u.age.op('&', precedence=5, is_comparison=True)(3) == 1, u.age.bool_op('@@')(5), u.name.op('SOUNDS LIKE', return_type=Boolean)('y'))
    yield 'labels', lambda: select(u.id, o.id, u.id, li.select, li.Mixed).where(u.id == o.id)
    yield 'labels with tables', lambda: select(users, orders).join(orders).set_label_style(sa.LABEL_STYLE_TABLENAME_PLUS_COL)
    yield 'long names', lambda: select(users.alias('a' * 70).c.id.label('b' * 80), users.alias('c' * 70).c.created)
    yield 'types compared', lambda: select(ty.id).where(ty.b == True, ty.d == datetime.date(2026, 1, 2), ty.t == datetime.time(3, 4, 5), ty.dt < datetime.datetime(2026, 1, 2, 3, 4, 5, 6), ty.i == datetime.timedelta(hours=1), ty.bin == b'\x00\xff', ty.u == uuid.UUID(int=5), ty.us == '0' * 32, ty.j == [1], ty.n == 1.5, ty.e == 'a')  # noqa: E712
    yield 'enum', lambda: select(u.color, u.shout).where(u.color == Color.RED, u.shout == 'abc', u.color.in_([Color.BLUE]))
    yield 'insert', lambda: insert(users).values(name='x', age=5)
    yield 'insert all', lambda: insert(users)
    yield 'insert nothing', lambda: insert(types).values()
    yield 'insert many', lambda: insert(users).values([{'name': 'x', 'age': 1}, {'name': 'y', 'age': 2}])
    yield 'insert select', lambda: insert(orders).from_select(['user_id', 'total'], select(u.id, u.age).where(u.age > 5))
    yield 'insert expression', lambda: insert(users).values(name=func.lower('X'), age=select(func.max(o.id)).scalar_subquery(), color=Color.RED, data={'a': 1}, shout='x')
    yield 'insert returning', lambda: insert(users).values(name='x').returning(u.id, u.created, (u.age + 1).label('n'), u.shout)
    yield 'insert defaults', lambda: insert(orders).values(user_id=1).return_defaults()
    yield 'insert inline', lambda: insert(types).values(b=True).inline()
    yield 'update', lambda: update(users).where(u.id == 5).values(name='x', age=u.age + 1)
    yield 'update all', lambda: update(users)
    yield 'update from', lambda: update(users).where(u.id == o.user_id, o.total > 5).values(name='x')
    yield 'update ordered', lambda: update(users).ordered_values((u.age, 5), (u.name, 'x'))
    yield 'update subquery', lambda: update(users).values({u.age: select(func.count(o.id)).where(o.user_id == u.id).scalar_subquery()}).where(u.id.in_(select(o.user_id)))
    yield 'update returning', lambda: update(users).where(u.id == 5).values(name='x').returning(users)
    yield 'update bound', lambda: update(users).where(u.name == bindparam('old')).values(name=bindparam('new'))
    yield 'delete', lambda: delete(users).where(u.id == 5)
    yield 'delete using', lambda: delete(users).where(u.id == o.user_id).where(o.total == None)  # noqa: E711
    yield 'delete returning', lambda: delete(users).returning(u.id, literal(5))
    yield 'wrong column', lambda: insert(users).values(nothing=5)
    yield 'wrong value', lambda: select(u.id).where(u.id == object())
    yield 'wrong clause', lambda: select(u.id).where(5)
    yield 'wrong order', lambda: select(u.id).order_by('nothing here')
    yield 'wrong join', lambda: select(u.id).join(lines)
    yield 'wrong bool', lambda: select(u.id).where(bool(u.id > 5))
    yield 'wrong union', lambda: union(select(u.id), select(u.id, u.name))
    yield 'wrong in', lambda: select(u.id).where(u.id.in_(5))
    yield 'cartesian', lambda: select(u.id, o.id)
    # What only some dialects know.
    s_insert, p_insert, m_insert = sqlite.insert(users), postgresql.insert(users), mysql.insert(users)
    yield 'sqlite conflict', lambda: s_insert.values(name='x').on_conflict_do_update(index_elements=[u.email], set_={'name': s_insert.excluded.name, 'age': u.age + 1}, where=u.age > 5)
    yield 'sqlite nothing', lambda: s_insert.values(name='x').on_conflict_do_nothing(index_elements=['email'])
    yield 'postgresql conflict', lambda: p_insert.values(name='x').on_conflict_do_update(constraint='uq', set_=dict(name=p_insert.excluded.name)).returning(u.id)
    yield 'postgresql nothing', lambda: p_insert.values([{'name': 'x'}, {'name': 'y'}]).on_conflict_do_nothing()
    yield 'mysql duplicate', lambda: m_insert.values(name='x', age=1).on_duplicate_key_update(name=m_insert.inserted.name, age=func.values(u.age) + 1)
    yield 'mysql limit', lambda: update(users).values(age=1).with_dialect_options(mysql_limit=5, mariadb_limit=5)
    yield 'mysql match', lambda: select(mysql.match(u.name, u.email, against='x y').in_boolean_mode().with_query_expansion())
    yield 'mssql top', lambda: select(u.id).limit(5).with_hint(users, 'WITH (READPAST)')
    ar = arrays.c
    yield 'arrays', lambda: select(ar.tags[1], ar.tags[1:3], ar.grid[1][2], ar.tags.contains(['a']), ar.tags.overlap(['b']), ar.tags.any('x'), ar.tags.all('y', operator=operators.lt), func.array_agg(ar.id), postgresql.array([1, 2]) + postgresql.array([3]), func.array_length(ar.tags, 1), any_(ar.tags) == 'z', ar.tags.concat(['q']))
    yield 'jsonb', lambda: select(ar.doc['a'], ar.doc['a'].astext, ar.doc[('a', 'b')].astext.cast(Integer), ar.doc.contains({'a': 1}), ar.doc.has_key('k'), ar.doc.has_all(postgresql.array(['a'])), ar.doc.has_any(['b']), ar.doc.path_exists('$.a'), ar.doc.path_match('$.a > 1'), ar.doc - 'x', ar.doc.delete_path(['a', 'b']), ar.doc.contained_by({}), ar.doc.concat({'b': 1}))
    yield 'ranges', lambda: select(ar.span.contains(5), ar.span.overlaps(postgresql.Range(1, 5)), ar.span << postgresql.Range(1, 5, bounds='[]'), ar.span + ar.span, ar.span.adjacent_to(ar.span), ar.span == postgresql.Range(empty=True), func.lower(ar.span))
    yield 'postgresql more', lambda: select(ar.words.match('a & b'), ar.words.bool_op('@@')(func.to_tsquery('english', 'x')), postgresql.aggregate_order_by(ar.id, ar.ip.desc()), ar.h['k'], ar.h.has_key('x'), ar.h.keys(), ar.h + {'a': 'b'}, func.to_tsvector('x').op('||')('y'), postgresql.to_tsquery('z'), ar.ip.op('<<')('10.0.0.0/8'))
    yield 'postgresql only', lambda: select(users).with_hint(users, 'ONLY', 'postgresql')
    yield 'array insert', lambda: insert(arrays).values(id=uuid.UUID(int=1), tags=['a', None], grid=[[1, 2], [3, 4]], doc={'a': [1]}, ip='10.0.0.1', span=postgresql.Range(1, 5), h={'a': None})


class Base(DeclarativeBase):
    type_annotation_map = {str: String(30), dict: JSON}


class Point:
    def __init__(self, x, y):
        self.x, self.y = x, y

    def __composite_values__(self):
        return self.x, self.y

    def __eq__(self, other):
        return isinstance(other, Point) and (self.x, self.y) == (other.x, other.y)


tagging = Table('tagging', Base.metadata, Column('post_id', ForeignKey('post.id'), primary_key=True), Column('tag_id', ForeignKey('tag.id'), primary_key=True))


class Author(Base):
    __tablename__ = 'author'
    id: Mapped[int] = mapped_column(primary_key=True)
    first: Mapped[str]
    last: Mapped[str | None]
    boss_id: Mapped[int | None] = mapped_column(ForeignKey('author.id'))
    x: Mapped[int] = mapped_column(default=0)
    y: Mapped[int] = mapped_column(default=0)
    at: Mapped[Point] = composite('x', 'y')
    secret: Mapped[str] = mapped_column(deferred=True)
    boss: Mapped['Author | None'] = relationship(remote_side='Author.id', back_populates='staff')
    staff: Mapped[list['Author']] = relationship(back_populates='boss')
    posts: Mapped[list['Post']] = relationship(back_populates='author', order_by='Post.title')
    long_posts: Mapped[list['Post']] = relationship(primaryjoin=lambda: and_(Author.id == foreign(Post.author_id), Post.words > 100), viewonly=True)
    titles = association_proxy('posts', 'title')
    upper = column_property(func.upper(text('first')))

    @hybrid_property
    def full(self):
        return self.first + ' ' + self.last

    @full.inplace.expression
    @classmethod
    def _full(cls):
        return func.concat(cls.first, ' ', cls.last)

    @full.inplace.update_expression
    @classmethod
    def _full_update(cls, value):
        return [(cls.first, value.split()[0]), (cls.last, value.split()[1])]


class Post(Base):
    __tablename__ = 'post'
    id: Mapped[int] = mapped_column(primary_key=True)
    title: Mapped[str]
    words: Mapped[int]
    kind: Mapped[str]
    author_id: Mapped[int] = mapped_column(ForeignKey('author.id'))
    author: Mapped[Author] = relationship(back_populates='posts')
    tags: Mapped[set['Tag']] = relationship(secondary=tagging, back_populates='posts')
    __mapper_args__ = {'polymorphic_on': 'kind', 'polymorphic_identity': 'post'}


class News(Post):
    source: Mapped[str] = mapped_column(nullable=True)
    __mapper_args__ = {'polymorphic_identity': 'news'}


class Review(Post):
    __tablename__ = 'review'
    id: Mapped[int] = mapped_column(ForeignKey('post.id'), primary_key=True)
    stars: Mapped[int]
    __mapper_args__ = {'polymorphic_identity': 'review'}


class Tag(Base):
    __tablename__ = 'tag'
    id: Mapped[int] = mapped_column(primary_key=True)
    word: Mapped[str] = mapped_column(unique=True)
    posts: Mapped[list[Post]] = relationship(secondary=tagging, back_populates='tags')


Post.reviews = column_property(select(func.count(Review.__table__.c.id)).where(Review.__table__.c.id == Post.__table__.c.id).correlate_except(Review.__table__).scalar_subquery())


def orm():
    A, P = Author, Post
    boss, other = aliased(A), aliased(A, name='other')
    yield 'entity', lambda: select(A)
    yield 'columns', lambda: select(A.id, A.first, P.title).join(A.posts)
    yield 'entities', lambda: select(A, P).join(P, A.id == P.author_id)
    yield 'join to', lambda: select(A.first).join(A.posts.of_type(aliased(P))).join(A.boss.of_type(boss), isouter=True).where(boss.first == 'x')
    yield 'join and', lambda: select(A).join(A.posts.and_(P.words > 5)).join(P.tags).where(Tag.word == 'x')
    yield 'options joined', lambda: select(A).options(joinedload(A.posts).joinedload(P.tags), joinedload(A.boss, innerjoin=True)).limit(5)
    yield 'options selectin', lambda: select(A).options(selectinload(A.posts).load_only(P.title), defer(A.last), undefer(A.secret), load_only(A.first), raiseload('*'))
    yield 'contains eager', lambda: select(A).join(A.posts).options(contains_eager(A.posts)).order_by(P.id)
    yield 'any has', lambda: select(A).where(A.posts.any(P.words > 5), ~A.posts.any(), P.author.has(first='x'), A.boss.has(), A.boss == None)  # noqa: E711
    yield 'contains', lambda: select(P).where(P.tags.contains(Tag(id=5)), P.author == A(id=7), P.author != A(id=8))
    yield 'proxy', lambda: select(A).where(A.titles.any('x') if False else A.titles.contains('x'), A.titles == 'y')
    yield 'composite', lambda: select(A.id, A.at).where(A.at == Point(1, 2), A.at != Point(3, 4))
    yield 'hybrid', lambda: select(A.full).where(A.full == 'a b').order_by(A.full.desc())
    yield 'criteria', lambda: select(A).join(A.posts).options(with_loader_criteria(P, P.words > 5), with_loader_criteria(Tag, lambda cls: cls.word == 'z'))
    yield 'inheritance', lambda: select(P)
    yield 'inheritance joined', lambda: select(Review).where(Review.stars > 3, Review.title == 'x')
    yield 'inheritance single', lambda: select(News.source, News.title)
    yield 'polymorphic', lambda: (lambda w: select(w).where(or_(w.Review.stars > 3, w.News.source == 'x')))(sa.orm.with_polymorphic(P, [Review, News], aliased=True))
    yield 'selectin polymorphic', lambda: select(P).options(sa.orm.selectin_polymorphic(P, [Review]))
    yield 'from statement', lambda: select(A).from_statement(text('SELECT * FROM author WHERE id = :id').bindparams(id=5))
    yield 'subquery entity', lambda: (lambda q: select(aliased(A, q)))(select(A).where(A.id > 5).subquery('q'))
    yield 'cte entity', lambda: (lambda c: select(aliased(A, c), other).join(other, other.boss_id == c.c.id))(select(A).cte('c'))
    yield 'bundle', lambda: select(sa.orm.Bundle('b', A.id, A.first), A.posts) if False else select(sa.orm.Bundle('b', A.id, A.first), P.id).join(P)
    yield 'with parent', lambda: select(P).where(sa.orm.with_parent(A(id=5), A.posts))
    yield 'view only', lambda: select(A).join(A.long_posts)
    yield 'union entities', lambda: select(A).from_statement(union(select(A).where(A.id == 1), select(A).where(A.id == 2)))
    yield 'insert', lambda: insert(A).values(first='x', at=Point(1, 2)).returning(A)
    yield 'update', lambda: update(A).where(A.first == 'x').values(last='y')
    yield 'update hybrid', lambda: update(A).values({A.full: 'new name'})
    yield 'update child', lambda: update(Review).where(Review.id == 5).values(stars=4)
    yield 'delete', lambda: delete(P).where(P.author_id == select(A.id).where(A.first == 'x').scalar_subquery())
    yield 'delete single', lambda: delete(News)
    yield 'remote', lambda: select(A).join(A.staff.of_type(other)).where(remote(other.first) == 'x')
    yield 'wrong attribute', lambda: select(A.nothing)
    yield 'wrong relationship', lambda: select(A).where(A.posts == 5)
    yield 'wrong in', lambda: select(A).where(A.posts.in_([5]))
    yield 'wrong join', lambda: select(A).join(Tag)
    yield 'wrong option', lambda: select(A).options(joinedload(P.tags))


def one(statement, name, dialect):
    """What a dialect makes of a statement."""
    compiled = statement.compile(dialect=dialect)
    out = [str(compiled).strip()]
    params = compiled.params if isinstance(compiled, sa.sql.compiler.SQLCompiler) else {}
    if params:
        out.append('params ' + show(params))
    if getattr(compiled, 'positiontup', None):
        out.append('order ' + show(compiled.positiontup))
    if getattr(compiled, '_result_columns', None):
        out.append('columns ' + ', '.join(re.sub(r'%\(\d+ ', '%(N ', f'{c.keyname}:{c.type!r}') for c in compiled._result_columns))
    return out


def whole(name, make):
    print(f'-- {name}')
    seen = {}
    try:
        statement = make()
    except Exception as e:
        print('  !', describe(e))
        return
    for title_, dialect in [('default', None), *DIALECTS]:
        for form in ('', ' literal', ' many'):
            try:
                if form == ' literal':
                    out = [str(statement.compile(dialect=dialect, compile_kwargs={'literal_binds': True})).strip()]
                elif form == ' many':
                    if dialect is None or not isinstance(statement, (sa.sql.dml.Insert, sa.sql.Select)):
                        continue
                    compiled = statement.compile(dialect=dialect, compile_kwargs={'render_postcompile': True}, for_executemany=isinstance(statement, sa.sql.dml.Insert))
                    values_ = compiled.construct_params({'ids': [7, 8, 9]} if 'ids' in compiled.binds else None)
                    out = [str(compiled).strip(), show({k: compiled._bind_processors[k](v) if k in compiled._bind_processors and not isinstance(v, (list, tuple)) else v for k, v in values_.items()})]
                else:
                    out = one(statement, name, dialect)
            except Exception as e:
                out = ['! ' + describe(e)]
            seen.setdefault(clean('\n'.join(out)), []).append(title_ + form)
    for out, names in seen.items():
        print('  [' + ', '.join(names) + ']')
        print('    ' + out.replace('\n', '\n    '))
    try:
        key = statement._generate_cache_key()
        again = make()._generate_cache_key()
        print('  key', 'none' if key is None else 'same' if key == again else 'different', key and len(key.bindparams), len(list(visitors.iterate(statement))))
    except Exception as e:
        print('  key !', describe(e))


title('Core')
for name, make in core():
    whole(name, make)
title('ORM')
for name, make in orm():
    whole(name, make)

title('DDL')
for t in [*meta.sorted_tables, *arrays.metadata.sorted_tables, *Base.metadata.sorted_tables]:
    for element in [CreateTable(t), CreateTable(t, if_not_exists=True), DropTable(t, if_exists=True), *(CreateIndex(i) for i in sorted(t.indexes, key=lambda i: i.name)), *(DropIndex(i) for i in sorted(t.indexes, key=lambda i: i.name))]:
        whole(f'{type(element).__name__} {t.name}', lambda: element)
    for constraint in sorted(t.constraints, key=lambda c: (type(c).__name__, str(c.name), [x.name for x in getattr(c, 'columns', [])])):
        if not isinstance(constraint, PrimaryKeyConstraint):
            whole(f'constraint {constraint.name}', lambda: AddConstraint(constraint))
            whole(f'constraint {constraint.name}', lambda: DropConstraint(constraint, cascade=True))
for element in (CreateSchema('some', if_not_exists=True), CreateSequence(Sequence('s', start=1, increment=2, minvalue=0, maxvalue=10, cycle=True, cache=5)), sa.schema.SetTableComment(orders), sa.schema.SetColumnComment(lines.c.Mixed), postgresql.CreateEnumType(postgresql.ENUM('a', "b'c", name='letters'))):
    whole(type(element).__name__, lambda: element)

title('types')
every = [sa.types, mysql, postgresql, oracle, mssql, sqlite]
seen = set()
for module in every:
    for name in sorted(n for n in dir(module) if isinstance(getattr(module, n), type) and issubclass(getattr(module, n), sa.types.TypeEngine)):
        kind = getattr(module, name)
        if kind in seen:
            continue
        seen.add(kind)
        for args in ((), (5,), (10, 2), ('a', 'b')):
            try:
                instance = kind(*args)
            except Exception as e:
                print(name, args, '!', type(e).__name__)
                continue
            out = [repr(instance)]
            for title_, dialect in DIALECTS:
                try:
                    out.append(instance.compile(dialect=dialect))
                except Exception as e:
                    out.append('! ' + type(e).__name__)
            print(name, args, clean(' | '.join(k for k, _ in itertools.groupby(out))))

title('processors')
instances = [
    (String(5), 'x'), (Integer(), 5), (Numeric(10, 2), decimal.Decimal('1.5')), (Numeric(10, 2), '1.555'), (Numeric(10, 2, asdecimal=False), decimal.Decimal('1.5')), (Float(), 1.5), (Float(asdecimal=True), 1.5), (Boolean(), True), (Boolean(), 5), (Boolean(), 'x'), (Date(), datetime.date(2026, 1, 2)), (Date(), 'x'),
    (DateTime(), datetime.datetime(2026, 1, 2, 3, 4, 5, 6)), (DateTime(), '2026-01-02 03:04:05'), (Time(), datetime.time(1, 2, 3)), (Interval(), datetime.timedelta(days=1)), (LargeBinary(), b'\x00'), (LargeBinary(), 'x'), (JSON(), {'a': [1, 'é']}), (JSON(), None), (JSON(none_as_null=True), None), (JSON(), JSON.NULL), (Uuid(), uuid.UUID(int=5)),
    (Uuid(as_uuid=False), str(uuid.UUID(int=5))), (Enum(Color), Color.RED), (Enum(Color), 'RED'), (Enum(Color), 'x'), (Enum('a', 'b'), 'c'), (Enum('a', 'b', validate_strings=True), 'c'), (Shout(), 'x'), (sa.PickleType(), {'a': 1}), (postgresql.INT4RANGE(), postgresql.Range(1, 5)), (postgresql.HSTORE(), {'a"b': None, 'c': 'd'}),
    (ARRAY(Integer), [1, 2]), (mysql.SET('a', 'b'), {'a', 'b'}), (mysql.BIT(5), 7), (mysql.YEAR(), 2026), (postgresql.BIT(3), '101'),
]
raw = [None, 5, 1.5, 'x', '1.5', '2026-01-02', '2026-01-02 03:04:05.000006', '03:04:05', b'\x00', '{"a": 1}', '"a"=>"1", "b"=>NULL', 'RED', 'a', decimal.Decimal('1.555'), '0' * 31 + '5']
for instance, value in instances:
    for title_, dialect in DIALECTS:
        try:
            implementation = instance.dialect_impl(dialect)
        except Exception as e:
            print(title_, repr(instance), '!', describe(e))
            continue
        out = []
        for make, items in ((lambda: implementation.bind_processor(dialect), [value, None]), (lambda: implementation.literal_processor(dialect), [value]),
                            (lambda: implementation.result_processor(dialect, 1700 if dialect.name == 'postgresql' else None), raw)):
            try:
                f = make()
            except Exception as e:
                out.append(f'! {type(e).__name__}: {clean(str(e))[:90]}')
                continue
            if f is None:
                out.append('-')
                continue
            for item in items:
                try:
                    out.append(show(f(item)))
                except Exception as e:
                    out.append(f'! {type(e).__name__}: {clean(str(e))[:90]}')
        print(title_, repr(instance), show(value), '->', ' '.join(out))

title('statements')
attempt('compare', lambda: (select(users).compare(select(users)), select(users).compare(select(orders)), (u.id == 5).compare(u.id == 5), select(u.id).where(u.id == 5)._generate_cache_key() == select(u.id).where(u.id == 6)._generate_cache_key()))
attempt('replace', lambda: str(visitors.replacement_traverse(select(u.id).where(u.id == 5), {}, lambda e, **kw: o.id if e is u.id else None)))
attempt('params', lambda: (select(u.id).where(u.id == bindparam('x')).params(x=7).compile().params, str(select(u.id).where(u.id == 5).with_only_columns(u.name, maintain_column_froms=True))))
attempt('froms', lambda: [str(f) for f in select(u.id, o.id).get_final_froms()])
attempt('repr', lambda: (users, u.id, u.id == 5, meta, u.id > u.age, func.now(), text('x'), String(5), Color.RED, select(u.id).selected_columns, users.primary_key, sorted(users.indexes, key=lambda i: i.name)))
attempt('sorted', lambda: [t.name for t in meta.sorted_tables])
attempt('copied', lambda: str(CreateTable(users.to_metadata(MetaData(), schema='other', name='copy'))))
