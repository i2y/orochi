"""What the programs share: a client, and show() for a response."""
import json
import logging
import sys
import warnings

from fastapi.testclient import TestClient

warnings.simplefilter('always')
logging.basicConfig(stream=sys.stdout, level=logging.WARNING, format='LOG %(name)s %(levelname)s %(message)s')
HEADERS = ('date', 'server')


def show(client, method, url, **kw):
    label = {k: v for k, v in kw.items() if k != 'files'}
    try:
        r = client.request(method, url, **kw)
    except Exception as e:
        print(method, url, label, '->', type(e).__module__, type(e).__name__, str(e)[:2000])
        return None
    print(method, url, label, '->', r.status_code)
    print('   ', sorted((k, v) for k, v in r.headers.items() if k not in HEADERS))
    if r.headers.get('content-type', '').startswith('application/json'):
        # The text itself, and a form that is easy to compare by eye.
        print('   ', r.text)
        if len(r.text) > 200:
            for line in json.dumps(r.json(), indent=1, sort_keys=True).splitlines():
                print('   |', line)
    else:
        print('   ', r.content)
    return r


def openapi(client):
    r = client.get('/openapi.json')
    print('openapi', r.status_code, len(r.content))
    if r.status_code == 200:
        print(json.dumps(r.json(), indent=1))
