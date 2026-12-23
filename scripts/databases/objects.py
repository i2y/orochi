"""SQLObject on a file of SQLite, or on the real server of --mysql or --postgresql: classes, joins, queries, transactions, inheritance and validation, with the statements that it sends."""
import atexit
import datetime
import decimal
import logging
import os
import pickle
import re
import sys
import urllib.parse
import uuid

import sqlobject
from sqlobject import (
    AND, IN, LIKE, NOT, OR, BLOBCol, BoolCol, DateCol, DateTimeCol, DecimalCol, EnumCol, FloatCol, ForeignKey, IntCol, JSONCol, MultipleJoin, PickleCol, RelatedJoin, SingleJoin, SQLMultipleJoin, SQLObject, SQLObjectNotFound,
    SQLRelatedJoin, StringCol, UnicodeCol, UuidCol, connectionForURI, sqlhub,
)
from sqlobject.inheritance import InheritableSQLObject
from sqlobject.sqlbuilder import EXISTS, INNERJOINOn, LEFTJOINOn, Alias, Delete, Insert, Outer, Select, Update, func

import common
from common import attempt, show, title

# The statements go to the output as they are sent.
log = logging.getLogger('statements')
log.setLevel(logging.DEBUG)
handler = logging.StreamHandler(sys.stdout)
handler.setFormatter(logging.Formatter('      sql %(message)s'))
log.addHandler(handler)
kind = next((k for k in ('mysql', 'postgresql') if common.real(k)), None)


def uri(place, name):
    options = {'mysql': 'driver=pymysql&charset=utf8', 'postgresql': 'driver=pg8000'}[kind]
    scheme = {'mysql': 'mysql', 'postgresql': 'postgres'}[kind]
    return f"{scheme}://{urllib.parse.quote(place.user, safe='')}:{urllib.parse.quote(place.password, safe='')}@{place.host}:{place.port}/{name}?{options}"


def once(statement):
    """One statement outside of a transaction."""
    if kind == 'mysql':
        import pymysql
        c = pymysql.connect(host=server.host, port=server.port, user=server.user, password=server.password, ssl={'verify_mode': 'none'})
        c.cursor().execute(statement)
    else:
        import pg8000.native
        c = pg8000.native.Connection(server.user, host=server.host, port=server.port, password=server.password, database=server.database or 'postgres')
        c.run(statement)
    c.close()


if kind:
    server = common.real(kind)
    attempt = common.tried
    place = common.database(server, once)
    name = place.__enter__().database
    atexit.register(place.__exit__, None, None, None)
    connection = connectionForURI(uri(server, name) + '&debug=1&logger=statements&loglevel=debug')
else:
    connection = connectionForURI(f"sqlite://{os.path.abspath('objects.db')}?debug=1&logger=statements&loglevel=debug")
sqlhub.processConnection = connection


class Person(SQLObject):
    first = StringCol(length=50)
    middle = StringCol(length=1, default=None)
    last = UnicodeCol(length=50, default='')
    age = IntCol(default=None)
    addresses = MultipleJoin('Address', joinColumn='person_id')
    some = SQLMultipleJoin('Address', joinColumn='person_id')
    roles = RelatedJoin('Role')
    queried = SQLRelatedJoin('Role')
    profile = SingleJoin('Profile')

    def _get_full(self):
        return f'{self.first} {self.last}'

    def _set_shout(self, text):
        self.first = text.upper()


class Address(SQLObject):
    street = StringCol()
    city = StringCol(notNone=True)
    person = ForeignKey('Person', cascade=True, default=None)

    class sqlmeta:
        defaultOrder = 'city'


class Role(SQLObject):
    name = StringCol(alternateID=True, length=20)
    persons = RelatedJoin('Person')


class Profile(SQLObject):
    text = StringCol(default='x')
    person = ForeignKey('Person')


class Everything(SQLObject):
    b = BoolCol(default=None)
    i = IntCol(default=None)
    f = FloatCol(default=None)
    d = DecimalCol(size=10, precision=2, default=None)
    day = DateCol(default=None)
    at = DateTimeCol(default=None)
    e = EnumCol(enumValues=['red', 'blue', None], default=None)
    raw = BLOBCol(default=None)
    p = PickleCol(default=None)
    j = JSONCol(default=None)
    u = UuidCol(default=None)
    s = UnicodeCol(default=None)


class Animal(InheritableSQLObject):
    name = StringCol()


class Dog(Animal):
    breed = StringCol(default='mixed')


title('tables')
for c in (Person, Address, Role, Profile, Everything, Animal, Dog):
    c.createTable(ifNotExists=True)
    print(' ', c.sqlmeta.table, c.sqlmeta.idName, list(c.sqlmeta.columns), [repr(x) for x in c.sqlmeta.columnList][:2], c.tableExists())
    attempt('sql', c.createTableSQL)
attempt('again', Person.createTable)

title('objects')
p = attempt('new', Person, first='John', last='Döe', age=5)
print(' ', p.id, p.full, p.middle, p == Person.get(1), p is Person.get(1), hash(p) == hash(Person.get(1)))
p.age = 6
p.set(first='Johnny', middle='Q')
p.shout = 'jane'
print(' ', p, p.sqlmeta.asDict())
attempt('missing', Person, last='x')
attempt('unknown', Person, first='x', nothing=5)
attempt('type', Person, first='x', age='five')
attempt('type', setattr, p, 'age', 'five')
attempt('not found', Person.get, 99)
attempt('null', Address, street='x', city=None)
q = Person(first='Bob', last="O'Neil", age=40)
homes = []
for street, city, who in (('Main 1', 'Berlin', p), ('Main 2', 'Aachen', p), ('Other', 'Chemnitz', q), ('None', 'Dresden', None)):
    homes.append(Address(street=street, city=city, person=who).id)  # a server counts the row that failed too
print(' ', p.addresses, p.some.count(), [a.city for a in p.some.orderBy('-street')], Address.get(homes[0]).person is p, Address.get(homes[3]).person, Address.get(homes[0]).personID)
roles = [Role(name=n) for n in ('admin', 'guest')]
p.addRole(roles[0])
p.addRole(roles[1])
q.addRole(roles[1])
p.removeRole(roles[0])
print(' ', p.roles, roles[1].persons, list(p.queried), Role.byName('admin'), p.profile)
Profile(person=p)
print(' ', p.profile)
attempt('twice', Role, name='admin')
attempt('no such', Role.byName, 'nobody')
attempt('pickle', pickle.dumps, p)

title('types')
values = {'b': True, 'i': 2**40, 'f': 0.1, 'd': decimal.Decimal('12.50'), 'day': datetime.date(2026, 1, 2), 'at': datetime.datetime(2026, 1, 2, 3, 4, 5, 6), 'e': 'red', 'raw': bytes(range(256)), 'p': {'a': [1, (2, 'é')]}, 'j': {'a': [1, None, 'é']},
          'u': uuid.UUID(int=5), 's': "it's \\ \"é\" 😀\n"}
if kind:
    values['i'] = 2**30  # the column of a server has 32 bits
if kind == 'mysql':
    values['raw'] = bytes(range(250))
    values['s'] = "it's \\ \"é\" 日本\n"  # charset=utf8 has three bytes for a character
e = Everything(**{k: v for k, v in values.items() if k != 'p'})
e.expire()
for k in values:
    print('   ', k, show(getattr(e, k)))
e.p = values['p']
e.expire()
print(' ', e.p == values['p'])
for k, wrong in (('b', 'x'), ('i', 'x'), ('i', 1.5), ('f', 'x'), ('d', 'x'), ('d', 1.5), ('day', 'x'), ('at', 'x'), ('at', '2026-01-02 03:04:05'), ('e', 'green'), ('raw', 5), ('u', 'x'), ('u', str(uuid.UUID(int=7))), ('s', b'bytes'), ('s', 5), ('j', object), ('b', None), ('i', True)):
    attempt(f'{k} = {show(wrong)}', setattr, e, k, wrong)
    attempt('  it is', getattr, e, k)

title('queries')
for i in range(8):
    Person(first=f'P{i}', last='x' * (i % 3), age=i * 10)
P, A = Person.q, Address.q
queries = [
    Person.select(P.age > 20), Person.select(AND(P.age > 20, OR(P.first == 'P5', P.last == ''))), Person.select(NOT(P.age == None)), Person.select(IN(P.first, ['P1', 'P2'])), Person.select(LIKE(P.first, 'P%')).reversed(), Person.select(P.first.startswith('J')),  # noqa: E711
    Person.select(P.last.contains("'")), Person.select(P.first.endswith('b')), Person.select("person.first = 'Bob'"), Person.select(orderBy=['-age', 'id'])[2:5], Person.select(orderBy=P.last)[:2], Person.select(AND(A.personID == P.id, A.city == 'Berlin'), distinct=True), Person.select(P.age + 5 > 70), Person.select((P.age * 2) == 40),
    Person.selectBy(first='P1', age=10), Person.select(EXISTS(Select(A.id, where=(Outer(Person).q.id == A.personID)))), Person.select(join=LEFTJOINOn(Person, Address, P.id == A.personID)).distinct(), Person.select(P.age == 10).filter(P.first == 'P1'), Person.select(join=INNERJOINOn(None, Address, AND(P.id == A.personID, A.city > 'B'))),
    Person.select(P.first == "x' OR 1=1 --"), Person.select(P.age.between(1, 5) if hasattr(P.age, 'between') else P.age > 5),
]
for query in queries:
    attempt('query', str, query)
    attempt('  rows', lambda: [(x.id, x.first) for x in query])
    attempt('  count', query.count)
s = Person.select()
attempt('numbers', lambda: (s.sum('age'), s.min(P.age), s.max(P.age), s.avg(P.age), s.accumulateOne('COUNT', 'DISTINCT last'), s.accumulateMany(('SUM', 'age'), ('MIN', P.age))))
attempt('one', lambda: Person.selectBy(first='P1').getOne())
attempt('one', lambda: Person.select().getOne())
attempt('one', lambda: Person.selectBy(first='nobody').getOne(None))
attempt('one', lambda: Person.selectBy(first='nobody').getOne())
B = Alias(Person, 'other')
for expression in (Select([P.first, func.COUNT(A.id)], where=P.id == A.personID, groupBy=P.first, having=func.COUNT(A.id) > 1), Select(func.MAX(P.age)), Insert('person', values={'first': "it's", 'age': 1}), Update('person', values={'age': 3}, where=P.first == "it's"), Delete('person', where=P.first == "it's"),
                   Select([P.first, B.q.first], where=AND(P.age < B.q.age, P.first == 'P1'), orderBy=B.q.first)):
    text = attempt('built', connection.sqlrepr, expression)
    if text is not None:
        attempt('  gives', connection.queryAll if text.startswith('SELECT') else connection.query, text)

title('deleting')
attempt('cascade', q.destroySelf)
print(' ', [a.city for a in Address.select()], Person.select().count())
attempt('delete', Person.delete, p.id)
attempt('gone', Person.get, p.id)
attempt('many', Person.deleteMany, P.age > 40)
attempt('by', Person.deleteBy, first='P1')
print(' ', Person.select().count())

title('transactions')
t = connection.transaction()
one = Person(first='inside', connection=t)
print(' ', Person.selectBy(first='inside', connection=t).count())
t.rollback()
attempt('closed', lambda: Person(first='again', connection=t))
t.begin()
two = Person(first='kept', connection=t)
t.commit(close=True)
print(' ', [x.first for x in Person.select(orderBy='first')])


def fails():
    Person(first='never')
    raise KeyError('stop')


attempt('doInTransaction', sqlhub.doInTransaction, fails)
attempt('doInTransaction', sqlhub.doInTransaction, lambda: Person(first='done').first)
print(' ', [x.first for x in Person.select(orderBy='first')])

title('inheritance')
rex = Dog(name='Rex')
cat = Animal(name='Tom')
print(' ', list(Animal.select(orderBy='name')), rex.name, rex.breed, Animal.get(rex.id), list(Dog.select(Dog.q.name == 'Rex')), list(Dog.select(Dog.q.breed == 'mixed')))
rex.set(name='Max', breed='pug')
print(' ', Animal.get(rex.id).name)
rex.destroySelf()
print(' ', list(Animal.select()))

title('schema')
for c in (Person, Everything):
    print(' ', [re.sub(r' [0-9a-f]{6,} ', ' ', repr(x)) for x in connection.columnsFromSchema(c.sqlmeta.table, c)])


class Found(SQLObject):
    class sqlmeta:
        table = 'person'
        fromDatabase = True


print(' ', sorted(Found.sqlmeta.columns), Found.select().count())
Person.sqlmeta.addColumn(IntCol('extra', default=1), changeSchema=True)
print(' ', [x.extra for x in Person.select()[:2]], Person(first='with', extra=7).extra)
attempt('drop', Person.dropTable)
print(' ', Person.tableExists())
attempt('no table', connection.queryAll, 'SELECT * FROM person')
print(sqlobject.__name__, SQLObjectNotFound.__mro__[1].__name__)
connection.close()
