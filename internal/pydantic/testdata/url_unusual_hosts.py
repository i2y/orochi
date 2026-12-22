# Hosts with escaped bytes, long labels and labels in Punycode, paths with
# drive letters, and defaults of the URL validators that are odd.
import random

from pydantic_core import MultiHostUrl, SchemaError, SchemaValidator, Url, ValidationError


def outcome(f, *args, **kwargs):
    try:
        return ascii(f(*args, **kwargs))
    except ValidationError as e:
        return ascii([(x['type'], x['msg']) for x in e.errors(include_url=False)])
    except (SchemaError, ValueError, TypeError) as e:
        return ascii(f'{type(e).__name__}: {e}')


url = SchemaValidator({'type': 'url'})
multi = SchemaValidator({'type': 'multi-host-url'})


def parts(u):
    if isinstance(u, Url):
        return str(u), u.host, u.unicode_host(), u.port, u.path, u.username, u.unicode_string()
    return str(u), u.hosts(), u.path, u.unicode_string()


def show(text):
    print(ascii(text[:80]), outcome(lambda: parts(url.validate_python(text)))[:500], outcome(lambda: parts(multi.validate_python(text)))[:500])


def escaped(data):
    return ''.join(f'%{b:02X}' for b in data)


BYTES = [b'\xc3\xa9', b'\xc3', b'\xe2\x82\xac', b'\xe2\x82', b'\xe2\x82a', b'\xe0\x80\x80', b'\xe0\xa0\x80', b'\xed\x9f\xbf', b'\xed\xa0\x80', b'\xf0\x9f\x98\x80', b'\xf0\x80\x80\x80', b'\xf0\x90\x80\x80', b'\xf0\x9f\x98', b'\xf4\x8f\xbf\xbf', b'\xf4\x90\x80\x80', b'\xf5\x80\x80\x80', b'\xff', b'\x80', b'\xc0\x80', b'A', b'.', b'%', b'/', b'@', b':', b'[', b'\x00', b'\x7f', b' ', b'\xef\xbc\xa1', b'\xe3\x80\x82', b'\xc2\xad', b'\xcc\x81', b'\xd7\x90']
print('escaped bytes')
for data in BYTES:
    e = escaped(data)
    for host in e, 'a' + e, e + e, 'x.' + e.lower() + '.y', e[:-1], 'xn--' + e:
        show(f'http://{host}/')
    show(f'foo://{e}/')

print('labels')
LABELS = ['a' * 63, 'a' * 64, 'a' * 255, 'é' * 50, 'é' * 1500, 'xn--' + 'a' * 60, 'xn--' + 'a' * 2000, 'xn--' + 'a' * 2001, 'xn--9999999999999', 'xn--a-9999999999', 'xn--é', 'xn--', 'xn---', 'xn--a', 'xn--a-', 'XN--NXA', 'Xn--nxa', 'xn--zca', 'xn--1ug', 'xn--0ug', 'a--b', 'ab--c', '-a', 'a-', 'xn--ls8h', 'xn--u-ccb', '\u0301', 'a\u0301', 'a\u200db', 'ß', 'ẞ', 'ς', '１２７.0.0.1', '0x7f.1', '1.2.3.4.5', '1.2.3.0x100', '4294967296', '08', '1..2', '..', 'a.', '1.', '[::1]', '[::1', '[1::2::3]', '[::1.2.3.4]', '[fe80::1%eth0]', '\u0378', '\ufffd', '\ue000']
for label in LABELS:
    for form in 'http://%s/', 'foo://%s/', 'http://x.%s.y:80/', 'file://%s/x', 'http://a,%s:2/', 'http://%s.א/':
        show(form % label)

print('drive letters')
SEGMENTS = ['C:', 'C|', 'C%3A', 'CC:', '..', '.', '%2e', '%2E%2e', '.%2e', '', 'a', 'C:a', '1:', '...', '%2e%2e%2e', '?', '#', 'é', '\t']
STARTS = ['file:', 'file://', 'file:///', 'http://h/', 'x:', 'x:/', 'x://', 'x:///', 'file://localhost/', 'file://h/', 'file:\\\\']
source = random.Random(3)
for _ in range(500):
    show(source.choice(STARTS) + source.choice('//\\').join(source.choice(SEGMENTS) for _ in range(source.randint(1, 5))))

print('defaults')
for host in 'a', '', ':', 'a:b', 'a:1', ':1', '[::1]', '[::1]:2', '::1', 'é', '%20', 'a b', 'a/b', 'a@b', '1.2.3', 'xn--a', 'a,b', '\x00', 'a?':
    for port, path in (None, None), (1, 'p'), (80, '?q'), (0, '//x'), (None, '/../y'), (65535, ''):
        for kind in 'url', 'multi-host-url':
            defaults = {'default_host': host, 'default_port': port, 'default_path': path}
            try:
                validator = SchemaValidator({'type': kind, **defaults})
            except SchemaError as e:
                print(kind, ascii(defaults), ascii(str(e)))
                continue
            print(kind, ascii(defaults), *[outcome(lambda: str(validator.validate_python(scheme + rest)))[:150] for scheme, rest in (('http', '://'), ('x', ':///'), ('x', '://:5'), ('file', ':///z'), ('x', '://?a'), ('http', '://h'))])
            build = (Url if kind == 'url' else MultiHostUrl).build
            print('build', outcome(lambda: str(build(scheme='x', host=host, port=port, path=path)))[:150])
