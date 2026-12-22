"""Path, query, header and cookie parameters of many types, valid and not."""
import datetime as dt
import decimal
import enum
import uuid
from typing import Annotated, Literal

from common import TestClient, openapi, show
from fastapi import Cookie, FastAPI, Header, Path, Query
from pydantic import AfterValidator, BaseModel, BeforeValidator, Field

app = FastAPI(title='params', version='1.2.3', description='Parameters')


class Color(str, enum.Enum):
    red = 'red'
    green = 'green'


class Level(enum.IntEnum):
    low = 1
    high = 2


@app.get('/')
async def root():
    return {'hello': 'world', 'uni': 'žluťoučký 日本語 \U0001f600', 'n': None, 'f': 1.0, 'big': 2**70, 'inf': [1e300, -0.0]}


@app.get('/int/{x}')
async def p_int(x: int):
    return {'x': x}


@app.get('/float/{x}')
def p_float(x: float):
    return x


@app.get('/bool/{x}')
async def p_bool(x: bool):
    return x


@app.get('/color/{x}')
async def p_color(x: Color):
    return {'x': x, 'name': x.name}


@app.get('/level/{x}')
async def p_level(x: Level):
    return {'x': x, 'name': x.name}


@app.get('/uuid/{x}')
async def p_uuid(x: uuid.UUID):
    return {'x': x, 'version': x.version}


@app.get('/when/{d}/{t}')
async def p_when(d: dt.date, t: dt.datetime, delta: dt.timedelta = dt.timedelta(minutes=3), clock: dt.time | None = None):
    return {'d': d, 't': t, 'sum': t + delta, 'delta': delta, 'clock': clock}


@app.get('/decimal/{x}')
async def p_decimal(x: Annotated[decimal.Decimal, Path(max_digits=6, decimal_places=2)]):
    return {'x': x, 'twice': x * 2}


@app.get('/file/{p:path}')
async def p_path(p: str):
    return p


@app.get('/bound/{x}')
async def p_bound(x: Annotated[int, Path(ge=1, lt=10, title='A small number', description='1 to 9', examples=[3])],
                  y: Annotated[float, Query(gt=0, multiple_of=0.5)] = 1.5):
    return [x, y]


@app.get('/lit/{x}')
async def p_lit(x: Literal['a', 'b']):
    return x


@app.get('/query')
async def query(q: str, n: int = 5, flag: bool = False, opt: str | None = None,
                many: Annotated[list[int], Query()] = [], names: Annotated[set[str] | None, Query(alias='name-s')] = None,
                pat: Annotated[str, Query(pattern='^[a-c]+$', min_length=2, max_length=4)] = 'ab',
                old: Annotated[str | None, Query(deprecated=True)] = None, hidden: Annotated[int, Query(include_in_schema=False)] = 0):
    return dict(q=q, n=n, flag=flag, opt=opt, many=many, names=names and sorted(names), pat=pat, old=old, hidden=hidden)


def even(v: int) -> int:
    if v % 2:
        raise ValueError(f'{v} is not even')
    return v


@app.get('/validators')
async def validators(e: Annotated[int, AfterValidator(even)], csv: Annotated[list[int], BeforeValidator(lambda v: v[0].split(',') if isinstance(v, list) else v), Query()] = [],
                     u: int | str = 'x'):
    return {'e': e, 'csv': csv, 'u': u, 'type': type(u).__name__}


class Filter(BaseModel):
    model_config = {'extra': 'forbid'}
    limit: int = Field(100, gt=0, le=100)
    offset: int = Field(0, ge=0)
    order_by: Literal['created_at', 'updated_at'] = 'created_at'
    tags: list[str] = []


@app.get('/filter')
async def filt(f: Annotated[Filter, Query()]):
    return f


@app.get('/headers')
async def headers(user_agent: Annotated[str | None, Header()] = None, x_token: Annotated[list[str] | None, Header()] = None,
                  under_score: Annotated[str | None, Header(convert_underscores=False)] = None, x_n: Annotated[int, Header()] = 1,
                  session: Annotated[str | None, Cookie()] = None, count: Annotated[int | None, Cookie(ge=0)] = None):
    return dict(ua=user_agent, tok=x_token, us=under_score, n=x_n, session=session, count=count)


class Cookies(BaseModel):
    a: int
    b: str = 'none'


@app.get('/cookies')
async def cookies(c: Annotated[Cookies, Cookie()]):
    return c


c = TestClient(app)
show(c, 'GET', '/')
for x in ('5', '-7', '+3', '1_000', '1.0', '1.5', 'x', '', '99999999999999999999999', '%205', '5%20', '٣'):
    show(c, 'GET', f'/int/{x}')
for x in ('5', '1.25', 'nan', 'inf', '-inf', '1e400', '1e-3', 'abc', '.5', '1_0.5'):
    show(c, 'GET', f'/float/{x}')
for x in ('true', 'True', '1', 'on', 'yes', 'n', 'off', '0', 'F', '2', 'maybe'):
    show(c, 'GET', f'/bool/{x}')
for x in ('red', 'RED', 'blue'):
    show(c, 'GET', f'/color/{x}')
for x in ('1', '2', '3', 'low'):
    show(c, 'GET', f'/level/{x}')
for x in ('12345678-1234-5678-1234-567812345678', '12345678123456781234567812345678', 'urn:uuid:12345678-1234-5678-1234-567812345678', 'zz', '1234'):
    show(c, 'GET', f'/uuid/{x}')
for x in ('2024-02-29/2024-02-29T12:30:00', '2023-02-29/x', '2024-01-01/2024-01-01T00:00:00Z?delta=P1DT2H&clock=10:11:12.5',
          '1700000000/1700000000', '2024-01-01/2024-01-01 10:00:00%2B02:00?delta=90', '2024-01-01/2024-01-01T10:00?delta=1:02:03&clock=25:00'):
    show(c, 'GET', f'/when/{x}')
for x in ('1.5', '1234.56', '12345.67', '1.234', 'NaN', 'x', '1e2'):
    show(c, 'GET', f'/decimal/{x}')
for x in ('a/b/c.txt', '/etc', 'a%2Fb', ''):
    show(c, 'GET', f'/file/{x}')
for x in ('1', '0', '10', '9?y=2.5', '9?y=2.3', '9?y=0', 'q?y=q'):
    show(c, 'GET', f'/bound/{x}')
for x in ('a', 'c'):
    show(c, 'GET', f'/lit/{x}')
for q in ('', '?q=1', '?q=a&n=x&flag=2&many=1&many=b', '?q=a&n=7&flag=yes&many=1&many=2&name-s=u&name-s=v&name-s=u', '?q=&pat=abc&opt=&old=1&hidden=4',
          '?q=a&pat=xyz', '?q=a&pat=a', '?q=a&pat=aaaaa', '?q=%E6%97%A5%20%F0%9F%98%80+x&q=second', '?q=%ff'):
    show(c, 'GET', '/query' + q)
for q in ('?e=2', '?e=3', '?e=x', '?e=4&csv=1,2,3&u=5', '?e=4&csv=1,b&u=5.5', ''):
    show(c, 'GET', '/validators' + q)
for q in ('', '?limit=5&offset=2&order_by=updated_at&tags=a&tags=b', '?limit=0&offset=-1&order_by=x', '?extra=1&more=2'):
    show(c, 'GET', '/filter' + q)
show(c, 'GET', '/headers')
show(c, 'GET', '/headers', headers=[('X-Token', 'a'), ('X-Token', 'b'), ('under_score', 'u'), ('X-N', '12'), ('Cookie', 'session=abc; count=3')])
show(c, 'GET', '/headers', headers={'X-N': 'q', 'Cookie': 'count=-3'})
show(c, 'GET', '/cookies')
show(c, 'GET', '/cookies', headers={'Cookie': 'a=1; b=zz'})
show(c, 'GET', '/cookies', headers={'Cookie': 'a=z'})
show(c, 'POST', '/')
show(c, 'GET', '/nowhere')
show(c, 'GET', '/query/', follow_redirects=False)
show(c, 'HEAD', '/')
openapi(c)
