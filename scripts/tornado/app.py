"""A Tornado application over Tornado's own server, asked by Tornado's own client; what the client gets is printed.

    PYTHONPATH=DIR python scripts/tornado/app.py          DIR has tornado; the output must be the same on orochi and CPython
"""
import asyncio
import concurrent.futures
import datetime
import json
import logging
import os
import re
import sys
import tempfile
import threading
import time

import tornado
from tornado import gen, httpclient, httputil, iostream, locale, locks, queues, simple_httpclient, tcpserver, template, web, websocket, wsgi
from tornado.httpserver import HTTPServer
from tornado.ioloop import IOLoop, PeriodicCallback
from tornado.options import define, options
from tornado.testing import bind_unused_port
from tornado.wsgi import WSGIContainer



class Format(logging.Formatter):
    def format(self, record):
        return f'LOG {record.name} {record.levelname} ' + re.sub(r'[\d.]+ms', 'ms', record.getMessage().split('\n')[0]) + (f' {record.exc_info[1]!r}' if record.exc_info else '')

handler = logging.StreamHandler(sys.stdout)
handler.setFormatter(Format())
logging.basicConfig(level=logging.WARNING, handlers=[handler])
define('greeting', 'Hallo', help='what to say')
TEMPLATES = {
    'base.html': '<title>{% block title %}Base{% end %}</title>\n{% block body %}{% end %}{% module Entry("m", n=2) %}\n',
    'page.html': '''{% extends "base.html" %}{% block title %}{{ title }}{% end %}
{% block body %}{% from datetime import date %}{% import math %}{% set total = 0 %}{% for i, x in enumerate(items) %}{% if x == "skip" %}{% continue %}{% elif i > 4 %}{% break %}{% end %}{% set total += i %}<li>{{ x }}{% raw x %}</li>{% end %}
{% try %}{{ 1 // 0 }}{% except ZeroDivisionError as e %}{{ e }}{% finally %} finally{% end %} {{ total }} {{ math.floor(2.5) }} {{ date(2026, 1, 2) }} {% apply str.upper %}é{{ title }}{% end %} {{ reverse_url("item", "a b") }}
{% while total > 8 %}{% set total -= 1 %}.{% end %}{# not shown #}{{! x }} {% module xsrf_form_html() %}{% end %}''',
}
TEMPLATES['page.html'] = TEMPLATES['page.html'].replace('{% module xsrf_form_html() %}', '{% raw xsrf_form_html() %}')


class Entry(web.UIModule):
    def render(self, text, n):
        return self.render_string('entry.html', text=text * n)

    def embedded_css(self):
        return '.e{}'
TEMPLATES['entry.html'] = '<div class="e">{{ text }}</div>'


class Base(web.RequestHandler):
    def set_default_headers(self):
        self.set_header('Server', 'here')

    def get_current_user(self):
        return self.get_signed_cookie('user')

    def write_error(self, status, **kw):
        exc = kw['exc_info'][1] if 'exc_info' in kw else None
        self.finish(f'{status} {type(exc).__name__} {self._reason}')


class Page(Base):
    def get(self):
        self.render('page.html', title='T<1>', items=['a&b', 'skip', 'c', '<i>', 'e', 'f'])


class Item(Base):
    def prepare(self):
        self.t = self.request.method

    @web.authenticated
    def get(self, name):
        self.write({'name': name, 'user': self.current_user.decode(), 'args': {k: self.get_query_arguments(k) for k in self.request.query_arguments}})

    def post(self, name):
        files = [(k, f.filename, f.content_type, len(f.body)) for k, fs in self.request.files.items() for f in fs]
        self.write({'name': name, 'a': self.get_body_arguments('a'), 'last': self.get_argument('a', 'none'), 'files': files})

    def put(self, name):
        self.set_status(201, 'Made')
        self.write(json.loads(self.request.body))

    def delete(self, name):
        raise web.HTTPError(409, 'not %s', name, reason='Busy')


class Login(Base):
    def get(self):
        self.set_signed_cookie('user', 'ann')
        self.set_cookie('plain', 'ü'.encode().decode('latin-1').encode('latin-1').hex(), max_age=5, httponly=True)
        self.redirect(self.get_argument('next', '/page'))


class Slow(Base):
    async def get(self):
        loop = IOLoop.current()
        event, q, sem = locks.Event(), queues.PriorityQueue(maxsize=3), locks.BoundedSemaphore(2)
        loop.call_later(0.01, event.set)
        await event.wait()
        for n in [3, 1, 2]:
            await q.put((n, 'x' * n))
        a = await gen.multi({'thread': loop.run_in_executor(None, threading.current_thread), 'old': self.old(), 'sleep': gen.sleep(0.001)})
        async with sem:
            got = [q.get_nowait()[1] for _ in range(3)]
        try:
            await gen.with_timeout(datetime.timedelta(milliseconds=5), asyncio.Future())
        except gen.TimeoutError as e:
            got.append(str(e))
        self.write({'got': got, 'old': a['old'], 'other': a['thread'] is not threading.current_thread()})

    @gen.coroutine
    def old(self):
        r = yield [gen.sleep(0), gen.moment]
        raise gen.Return([x is None for x in r])


class Stream(Base):
    async def get(self):
        for i in range(3):
            self.write(f'{i},' * 1000)
            await self.flush()
        self.finish('end')


@web.stream_request_body
class Upload(Base):
    def prepare(self):
        self.request.connection.set_max_body_size(3_000_000)
        self.n, self.parts = 0, 0

    async def data_received(self, chunk):
        self.n += len(chunk)
        self.parts += 1
        await asyncio.sleep(0)

    def post(self):
        self.write(f'{self.n} {self.parts > 1}')


class Fail(Base):
    def get(self):
        raise ValueError('it fails')


class Socket(websocket.WebSocketHandler):
    def select_subprotocol(self, names):
        return names[-1] if names else None

    def get_compression_options(self):
        return {}

    def open(self, *a):
        self.set_nodelay(True)
        self.write_message({'open': self.request.path, 'sub': self.selected_subprotocol})

    async def on_message(self, m):
        if m == 'close':
            self.close(4001, 'bye')
        else:
            await self.write_message(m[::-1], binary=isinstance(m, bytes))

    def on_close(self):
        print('server saw the close', self.close_code, self.close_reason)


def plain(environ, start_response):
    body = environ['wsgi.input'].read()
    write = start_response('200 OK' if environ['PATH_INFO'] != '/w/é'.encode().decode('latin-1') else '418 Pot', [('Content-Type', 'text/plain'), ('X-Q', environ['QUERY_STRING'])])
    return [f"{environ['REQUEST_METHOD']} {environ['SCRIPT_NAME']!r} {len(body)} ".encode(), environ['PATH_INFO'].encode('latin-1')]


class Counter(tcpserver.TCPServer):
    async def handle_stream(self, stream, address):
        try:
            while True:
                line = await stream.read_until_regex(rb'\r?\n', max_bytes=100)
                n = int(line)
                await stream.write(b'%d\n' % sum(await stream.read_bytes(n)))
        except (iostream.StreamClosedError, ValueError) as e:
            print('counter', type(e).__name__)
            stream.close()


async def main():
    folder = tempfile.mkdtemp()
    with open(folder + '/s.txt', 'w') as f:
        f.write('0123456789' * 20)
    os.utime(folder + '/s.txt', (1700000000, 1700000000))
    app = web.Application([
        web.url(r'/page', Page), web.url(r'/item/([^/]+)', Item, name='item'), (r'/login', Login), (r'/slow', Slow), (r'/stream', Stream), (r'/upload', Upload), (r'/fail', Fail), (r'/ws/.*', Socket),
        (r'/old', web.RedirectHandler, {'url': '/page', 'permanent': False}), (r'/files/(.*)', web.StaticFileHandler, {'path': folder}), (r'/w/.*', web.FallbackHandler, {'fallback': WSGIContainer(plain, concurrent.futures.ThreadPoolExecutor(2))}),
    ], template_loader=template.DictLoader(TEMPLATES), ui_modules={'Entry': Entry}, cookie_secret='s', login_url='/login', compress_response=True, xsrf_cookies=False, log_function=lambda h: None)
    sock, port = bind_unused_port()
    server = HTTPServer(app, max_buffer_size=4_000_000)
    server.add_sockets([sock])
    base = f'http://127.0.0.1:{port}'
    client = httpclient.AsyncHTTPClient(max_buffer_size=10_000_000)

    async def ask(method, path, body=None, headers={}, **kw):
        r = await client.fetch(base + path, method=method, body=body, headers=headers, raise_error=False, follow_redirects=False, **kw)
        print(method, path, '->', r.code, r.reason)
        for k, v in sorted(r.headers.get_all()):
            if k not in ('Date',):
                print('   ', k + ':', re.sub(r'(user=)[^;]*|(expires=)[^;]+|(_xsrf=)[^;]+', r'\1\2\3?', v))
        text = r.body.decode('utf-8', 'backslashreplace')
        print('  |', re.sub(r'(name="_xsrf" value=")[^"]+', r'\1?', text) if len(text) < 1000 else (len(text), hash(text) == hash(text), text[-20:]))
        return r

    for path in ['/page', '/slow', '/stream', '/fail', '/none', '/old', '/item/x', '/files/s.txt', '/files/../app.py', '/files/none', '/files/', '/w/%C3%A9?a=b']:
        await ask('GET', path)
    r = await ask('GET', '/login?next=/item/q%2520r')
    cookie = {'Cookie': '; '.join(c.split(';')[0] for c in r.headers.get_list('Set-Cookie'))}
    await ask('GET', '/item/q%20r?x=1&x=2&y=%C3%BC', headers=cookie)
    await ask('GET', '/item/q', headers={'Cookie': cookie['Cookie'].replace('|', '|1', 1)})
    for r in ['bytes=0-4', 'bytes=-5', 'bytes=190-', 'bytes=500-', 'bytes=x']:
        await ask('GET', '/files/s.txt', headers={'Range': r})
    await ask('GET', '/files/s.txt', headers={'If-Modified-Since': 'Tue, 14 Nov 2023 22:13:20 GMT'})
    await ask('HEAD', '/files/s.txt')
    await ask('POST', '/item/p', 'a=1&a=+2+&b', {'Content-Type': 'application/x-www-form-urlencoded'})
    await ask('POST', '/item/p', b'--b\r\nContent-Disposition: form-data; name="a"\r\n\r\nv\r\n--b\r\nContent-Disposition: form-data; name="f"; filename*=UTF-8\'\'%C3%BC.txt\r\nContent-Type: text/x\r\n\r\n123\r\n--b--\r\n', {'Content-Type': 'multipart/form-data; boundary=b'})
    await ask('PUT', '/item/p', '{"é": [1.5, null]}')
    await ask('PUT', '/item/p', '{')
    await ask('DELETE', '/item/p')
    await ask('PATCH', '/item/p', '')
    await ask('POST', '/upload', b'u' * 2_500_000)
    await ask('POST', '/w/post', b'u' * 100_000)
    await ask('GET', '/page', decompress_response=False, request_timeout=5)
    sizes = []
    await ask('GET', '/stream', streaming_callback=lambda b: sizes.append(len(b)))
    print('streamed', sum(sizes))

    ws = await websocket.websocket_connect(httpclient.HTTPRequest(f'ws://127.0.0.1:{port}/ws/a'), subprotocols=['x', 'y'], compression_options={}, ping_interval=1)
    print(ws.selected_subprotocol, await ws.read_message())
    for m in ['héllo', b'\0\1', 'x' * 100_000]:
        await ws.write_message(m, binary=isinstance(m, bytes))
        got = await ws.read_message()
        print(type(got).__name__, len(got), got[:10])
    await ws.write_message('close')
    print(await ws.read_message(), ws.close_code, ws.close_reason)

    counter = Counter()
    s2, port2 = bind_unused_port()
    counter.add_sockets([s2])
    stream = await tornado.tcpclient.TCPClient().connect('127.0.0.1', port2)
    await stream.write(b'3\nabc5\r\n\1\2\3\4\5')
    print(await stream.read_until(b'\n'), await stream.read_until(b'\n'))
    await stream.write(b'q\n')
    print(await stream.read_until_close())

    start = time.perf_counter()
    rs = await gen.multi([client.fetch(base + '/slow') for _ in range(200)])
    print('at once', {r.code for r in rs}, len({r.body for r in rs}), time.perf_counter() - start < 60)
    ticks = []
    pc = PeriodicCallback(lambda: ticks.append(1), 5)
    pc.start()
    await gen.sleep(0.1)
    pc.stop()
    print('ticks', len(ticks) > 3)
    options.parse_command_line(['x', '--greeting=Hé'], final=False)
    print(options.greeting, locale.get('de').code, httputil.format_timestamp(0), tornado.escape.linkify('see http://a.example/x?y=1&z'))
    server.stop()
    await server.close_all_connections()
    try:
        await client.fetch(base + '/page')
    except OSError as e:
        print(type(e).__name__)

import tornado.tcpclient  # noqa: E402

asyncio.run(main())
