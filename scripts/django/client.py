"""The requests of the comparison: a browser's session with the project, printed as text."""
import http.client
import re
import urllib.parse

HIDDEN = {'date', 'expires', 'server', 'connection', 'transfer-encoding', 'keep-alive'}


class Browser:
    def __init__(self, port, out):
        self.port, self.out, self.cookies, self.names = port, out, {}, {}
        self.token = ''

    def hide(self, text):
        """Replaces what is random or the time of the run."""
        text = re.sub(r'(name="csrfmiddlewaretoken" value=")[^"]+', r'\1TOKEN', text)
        text = re.sub(r'\b(sessionid|csrftoken|messages|signed)=("[^"]*"|[^;"]+)', lambda m: f'{m[1]}=VALUE' if m[2] != '""' else m[0], text)
        text = re.sub(r'(?i)expires=\w+, \d+ \w+ 20[2-6]\d [\d:]+ GMT', 'expires=THEN', text)
        text = re.sub(r'(slips/\w+?)_\w{7}(\.\w+)', r'\1_RANDOM\2', text)
        text = re.sub(r'(<strong>(?:salt|hash)</strong>: )[\w/+]+', r'\1RANDOM', text)
        text = re.sub(r'value="\d\d:\d\d:\d\d"', 'value="NOW"', text)
        text = re.sub(r'value="20\d\d-\d\d-\d\d( |T)?[\d:]*"', 'value="NOW"', text)
        text = re.sub(r'("csrfmiddlewaretoken": \[")\w+', r'\1TOKEN', text)
        return text.replace(f'127.0.0.1:{self.port}', 'HOST')

    def ask(self, method, path, body=None, headers={}, follow=0, show=True, note=''):
        headers = {'Host': f'127.0.0.1:{self.port}', **headers}
        if self.cookies:
            headers['Cookie'] = '; '.join(f'{k}={v}' for k, v in self.cookies.items())
        if isinstance(body, dict):
            body = urllib.parse.urlencode({**({'csrfmiddlewaretoken': self.token} if self.token else {}), **body}, doseq=True)
            headers['Content-Type'] = 'application/x-www-form-urlencoded'
        elif isinstance(body, list):
            body, headers['Content-Type'] = self.multipart(body)
        c = http.client.HTTPConnection('127.0.0.1', self.port, timeout=60)
        c.request(method, path, body, headers)
        r = c.getresponse()
        try:
            data = r.read()
        except http.client.IncompleteRead as e:
            data = e.partial + b'<cut off>'
        c.close()
        for name, value in r.getheaders():
            if name.lower() == 'set-cookie':
                k, v = value.split(';')[0].split('=', 1)
                if v in ('', '""'):
                    self.cookies.pop(k, None)
                else:
                    self.cookies[k] = v
        text = data.decode('utf-8', 'backslashreplace')
        if m := re.search('name="csrfmiddlewaretoken" value="([^"]+)', text):
            self.token = m[1]
        self.out.append(f'{method} {path} {note}-> {r.status} {r.reason}')
        # What depends on the text that hide() replaces.
        vague = self.hide(text) != text
        for name, value in sorted((k.lower(), v) for k, v in r.getheaders()):
            # Servers do not agree on when they give a length themselves; a wrong one is wrong everywhere.
            if name == 'content-length' and (value == '0' if method == 'HEAD' or r.status == 304 else int(value) == len(data)):
                continue
            if name not in HIDDEN:
                self.out.append(f'    {name}: ' + ('?' if vague and name in ('etag', 'content-length') else self.hide(value)))
        kind = r.getheader('Content-Type') or ''
        if show:
            if 'text' in kind or 'json' in kind or 'javascript' in kind:
                self.out += ['  | ' + line for line in self.hide(text).splitlines()]
            else:
                import hashlib
                self.out.append(f'  # {len(data)} {hashlib.sha256(data).hexdigest()}')
        if follow and r.status in (301, 302, 303, 307):
            return self.ask('GET', urllib.parse.urljoin(path, r.getheader('Location')), follow=follow - 1)
        return r, data

    def multipart(self, parts):
        out = b''
        for name, value, *file in [('csrfmiddlewaretoken', self.token), *parts]:
            out += f'--xx\r\nContent-Disposition: form-data; name="{name}"'.encode()
            if file:
                out += f'; filename="{file[0]}"\r\nContent-Type: {file[1]}'.encode()
            out += b'\r\n\r\n' + (value if isinstance(value, bytes) else str(value).encode()) + b'\r\n'
        return out + b'--xx--\r\n', 'multipart/form-data; boundary=xx'


def session(port, out):
    b = Browser(port, out)
    get, post = (lambda path, **kw: b.ask('GET', path, **kw)), (lambda path, body, **kw: b.ask('POST', path, body, **kw))
    for path in ['/', '/?page=2', '/?page=9', '/?q=b', '/?q=01234567890&kind=z&most=x&since_year=2026&since_month=2&since_day=31', '/?q=a&kind=p&kind=a&most=10', '/book/book-0/', '/book/none/', '/book/book-0',
                 '/order/1/', '/totals.json', '/export.csv', '/file/', '/later/', '/text/', '/year/1999/', '/year/1999/page-3/', '/year/99/', '/favicon.ico', '/static/shop/style.css']:
        get(path)
    for language in ['ja', 'de;q=0.9, en;q=0.5', 'ar', 'xx']:
        get('/', headers={'Accept-Language': language})
        get('/?most=x', headers={'Accept-Language': language})
    r, _ = get('/totals.json', headers={'Accept-Encoding': 'gzip'}, show=False)
    r, _ = get('/?q=b')
    if r.getheader('ETag'):
        get('/?q=b', headers={'If-None-Match': r.getheader('ETag')}, note='(etag) ')
    b.ask('HEAD', '/')
    b.ask('HEAD', '/file/')
    b.ask('OPTIONS', '/')
    b.ask('DELETE', '/')
    get('/', headers={'Host': 'evil.example'}, note='(other host) ')
    # Sessions.
    for p in ['a', 'b', 'end', 'c']:
        get('/visits/?p=' + p)
    # Forms and CSRF.
    b.ask('POST', '/book/book-0/', b'count=1', {'Content-Type': 'application/x-www-form-urlencoded'}, note='(no token) ')
    get('/book/book-0/')
    for body in [{}, {'count': 99, 'customer': 'x'}, {'count': -1, 'customer': 'a@b.example'}, {'count': 2, 'customer': 'a@b.example'}]:
        post('/book/book-0/', body, follow=1)
    post('/book/book-3/', [('count', '1'), ('customer', 'ü@b.example'), ('slip', b'x' * 10, 'a.txt', 'text/plain')], follow=1)
    post('/book/book-3/', [('count', '1'), ('customer', 'c@b.example'), ('slip', b'some text', 'über my slip.txt', 'text/plain')], follow=1)
    get('/media/slips/a.txt')
    get('/media/../db.sqlite3')
    get('/totals.json')
    # Uploads: in memory and in a file, a broken body, other methods.
    b.ask('POST', '/upload/', [('a', '1'), ('a', 'ü'), ('f', b'\0\r\n--x' * 1000, 'one.bin', 'application/octet-stream'), ('f', b'y' * 3_000_000, '..\\dir/two.txt', 'text/plain'), ('e', b'', 'empty', 'text/plain')])
    b.ask('POST', '/upload/', b'--xx\r\nbroken', {'Content-Type': 'multipart/form-data; boundary=xx'})
    b.ask('POST', '/upload/', b'', {'Content-Type': 'multipart/form-data; boundary='})
    b.ask('PUT', '/upload/', b'{}' * 40000, {'Content-Type': 'application/json; charset="utf-8"'})
    b.ask('POST', '/echo/a%20b/', b'', {'Content-Type': 'text/plain'})
    b.ask('POST', '/echo/?a=1&a=2&b=%FF&c=%E3%81%82&d', b'x=1&x=2&y=%E3%81%82', {'Content-Type': 'application/x-www-form-urlencoded', 'X-One': 'q'})
    b.ask('PATCH', '/echo/?x', b'z' * 2_000_000, {'Content-Type': 'text/plain'})
    for kind in ['denied', 'suspicious', 'integrity', '404', 'other']:
        get(f'/fail/{kind}/')
    # The admin site.
    get('/admin/', follow=1)
    get('/admin/doc/staff/')
    post('/admin/login/?next=/admin/', {'username': 'boss', 'password': 'wrong'})
    post('/admin/login/?next=/admin/', {'username': 'boss', 'password': 'a test value', 'next': '/admin/'}, follow=1)
    get('/admin/doc/staff/')
    for path in ['shop/', 'shop/book/', 'shop/book/?kind__exact=a&o=-3', 'shop/book/?q=aoki', 'shop/book/?bad=1', 'shop/book/1/change/', 'shop/book/add/', 'shop/book/99/change/', 'shop/publisher/', 'shop/publisher/1/change/',
                 'shop/publisher/?founded__year=1999', 'shop/order/', 'auth/user/1/change/', 'auth/group/add/', 'password_change/', 'jsi18n/', 'shop/book/1/history/']:
        get('/admin/' + path)
    book = {'title': 'New', 'slug': 'new', 'kind': 'a', 'publisher': '1', 'price': '1.00', 'stock': '3', 'facts': '{"a": [1]}', 'updated_0': '2026-01-02', 'updated_1': '03:04:05', 'related': ['1', '2']}
    get('/admin/shop/book/add/', show=False)
    post('/admin/shop/book/add/', {**book, 'price': '-1', 'facts': '{', 'slug': 'book-1', 'updated_1': 'x'})
    post('/admin/shop/book/add/', {**book, '_continue': '1'}, follow=1)
    post('/admin/shop/book/6/change/', {**book, 'title': 'Newer'}, follow=1)
    get('/admin/shop/book/6/history/', show=False)
    post('/admin/shop/book/', {'action': 'empty', '_selected_action': ['1', '6'], 'index': '0', 'select_across': '0'}, follow=1)
    post('/admin/shop/book/', {'action': 'delete_selected', '_selected_action': ['1', '6'], 'index': '0', 'select_across': '0'})
    post('/admin/shop/book/6/delete/', {'post': 'yes'}, follow=1)
    post('/admin/auth/user/add/', {'username': 'boss', 'password1': '12345', 'password2': '123456'})
    post('/admin/auth/user/add/', {'username': 'clerk', 'password1': 'Zk3-long-one', 'password2': 'Zk3-long-one'})
    get('/admin/', headers={'Accept-Language': 'ja'})
    get('/jsi18n/', headers={'Accept-Language': 'de'})
    post('/i18n/setlang/', {'language': 'de', 'next': '/'}, follow=1)
    get('/admin/logout/')
    get('/admin/')
    get('/totals.json')
