"""Alias paths through attributes, items and the dict beside the object (model-fields with from_attributes)."""

from oraclelib import *

a = cs.any_schema()


class GetItem:
    def __init__(self, items):
        self.items = items

    def __getitem__(self, key):
        return self.items[key]


class Raises:
    def __getitem__(self, key):
        raise RuntimeError('getitem')


class Upper(dict):
    """A dict whose own __getitem__ is only used below the first step."""

    def __getitem__(self, key):
        return f'<{key}>'


class Missing(dict):
    def __missing__(self, key):
        return f'missing {key}'

title('attributes')


class O:
    def __init__(self, **kwargs):
        self.__dict__.update(kwargs)

    def __repr__(self):
        return 'O()'


class Property:
    def __init__(self, e):
        self.e = e

    @property
    def x(self):
        raise self.e

    def __repr__(self):
        return 'Property()'


class Quiet(ValueError):
    def __str__(self):
        return ''


class NoStr(ValueError):
    def __str__(self):
        raise RuntimeError('str')


mf = cs.model_field
for path in ['x'], ['x', 'y'], ['x', 'y', 0], ['x', 0]:
    v = SchemaValidator(cs.model_fields_schema({'f': mf(a, validation_alias=path)}, from_attributes=True))
    for x in (
        O(), O(x=1), O(x=O(y=[1])), O(x={'y': 'item'}), O(x=Upper()), O(x=Missing()), O(x=[1, 2]), O(x='str'), O(x=O(y='str')), O(x=GetItem({'y': 1, 0: 2})),
        Property(AttributeError('a')), Property(ValueError('v')), Property(Quiet()), Property(NoStr()), Property(KeyError('k')), O(x=Property(ValueError('v'))),
        (O(), {}), (O(), {'x': 5}), (O(x=1), {'x': {'y': 2}}), (O(x=1), 5), (1, {'x': 1}), (O(x=1), {'x': 'a'}, 3), {'x': [1]},
    ):
        say(f'{path} {show(x)}', v.validate_python, x)

