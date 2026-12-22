"""An application with a database: SQLAlchemy's ORM on a file of SQLite, a session for each request, pages of Jinja2.

It needs sqlalchemy and jinja2 beside the packages of the other programs: compare.py --path DIR ... orm
"""
import os
import tempfile
from contextlib import asynccontextmanager
from datetime import datetime, timezone
from decimal import Decimal
from typing import Annotated

from fastapi import Depends, FastAPI, Form, HTTPException, Query, Request
from fastapi.responses import HTMLResponse, RedirectResponse
from fastapi.templating import Jinja2Templates
from jinja2 import DictLoader, Environment, select_autoescape
from pydantic import BaseModel, ConfigDict, Field, computed_field
from sqlalchemy import CheckConstraint, Column, ForeignKey, Numeric, String, Table, create_engine, event, func, select
from sqlalchemy.exc import IntegrityError
from sqlalchemy.ext.hybrid import hybrid_property
from sqlalchemy.orm import DeclarativeBase, Mapped, Session, mapped_column, relationship, selectinload, sessionmaker

path = os.environ.get('SHOP_DB') or os.path.join(tempfile.mkdtemp(), 'shop.db')
engine = create_engine('sqlite:///' + path, connect_args={'timeout': 30})
Local = sessionmaker(engine, expire_on_commit=False)


@event.listens_for(engine, 'connect')
def pragmas(connection, record):
    connection.execute('PRAGMA foreign_keys=ON')


class Base(DeclarativeBase):
    pass


item_tag = Table('item_tag', Base.metadata, Column('item_id', ForeignKey('item.id', ondelete='CASCADE'), primary_key=True),
                 Column('tag_id', ForeignKey('tag.id'), primary_key=True))


class Owner(Base):
    __tablename__ = 'owner'
    id: Mapped[int] = mapped_column(primary_key=True)
    name: Mapped[str] = mapped_column(String(30), unique=True)
    balance: Mapped[Decimal] = mapped_column(Numeric(10, 2), default=Decimal('0'))
    created: Mapped[datetime] = mapped_column(default=lambda: datetime(2026, 1, 2, 3, 4, 5, 678000))
    items: Mapped[list['Item']] = relationship(back_populates='owner', cascade='all, delete-orphan', order_by='Item.id')
    __table_args__ = (CheckConstraint('balance >= 0', name='not_negative'),)


class Tag(Base):
    __tablename__ = 'tag'
    id: Mapped[int] = mapped_column(primary_key=True)
    word: Mapped[str] = mapped_column(unique=True)


class Item(Base):
    __tablename__ = 'item'
    id: Mapped[int] = mapped_column(primary_key=True)
    title: Mapped[str]
    note: Mapped[str | None]
    price: Mapped[Decimal] = mapped_column(Numeric(10, 2))
    count: Mapped[int] = mapped_column(default=1)
    owner_id: Mapped[int] = mapped_column(ForeignKey('owner.id'))
    owner: Mapped[Owner] = relationship(back_populates='items')
    tags: Mapped[list[Tag]] = relationship(secondary=item_tag, order_by=Tag.word)

    @hybrid_property
    def total(self):
        return self.price * self.count


class FromRow(BaseModel):
    model_config = ConfigDict(from_attributes=True)


class TagOut(FromRow):
    word: str


class ItemIn(BaseModel):
    title: str = Field(min_length=1, max_length=20)
    note: str | None = None
    price: Decimal = Field(gt=0, decimal_places=2)
    count: int = Field(1, ge=0)
    tags: list[str] = []


class ItemOut(FromRow):
    id: int
    title: str
    note: str | None
    price: Decimal
    total: Decimal
    tags: list[TagOut]

    @computed_field
    @property
    def words(self) -> str:
        return ' '.join(t.word for t in self.tags)


class OwnerIn(BaseModel):
    name: str = Field(max_length=30)
    balance: Decimal = Decimal('0')


class OwnerOut(FromRow):
    id: int
    name: str
    balance: Decimal
    created: datetime


class OwnerFull(OwnerOut):
    items: list[ItemOut]


@asynccontextmanager
async def lifespan(app):
    Base.metadata.create_all(engine)
    yield
    engine.dispose()

app = FastAPI(title='Shop', lifespan=lifespan)
pages = Environment(autoescape=select_autoescape(default=True), trim_blocks=True, lstrip_blocks=True, loader=DictLoader({
    'base.html': '<!doctype html>\n<title>{% block title %}Shop{% endblock %}</title>\n{% macro money(x) %}{{ "%.2f"|format(x) }} €{% endmacro %}\n{% block body %}{% endblock %}\n',
    'owner.html': '''{% extends "base.html" %}
{% block title %}{{ owner.name }} - {{ super() }}{% endblock %}
{% block body %}
{% from "base.html" import money %}
<h1>{{ owner.name }}</h1>
{% for item in owner.items if item.count %}
<li class="{{ loop.cycle('odd', 'even') }}">{{ loop.index }}/{{ loop.length }} <a href="{{ url_for('get_item', id=item.id) }}">{{ item.title|title }}</a> {{ money(item.total) }}{% if item.note %} {{ item.note|truncate(12) }}{% endif %}
 {{ item.tags|map(attribute="word")|join(", ") }}</li>
{% else %}
<p>Nothing.</p>
{% endfor %}
{{ owner.items|groupby("count")|map("first")|list|tojson }}
{% endblock %}
'''}))
templates = Jinja2Templates(env=pages)


def session():
    with Local() as s:
        yield s

Db = Annotated[Session, Depends(session)]


@app.exception_handler(IntegrityError)
async def conflict(request, exc):
    from fastapi.responses import JSONResponse
    return JSONResponse({'detail': str(exc.orig)}, 409)


def find(db, cls, id):
    if (row := db.get(cls, id)) is None:
        raise HTTPException(404, f'no {cls.__tablename__} {id}')
    return row


@app.post('/owners', response_model=OwnerOut, status_code=201)
def add_owner(new: OwnerIn, db: Db):
    owner = Owner(**new.model_dump())
    db.add(owner)
    db.commit()
    return owner


@app.get('/owners', response_model=list[OwnerFull])
def owners(db: Db, like: str = '', limit: Annotated[int, Query(le=100)] = 100):
    q = select(Owner).options(selectinload(Owner.items).selectinload(Item.tags)).where(Owner.name.contains(like, autoescape=True)).order_by(Owner.name).limit(limit)
    return db.scalars(q).all()


@app.post('/owners/{id}/items', response_model=ItemOut, status_code=201)
def add_item(id: int, new: ItemIn, db: Db):
    owner = find(db, Owner, id)
    words = {t.word: t for t in db.scalars(select(Tag).where(Tag.word.in_(new.tags)))}
    item = Item(**new.model_dump(exclude={'tags'}), owner=owner, tags=[words.get(w) or Tag(word=w) for w in dict.fromkeys(new.tags)])
    db.add(item)
    db.commit()
    db.refresh(item)
    return item


@app.get('/items/{id}', response_model=ItemOut)
def get_item(id: int, db: Db):
    return find(db, Item, id)


@app.delete('/owners/{id}', status_code=204)
def delete_owner(id: int, db: Db):
    db.delete(find(db, Owner, id))
    db.commit()


@app.post('/transfer')
def transfer(db: Db, source: Annotated[int, Form()], target: Annotated[int, Form()], amount: Annotated[Decimal, Form(gt=0)]):
    # The target gets the money first: only the rollback takes it back when the source has not enough.
    with db.begin():
        # The first statement writes, so that SQLite has the lock of the writer before anything is read.
        db.execute(Owner.__table__.update().where(Owner.id == target).values(balance=Owner.balance + amount))
        db.execute(Owner.__table__.update().where(Owner.id == source).values(balance=Owner.balance - amount))
    return {str(o.id): o.balance for o in db.scalars(select(Owner).where(Owner.id.in_([source, target])).order_by(Owner.id))}


@app.post('/nested/{id}')
def nested(id: int, db: Db):
    owner, kept = find(db, Owner, id), []
    for title in ['one', None, 'three']:
        try:
            with db.begin_nested():
                db.add(Item(title=title, price=1, owner_id=id))
        except IntegrityError as e:
            kept.append(type(e.orig).__name__)
    db.commit()
    return kept + [i.title for i in owner.items]


@app.get('/report')
def report(db: Db):
    worth = func.coalesce(func.sum(Item.total), 0).label('worth')
    q = select(Owner.name, func.count(Item.id).label('n'), worth).outerjoin(Item).group_by(Owner.id).having(func.count(Item.id) >= 0).order_by(worth.desc(), Owner.name)
    rank = func.row_number().over(partition_by=Item.owner_id, order_by=Item.price.desc()).label('rank')
    top = select(Item.title, rank).subquery()
    return {'sql': str(q), 'rows': [dict(r._mapping) for r in db.execute(q)], 'top': db.scalars(select(top.c.title).where(top.c.rank == 1).order_by(top.c.title)).all()}


@app.get('/page/{id}', response_class=HTMLResponse)
def page(id: int, request: Request, db: Db):
    return templates.TemplateResponse(request, 'owner.html', {'owner': find(db, Owner, id)}, headers={'x-page': '1'})


@app.post('/page/{id}')
def rename(id: int, name: Annotated[str, Form()], db: Db):
    find(db, Owner, id).name = name
    db.commit()
    return RedirectResponse(app.url_path_for('page', id=id), 303)


if __name__ == '__main__':
    from common import TestClient, openapi, show
    with TestClient(app) as c:
        for body in [{'name': 'Ann', 'balance': '10.50'}, {'name': 'Bö <b>', 'balance': 3}, {'name': 'Ann'}, {'name': 'x' * 31}, {'name': 'Neg', 'balance': -1}]:
            show(c, 'POST', '/owners', json=body)
        for id, body in [(1, {'title': 'red ball', 'price': '2.50', 'count': 3, 'tags': ['toy', 'round', 'toy']}), (1, {'title': 'book', 'price': 12, 'note': 'a rather long note & more', 'tags': ['paper']}),
                         (2, {'title': 'globe', 'price': '7.25', 'count': 0, 'tags': ['round', 'paper']}), (9, {'title': 'x', 'price': 1}), (1, {'title': '', 'price': '1.234'})]:
            show(c, 'POST', f'/owners/{id}/items', json=body)
        for url in ['/items/1', '/items/77', '/items/x', '/owners', '/owners?like=%25', '/owners?like=n&limit=1', '/owners?limit=101', '/report', '/page/1', '/page/2', '/page/3']:
            show(c, 'GET', url)
        for source, target, amount in [(1, 2, '4.25'), (1, 2, '100'), (2, 1, '-1'), (2, 1, '7.25')]:
            show(c, 'POST', '/transfer', data={'source': source, 'target': target, 'amount': amount})
            show(c, 'GET', '/owners?like=zz')
        show(c, 'POST', '/nested/2')
        show(c, 'POST', '/page/2', data={'name': 'Bo'})
        show(c, 'POST', '/page/2', data={'name': 'Ann'})
        show(c, 'DELETE', '/owners/1')
        show(c, 'DELETE', '/owners/1')
        show(c, 'GET', '/owners')
        show(c, 'GET', '/report')
        openapi(c)
        print(engine.pool.status(), datetime.now(timezone.utc).tzinfo)
