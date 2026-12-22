import copy
import pickle

from oraclelib import *
from pydantic_core import MultiHostUrl, Url


def parts(u):
    if isinstance(u, Url):
        return f'{str(u)!r} scheme={u.scheme!r} user={u.username!r} pw={u.password!r} host={u.host!r} unicode_host={u.unicode_host()!r} port={u.port!r} path={u.path!r} query={u.query!r} params={u.query_params()!r} fragment={u.fragment!r} unicode={u.unicode_string()!r}'
    return f'{str(u)!r} scheme={u.scheme!r} hosts={u.hosts()!r} path={u.path!r} query={u.query!r} params={u.query_params()!r} fragment={u.fragment!r} unicode={u.unicode_string()!r}'


def urls(name, schema, xs, config=None):
    title(name)
    v = make(SchemaValidator, schema, config)
    if v:
        for x in xs:
            print(f'  {show(x)} -> {outcome(lambda: Text(parts(v.validate_python(x))))}')


class Text(str):
    def __repr__(self):
        return str(self)


class S(str):
    pass


simple = ['http://example.com', 'http://example.com/', 'HTTP://EXAMPLE.com:80/a/../b/./c?x=1&y=%20z+w#frag', 'https://user:pa%20ss@example.com:8443/p', 'http://user@example.com', 'http://:pw@example.com', 'http://example.com:443', 'https://example.com:443', 'http://exa mple.com', 'http://example.com:99999', 'http://example.com:x', 'http://', 'http:///x', 'http:/example.com', 'http:example.com', 'http:\\\\example.com\\x', 'example.com', '//example.com', '/x', '', ' ', ' http://example.com ', 'http://exam\tple.com/\na', 'foo:bar', 'mailto:a@b.c', 'file:///etc/x', 'file:x', 'data:text/plain,hello world', 'http://[::1]:80/', 'http://[::1', 'http://[1:2:3:4:5:6:7:8]', 'http://127.1/', 'http://0x7f.0.0.1', 'http://256.1.1.1', 'http://1.2.3.4.5', 'http://münchen.de/ä?ö#ü', 'http://xn--mnchen-3ya.de', 'http://☃.net', 'http://例え.テスト/パス', 'http://a_b.com', 'http://a%41.com', 'http://%zz.com', 'http://example.com./', 'http://EXAMPLE.COM/%7Efoo/%e4', 'postgres://user:pw@localhost:5432/db', 'redis://localhost', 'ws://x', 'foo://bar', 'foo://BAR/%41', 'foo:///x', 'http://a..b', 'http://a@b@c', "http://x/?q='\"<>`", 'http://x/{}|^`', 'http://x?', 'http://x#', 'http://x/?#', 'http://x/a?b=c&b=d&=e&f&g=%ff', 'x' * 3 + '://' + 'y' * 300]
urls('url', cs.url_schema(), simple + [b'http://example.com', Url('http://x/y'), S('http://x'), 1, None])
urls('strict', cs.url_schema(strict=True), simple[:20] + [b'http://example.com', Url('http://x/y')])
urls('allowed_schemes', cs.url_schema(allowed_schemes=['http', 'https']), ['http://x', 'ftp://x', 'HTTPS://x', Url('foo://x')])
urls('one allowed scheme', cs.url_schema(allowed_schemes=['http']), ['ftp://x'])
urls('three allowed schemes', cs.url_schema(allowed_schemes=['a', 'b', 'c']), ['ftp://x'])
urls('max_length=20', cs.url_schema(max_length=20), ['http://example.com/x', 'http://example.com/xy', 'http://é.com/xxxxxxx', Url('http://example.com/xyz')])
urls('host_required', cs.url_schema(host_required=True), ['foo:bar', 'file:///x', 'http://x', 'foo:///x'])
urls('defaults', cs.url_schema(default_host='localhost', default_port=1234, default_path='/db'), ['foo://', 'foo:///x', 'foo://h', 'foo://h:5', 'http://h', 'foo:x'])
urls('preserve_empty_path', cs.url_schema(preserve_empty_path=True), ['http://x', 'http://x/', 'http://x?q', 'http://x#f'])
urls('url_preserve_empty_path in the config', cs.url_schema(), ['http://x', 'http://x/'], {'url_preserve_empty_path': True})
check('json and strings', cs.url_schema(), [], ['"http://x"', '"x"', '1', 'null'], ['http://x', 'x'])

multi = ['http://example.com', 'postgres://a:b@h1:1,c:d@h2:2/db?x=1#f', 'postgres://h1,h2,h3', 'postgres://h1:1,h2/x', 'postgres://,h2', 'postgres://h1,', 'postgres://a@h1,h2:x', 'http://a.com,b.com:80/x', 'foo://', 'foo:///x', 'foo:x', '', 'x', 'postgres://a:b,c@h', 'postgres://ä:ö@h1,ü.de/x', 'mongodb://[::1]:5,h', 'postgres://a%2Cb@h1,h2']
urls('multi-host-url', cs.multi_host_url_schema(), multi + [Url('http://x'), MultiHostUrl('foo://a,b'), 1, b'foo://a,b'])
urls('multi, strict', cs.multi_host_url_schema(strict=True), multi[:6])
urls('multi, defaults', cs.multi_host_url_schema(default_host='localhost', default_port=5432, default_path='/db'), ['foo://', 'foo://a,b:1', 'foo://a:1/x'])
urls('multi, allowed_schemes and host_required', cs.multi_host_url_schema(allowed_schemes=['foo'], host_required=True), ['foo://a,b', 'bar://a', 'foo:///x'])
urls('multi, max_length', cs.multi_host_url_schema(max_length=10), ['foo://a,b', 'foo://aa,bb'])

title('the classes')
a, b = Url('http://a.com/x?q=1'), Url('http://b.com')
print(repr(a), str(a), a == Url('HTTP://A.com/x?q=1'), a == 'http://a.com/x?q=1', a < b, a <= b, a > b, a >= b, a != b, hash(a) == hash(Url('http://a.com/x?q=1')), bool(a))
print(copy.copy(a) == a, copy.deepcopy(a) == a, pickle.loads(pickle.dumps(a)) == a, repr(pickle.loads(pickle.dumps(a))))
m, n = MultiHostUrl('foo://a,b:1/x'), MultiHostUrl('foo://c')
print(repr(m), str(m), m == MultiHostUrl('foo://a,b:1/x'), m < n, hash(m) == hash(MultiHostUrl('foo://a,b:1/x')), copy.copy(m) == m, copy.deepcopy(m) == m, pickle.loads(pickle.dumps(m)) == m, bool(m))
say('order with str', lambda: a < 'x')
for cls in Url, MultiHostUrl:
    say(f'{cls.__name__}(x)', cls, 'x')
    say(f'{cls.__name__}(1)', cls, 1)
    say(f'{cls.__name__}()', cls)
title('build')
for k in {'host': 'h'}, {'host': 'h', 'port': 5, 'path': 'x/y', 'query': 'q=1', 'fragment': 'f'}, {'host': 'h', 'username': 'u@', 'password': 'p:/ä'}, {'host': 'ü.de', 'path': 'a b'}, {'host': 'h', 'path': '/x'}, {'host': 'h h'}, {'host': ''}, {'host': 'h', 'port': 70000}:
    say(f'  {k}', lambda: str(Url.build(scheme='http', **k)))
    say(f'  multi {k}', lambda: str(MultiHostUrl.build(scheme='http', **k)))
hosts = [{'host': 'a', 'port': 1}, {'host': 'b', 'username': 'u', 'password': 'p'}]
say('  hosts', lambda: str(MultiHostUrl.build(scheme='foo', hosts=hosts, path='db')))
say('  hosts and host', lambda: str(MultiHostUrl.build(scheme='foo', hosts=hosts, host='c')))
say('  neither', lambda: str(MultiHostUrl.build(scheme='foo')))
say('  no host in hosts', lambda: str(MultiHostUrl.build(scheme='foo', hosts=[{'port': 1}])))
say('  empty', lambda: str(MultiHostUrl.build(scheme='foo', hosts=[])))
schemas('wrong schemas', {'type': 'url', 'max_length': 'x'}, {'type': 'url', 'allowed_schemes': 'x'}, {'type': 'url', 'allowed_schemes': [1]}, {'type': 'url', 'default_port': 70000}, {'type': 'url', 'default_port': -1}, {'type': 'url', 'default_host': 1}, {'type': 'multi-host-url', 'max_length': 'x'})
