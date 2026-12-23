"""Bodies: models of every shape, several bodies, embedding, broken JSON, response models."""
import dataclasses
import datetime as dt
import decimal
import uuid
from typing import Annotated, Any, Generic, Literal, NamedTuple, TypeVar, Union

from common import TestClient, openapi, show
from fastapi import Body, FastAPI, Response, status
from fastapi.responses import JSONResponse, PlainTextResponse
from pydantic import (AliasChoices, AnyHttpUrl, BaseModel, ConfigDict, Discriminator, Field, RootModel, SecretStr, Tag, ValidationInfo, computed_field, field_serializer, field_validator,
                      model_serializer, model_validator)
from typing_extensions import TypedDict

app = FastAPI(separate_input_output_schemas=True)


class Image(BaseModel):
    url: AnyHttpUrl
    name: str = Field(min_length=1, max_length=20)


class Item(BaseModel):
    """An item of the shop."""
    model_config = ConfigDict(json_schema_extra={'examples': [{'name': 'Foo', 'price': 35.4}]})
    name: str
    description: str | None = Field(default=None, title='The description', max_length=30)
    price: float = Field(gt=0, description='More than zero')
    tax: decimal.Decimal | None = None
    tags: set[str] = set()
    images: list[Image] | None = None
    created: dt.datetime = dt.datetime(2020, 1, 2, 3, 4, 5, tzinfo=dt.timezone.utc)

    @computed_field
    @property
    def with_tax(self) -> float:
        return self.price + float(self.tax or 0)

    @field_validator('name')
    @classmethod
    def no_space(cls, v: str, info: ValidationInfo) -> str:
        if ' ' in v:
            raise ValueError(f'{info.field_name} must not contain a space')
        return v.title()


class UserIn(BaseModel):
    username: str
    password: SecretStr
    email: str = Field(validation_alias=AliasChoices('email', 'e-mail'), pattern=r'^[^@ ]+@[^@ ]+$')
    age: int | None = Field(None, ge=0, strict=True)

    @model_validator(mode='after')
    def check(self):
        if self.username in self.password.get_secret_value():
            raise ValueError('the password contains the name')
        return self


class UserOut(BaseModel):
    username: str
    email: str
    age: int | None = None


class Cat(BaseModel):
    kind: Literal['cat']
    lives: int = 9


class Dog(BaseModel):
    kind: Literal['dog']
    tricks: list[str] = []


class Tree(BaseModel):
    value: int
    children: list['Tree'] = []


T = TypeVar('T')


class Page(BaseModel, Generic[T]):
    items: list[T]
    total: int


class Point(NamedTuple):
    x: int
    y: int = 0


class TD(TypedDict, total=False):
    a: int
    b: str


@dataclasses.dataclass
class DC:
    a: int
    b: list[str] = dataclasses.field(default_factory=list)


class Names(RootModel[list[str]]):
    pass


class Celsius(BaseModel):
    degrees: float

    @field_serializer('degrees', when_used='json')
    def ser(self, v: float) -> str:
        return f'{v:.1f} C'


class Pair(BaseModel):
    a: int
    b: int

    @model_serializer(mode='wrap')
    def ser(self, handler) -> dict[str, Any]:
        return {'sum': self.a + self.b, **handler(self)}


@app.post('/items/', status_code=status.HTTP_201_CREATED, response_model=Item, tags=['items'], summary='Create', response_description='The item')
async def create(item: Item):
    """Create an item:

    - **name**: each item must have a name
    """
    return item


@app.put('/items/{item_id}')
async def update(item_id: int, item: Item, user: UserIn, importance: Annotated[int, Body(gt=0)], q: str | None = None):
    return {'item_id': item_id, 'item': item, 'user': user, 'importance': importance, 'q': q}


@app.post('/embed')
async def embed(item: Annotated[Image, Body(embed=True)]):
    return item


@app.post('/user', response_model=UserOut)
async def user(u: UserIn) -> Any:
    return u


@app.post('/user2')
async def user2(u: UserIn) -> UserOut:
    return UserOut(username=u.username, email=u.email)


@app.post('/pet')
async def pet(p: Annotated[Cat | Dog, Field(discriminator='kind')]) -> Cat | Dog:
    return p


def which(v: Any) -> str | None:
    k = v.get('k') if isinstance(v, dict) else getattr(v, 'k', None)
    return k if k in ('i', 's') else None


class KI(BaseModel):
    k: str
    v: int


class KS(BaseModel):
    k: str
    v: str


@app.post('/tagged')
async def tagged(p: Annotated[Union[Annotated[KI, Tag('i')], Annotated[KS, Tag('s')]], Discriminator(which)]):
    return [type(p).__name__, p]


@app.post('/smart')
async def smart(v: Annotated[int | float | bool | str | list[int] | dict[str, int] | None, Body()]):
    return {'type': type(v).__name__, 'v': v}


@app.post('/tree')
async def tree(t: Tree) -> Tree:
    return t


@app.post('/page')
async def page(p: Page[Cat]) -> Page[Cat]:
    return p


@app.post('/shapes')
async def shapes(p: Annotated[Point, Body()], td: Annotated[TD, Body()], dc: DC, names: Names, m: Annotated[dict[int, tuple[int, str]], Body()] = {}):
    return {'p': p, 'td': td, 'dc': dc, 'names': names, 'm': m, 'types': [type(x).__name__ for x in (p, td, dc, names, m)]}


@app.get('/temps')
async def temps() -> list[Celsius]:
    return [Celsius(degrees=1.25), Celsius(degrees=-3)]


@app.get('/pair')
async def pair() -> Pair:
    return Pair(a=1, b=2)


FULL = {'name': 'Foo', 'price': 50.2, 'tax': '1.50', 'tags': ['b'], 'images': [{'url': 'http://example.com/a b', 'name': 'n'}]}


@app.get('/m/unset', response_model=Item, response_model_exclude_unset=True)
async def m_unset():
    return {'name': 'foo', 'price': 1, 'description': None}


@app.get('/m/defaults', response_model=Item, response_model_exclude_defaults=True)
async def m_defaults():
    return Item(name='foo', price=1, tax=None)


@app.get('/m/none', response_model=Item, response_model_exclude_none=True)
async def m_none():
    return Item(name='foo', price=1)


@app.get('/m/include', response_model=Item, response_model_include={'name', 'price'})
async def m_include():
    return FULL


@app.get('/m/exclude', response_model=list[Item], response_model_exclude={'tax', 'images', 'created'})
async def m_exclude():
    return [FULL, Item(**FULL)]


@app.get('/m/wrong', response_model=Item)
async def m_wrong():
    return {'name': 'a b', 'price': 'x'}


@app.get('/m/union', response_model=UserOut | Cat)
async def m_union(cat: bool = False):
    return {'kind': 'cat', 'lives': 3} if cat else {'username': 'u', 'email': 'e', 'x': 1}


@app.get('/m/direct', response_model=None)
async def m_direct(response: Response, how: int = 0) -> Response | dict:
    response.headers['x-how'] = str(how)
    response.set_cookie('k', 'v w', max_age=5, httponly=True, samesite='strict')
    if how == 0:
        return {'a': uuid.UUID(int=5), 'b': {1, 2}, 'c': b'bytes', 'd': dt.timedelta(1, 2.5), 'e': decimal.Decimal('1.10'), 'f': decimal.Decimal('3'), 'g': (1, 2), 'h': dt.date(2020, 1, 2)}
    if how == 1:
        return JSONResponse({'x': 1}, status_code=202, headers={'x-y': 'z'})
    if how == 2:
        response.status_code = 418
        return {'teapot': True}
    return PlainTextResponse('text')


@app.delete('/none', status_code=204)
async def none() -> None:
    pass


@app.post('/any')
async def anything(v: Any = Body(None), r: bool = False):
    return {'v': v, 't': type(v).__name__}


@app.post('/raw')
async def raw(b: Annotated[bytes, Body(media_type='application/octet-stream')]):
    return {'n': len(b)}


c = TestClient(app, raise_server_exceptions=True)
ok = {'name': 'foo', 'price': 50.2}
show(c, 'POST', '/items/', json=ok)
show(c, 'POST', '/items/', json=FULL)
show(c, 'POST', '/items/', json={**ok, 'price': '3.5', 'tax': 1.1, 'tags': ['x', 'x'], 'created': '2021-05-06T07:08:09.123456+05:30', 'unknown': 1})
show(c, 'POST', '/items/', json={'name': 'a b', 'price': 0, 'description': 'x' * 31, 'tax': 'q', 'tags': 5, 'images': [{'url': 'nope', 'name': ''}, 3, {}], 'created': 'x'})
show(c, 'POST', '/items/', json={})
show(c, 'POST', '/items/', json=[1])
show(c, 'POST', '/items/')
for content in (b'', b'{', b'{"name": "x",}', b'{"name": "\xff"}', b'null', b'"x"', b'{"name": NaN}', b'{"name": "x", "price": 1e999}', b'{"a":1}{', b'\xef\xbb\xbf{}'):
    show(c, 'POST', '/items/', content=content, headers={'content-type': 'application/json'})
show(c, 'POST', '/items/', content=b'{"name": "x", "price": 2}')
show(c, 'POST', '/items/', content=b'{"name": "x", "price": 2}', headers={'content-type': 'text/plain'})
show(c, 'POST', '/items/', content=b'{"name": "x", "price": 2}', headers={'content-type': 'application/vnd.api+json'})
u = {'username': 'bob', 'password': 'secret', 'email': 'a@b'}
show(c, 'PUT', '/items/5?q=x', json={'item': ok, 'user': u, 'importance': 3})
show(c, 'PUT', '/items/x', json={'item': {}, 'user': {**u, 'age': '5'}, 'importance': 0})
show(c, 'PUT', '/items/5', json={'item': ok})
show(c, 'POST', '/embed', json={'item': {'url': 'HTTPS://Example.COM:443/ä?q=1#f', 'name': 'n'}})
show(c, 'POST', '/embed', json={'url': 'https://example.com', 'name': 'n'})
for path in ('/user', '/user2'):
    show(c, 'POST', path, json=u)
    show(c, 'POST', path, json={'username': 'bob', 'password': 'xbobx', 'e-mail': 'a@b', 'age': 3})
    show(c, 'POST', path, json={'username': 'bob', 'password': 5, 'e-mail': 'ab', 'age': -3})
for v in ({'kind': 'cat'}, {'kind': 'dog', 'tricks': ['sit']}, {'kind': 'cow'}, {}, {'kind': 'cat', 'lives': 'many'}):
    show(c, 'POST', '/pet', json=v)
for v in ({'k': 'i', 'v': 1}, {'k': 's', 'v': 'x'}, {'k': 'i', 'v': 'x'}, {'k': 'z'}):
    show(c, 'POST', '/tagged', json=v)
for v in (1, 1.0, 1.5, True, 'x', '1', [1, '2'], {'a': '1'}, ['x'], None, {'a': []}):
    show(c, 'POST', '/smart', json=v)
show(c, 'POST', '/tree', json={'value': 1, 'children': [{'value': 2, 'children': [{'value': 3}]}, {'value': '4'}]})
show(c, 'POST', '/tree', json={'value': 1, 'children': [{'value': 2, 'children': [{'value': 'x'}]}, 5]})
show(c, 'POST', '/page', json={'items': [{'kind': 'cat'}], 'total': 1})
show(c, 'POST', '/page', json={'items': [{'kind': 'dog'}], 'total': None})
show(c, 'POST', '/shapes', json={'p': [1], 'td': {'a': '1', 'z': 1}, 'dc': {'a': 1, 'b': ['q']}, 'names': ['a'], 'm': {'1': [2, 'x']}})
show(c, 'POST', '/shapes', json={'p': [1, 2, 3], 'td': {'a': 'x'}, 'dc': {'b': 1}, 'names': [1], 'm': {'k': [2]}})
for path in ('/temps', '/pair', '/m/unset', '/m/defaults', '/m/none', '/m/include', '/m/exclude', '/m/wrong', '/m/union', '/m/union?cat=1',
             '/m/direct', '/m/direct?how=1', '/m/direct?how=2', '/m/direct?how=3'):
    show(c, 'GET', path)
show(c, 'DELETE', '/none')
for v in (None, 1, 'x', [1, {'a': None}], {'a': 1.5}):
    show(c, 'POST', '/any', json=v)
show(c, 'POST', '/any')
show(c, 'POST', '/raw', content=b'\x00\x01', headers={'content-type': 'application/octet-stream'})
openapi(c)
