"""The classes Url and MultiHostUrl: attributes, methods, comparisons, hashes, copies, build, and the errors of wrong arguments."""

import copy
import operator
import pickle

from pydantic_core import MultiHostUrl, Url

URLS = """
http://example.com
http://example.com/
https://user:pass@example.com:8443/a/b?x=1&y=2#frag
http://user@example.com
http://:pw@example.com?q
http://xn--mnchen-3ya.de/x
http://münchen.de/ä?ö=ü#ß
http://a.xn--mnchen-3ya.xn--p1ai:81/?q#f
foo://xn--mnchen-3ya.de/x
http://u:p@xn--mnchen-3ya.de/x
http://[::1]:80/
http://127.1/x
mailto:a@b.c
file:///etc/x
file://host/etc
data:text/plain,hello world
redis://localhost
redis://localhost:6379/0
ws://x
wss://x:443/
ftp://x
x:
x:/
x://
x:///
http://x/?a=b&a=c&=d&e&f=%C3%BC+%2B%ff&&g==h&%zz=%4
http://x?
http://x#
http://x/?#
""".split('\n')[1:-1]
MULTI = """
http://example.com
postgres://a:b@h1:1,c:d@h2:2/db?x=1#f
postgres://h1,h2,h3
http://a.com,b.com:80/x
http://a.com:81,b.com
https://münchen.de,xn--mnchen-3ya.de:8/x
https://münchen.de,b
foo://münchen.de,xn--mnchen-3ya.de
foo://
foo:///x
foo:x
mongodb://[::1]:5,h
file://a,b/x
""".split('\n')[1:-1]


class SubUrl(Url):
    pass


class SubMulti(MultiHostUrl):
    def __init__(self, *args, **kwargs):
        self.extra = 'x'


class SubStr(str):
    pass


class Index:
    def __index__(self):
        return 81


def say(name, f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
    except Exception as e:
        notes = getattr(e, '__notes__', '')
        print(name, '!', type(e).__name__, e, notes)
    else:
        print(name, '->', repr(r))


def attributes(u):
    print(repr(u))
    for name in ('scheme', 'username', 'password', 'host', 'port', 'path', 'query', 'fragment'):
        if type(u) is Url or name not in ('username', 'password', 'host', 'port'):
            print('   ', name, repr(getattr(u, name)))
    for name in ('unicode_host', 'hosts', 'query_params', 'unicode_string', '__str__', '__repr__', '__hash__', '__bool__', '__getnewargs__'):
        if hasattr(u, name):
            print('   ', name, repr(getattr(u, name)()))
    for c in (copy.copy(u), copy.deepcopy(u), pickle.loads(pickle.dumps(u)), pickle.loads(pickle.dumps(u, 2))):
        print('   ', c is u, c == u, hash(c) == hash(u), str(c) == str(u), type(c) is type(u))


for x in URLS:
    attributes(Url(x))
    u = Url(x, preserve_empty_path=True)
    if str(u) != str(Url(x)):
        attributes(u)
for x in MULTI:
    attributes(MultiHostUrl(x))
    u = MultiHostUrl(x, preserve_empty_path=True)
    if str(u) != str(MultiHostUrl(x)):
        attributes(u)

print('# other inputs')
for x in (Url('http://a/b'), MultiHostUrl('http://a/b'), MultiHostUrl('foo://a,b/c'), b'http://a', bytearray(b'http://a'), SubStr('http://a')):
    say(f'Url({x!r})', Url, x)
    say(f'MultiHostUrl({x!r})', MultiHostUrl, x)
u = Url('http://a')
print(Url(u) is u, Url(url='http://b'), Url(url='http://b', preserve_empty_path=True))

print('# comparisons')
OPS = [operator.lt, operator.le, operator.eq, operator.ne, operator.gt, operator.ge]
for cls in (Url, MultiHostUrl):
    us = [cls('http://a'), cls('http://a', preserve_empty_path=True), cls('http://A/'), cls('http://b'), cls('http://xn--mnchen-3ya.de'), cls('http://münchen.de'), cls('foo:x')]
    for a in us:
        print([[op(a, b) for op in OPS] for b in us], [hash(a) == hash(b) for b in us])
    for other in ('http://a/', None, 1, MultiHostUrl('http://a') if cls is Url else Url('http://a')):
        for op in OPS:
            say(f'{cls.__name__} {op.__name__} {other!r}', op, us[0], other)
            say(f'{other!r} {op.__name__} {cls.__name__}', op, other, us[0])
        print(us[0].__eq__(other), us[0].__lt__(other))

print('# subclasses')
s = SubUrl('http://a')
s.note = 1
print(repr(s), type(s) is SubUrl, s.note, s == Url('http://a'), Url('http://a') == s, hash(s) == hash(Url('http://a')))
print(type(copy.copy(s)).__name__, type(copy.deepcopy(s)).__name__, copy.copy(s).__dict__, type(SubUrl.build(scheme='http', host='x')).__name__)
s = SubMulti('foo://a,b')
print(repr(s), s.extra, type(SubMulti.build(scheme='http', host='x')).__name__, type(copy.deepcopy(s)).__name__)

print('# classes')
for cls in (Url, MultiHostUrl):
    print(cls, cls.__name__, cls.__qualname__, cls.__module__, cls.__mro__, cls.__basicsize__, cls.__itemsize__, repr(cls.__doc__), cls.__text_signature__)
    print(sorted(vars(cls)))
    for name in ('__new__', '__str__', '__deepcopy__', '__getnewargs__', '__bool__', 'unicode_host', 'hosts', 'unicode_string', 'query_params', 'build', 'scheme'):
        if name in vars(cls):
            d = vars(cls)[name]
            print('   ', name, type(d).__name__, getattr(d, '__text_signature__', '?'), repr(d.__doc__) if name not in ('__str__', '__bool__') else '')
    u = cls('http://a')
    say('set attribute', setattr, u, 'scheme', 'x')
    say('set new attribute', setattr, u, 'other', 'x')
    say('delete attribute', delattr, u, 'scheme')
    say('missing attribute', getattr, u, 'other')
    say('weak reference', __import__('weakref').ref, u)
    say('dict', getattr, u, '__dict__')

print('# wrong arguments')
for cls in (Url, MultiHostUrl):
    n = cls.__name__
    u = cls('http://a')
    say(f'{n}()', cls)
    say(f'{n}(2 arguments)', cls, 'http://a', True)
    say(f'{n}(keyword)', cls, 'http://a', x=1)
    say(f'{n}(twice)', cls, 'http://a', url='http://a')
    say(f'{n}(preserve_empty_path=1)', cls, 'http://a', preserve_empty_path=1)
    say(f'{n}(preserve_empty_path=None)', cls, 'http://a', preserve_empty_path=None)
    say('unicode_string(1)', u.unicode_string, 1)
    say('query_params(1)', u.query_params, 1)
    say('__deepcopy__()', u.__deepcopy__)
    say('__deepcopy__({})', u.__deepcopy__, {})
    say('__deepcopy__(None)', u.__deepcopy__, None)
    say('__deepcopy__(1)', u.__deepcopy__, 1)
    say('__deepcopy__(_memo={})', u.__deepcopy__, _memo={})
    say('__deepcopy__({}, {})', u.__deepcopy__, {}, {})
    say('method of another object', cls.unicode_string, 1)
    say('attribute of another object', cls.scheme.__get__, 1)

print('# build')
CASES = [
    {'scheme': 'http', 'host': 'h'},
    {'scheme': 'http', 'host': 'h', 'port': 5, 'path': 'x/y', 'query': 'q=1', 'fragment': 'f'},
    {'scheme': 'http', 'host': 'h', 'username': 'u', 'password': 'p'},
    {'scheme': 'http', 'host': 'h', 'username': 'u@/', 'password': 'p:%'},
    {'scheme': 'http', 'host': 'h', 'username': 'u'},
    {'scheme': 'http', 'host': 'h', 'password': 'p'},
    {'scheme': 'http', 'host': 'h', 'username': '', 'password': ''},
    {'scheme': 'http', 'host': 'münchen.de', 'path': 'a b'},
    {'scheme': 'foo', 'host': 'h', 'path': '/x', 'query': '', 'fragment': ''},
    {'scheme': 'foo', 'host': ''},
    {'scheme': 'http', 'host': 'h', 'port': None, 'path': None, 'query': None, 'fragment': None, 'username': None, 'password': None},
    {'scheme': 'http', 'host': 'h', 'port': Index()},
    {'scheme': 'http', 'host': 'h', 'port': True},
    {'scheme': 'http', 'host': 'h', 'port': 65536},
    {'scheme': 'http', 'host': 'h', 'port': -1},
    {'scheme': 'http', 'host': 'h', 'port': 1 << 70},
    {'scheme': 'http', 'host': 'h', 'port': '80'},
    {'scheme': 'http', 'host': 'h', 'port': 1.0},
    {'scheme': 'http', 'host': 'h', 'username': 1},
    {'scheme': 'http', 'host': 'h', 'password': b'x'},
    {'scheme': 'http', 'host': 'h', 'path': 1},
    {'scheme': 'http', 'host': 'h', 'query': 1},
    {'scheme': 'http', 'host': 'h', 'fragment': 1},
    {'scheme': 1, 'host': 'h'},
    {'scheme': None, 'host': 'h'},
    {'scheme': 'http', 'host': 1},
    {'scheme': 'http', 'host': 'a\udc80'},
    {'scheme': 'http'},
    {'host': 'h'},
    {},
    {'scheme': 'http', 'host': 'h', 'other': 1},
]
for kw in CASES:
    say(f'Url.build({ {k: v if not isinstance(v, Index) else "Index" for k, v in kw.items()} })', Url.build, **kw)
    say('    MultiHostUrl.build', MultiHostUrl.build, **kw)
say('Url.build(positional)', Url.build, 'http', 'h')
say('MultiHostUrl.build(positional)', MultiHostUrl.build, 'http', 'h')
A, B = {'host': 'a', 'port': 1}, {'host': 'b', 'username': 'u', 'password': 'p'}
for kw in (
    {'hosts': [A, B]},
    {'hosts': [A, B], 'path': 'db', 'query': 'q', 'fragment': 'f'},
    {'hosts': (A, B)},
    {'hosts': []},
    {'hosts': [{'host': 'a', 'password': 'p'}, {'host': 'b', 'username': 'u'}, {'host': 'c', 'port': None, 'other': 1}]},
    {'hosts': [{}]},
    {'hosts': [{'username': 'u'}]},
    {'hosts': [A, {'host': None}]},
    {'hosts': [A], 'host': 'h'},
    {'hosts': [A], 'username': 'h'},
    {'hosts': [A], 'password': 'h'},
    {'hosts': [A], 'port': 1},
    {'hosts': None, 'host': 'h'},
    {'username': 'u'},
    {},
    {'hosts': 'ab'},
    {'hosts': 1},
    {'hosts': {}},
    {'hosts': {1}},
    {'hosts': iter([A])},
    {'hosts': [1]},
    {'hosts': [{'host': 1}]},
    {'hosts': [{'port': 'x'}]},
    {'hosts': [{'port': 65536}]},
    {'hosts': [{'username': 1}]},
):
    say(f'MultiHostUrl.build({ {k: v if k != "hosts" or not hasattr(v, "__next__") else "iterator" for k, v in kw.items()} })', MultiHostUrl.build, scheme='foo', **kw)
