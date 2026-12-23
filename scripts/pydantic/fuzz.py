"""Compares pydantic_core of orochi with the original on random schemas and inputs.

    python3.14 -I -B scripts/pydantic/fuzz.py --site DIR --python BINARY [--seed N] [--cases N] [--types int,str,...] [--show N]

DIR holds the original pydantic_core and typing_extensions. The seed of a case is printed with its difference; --seed S --cases 1 makes the
case again. The first differences of every kind are reduced to small ones and printed as a program. A case where the original panics is left out.
"""

import argparse
import collections
import json
import os
import pathlib
import queue
import random
import re
import subprocess
import sys
import tempfile
import threading
import time

HERE = pathlib.Path(__file__).resolve().parent
TESTDATA = HERE.parents[1] / 'internal/pydantic/testdata'


class X(str):
    """An expression that stands in the program as it is."""

    __slots__ = ()


def src(v):
    if isinstance(v, X):
        return str(v)
    if isinstance(v, dict):
        return '{' + ', '.join(f'{src(k)}: {src(x)}' for k, x in v.items()) + '}'
    if isinstance(v, list):
        return '[' + ', '.join(map(src, v)) + ']'
    if isinstance(v, tuple):
        return '(' + ', '.join(map(src, v)) + (',)' if len(v) == 1 else ')')
    if isinstance(v, float) and (v != v or v in (float('inf'), float('-inf'))):
        return f"float('{v}')"
    return repr(v)


SCALARS = 'any none bool int float decimal fraction complex str bytes date time datetime timedelta literal enum is-instance is-subclass callable uuid url multi-host-url missing-sentinel ellipsis function-plain'.split()
NESTED = 'list deque tuple set frozenset generator dict ordered-dict counter default nullable union tagged-union chain lax-or-strict json-or-python typed-dict model dataclass named-tuple arguments arguments-v3 call custom-error json definitions function-before function-after function-wrap'.split()
NAMES = ['a', 'b', 'c']
METHODS = ['validate_python', 'validate_json', 'validate_strings', 'validate_assignment', 'isinstance_python', 'serialize']


class Maker:
    """Makes the case of one seed."""

    def __init__(self, seed, types, only=None, texts=0.1):
        self.texts = texts
        self.only = only
        self.r = random.Random(seed)
        self.types = types
        self.refs = []

    def some(self, p):
        return self.r.random() < p

    def pick(self, *values):
        return self.r.choice(values)

    def options(self, d, p=0.25, **choices):
        for k, values in choices.items():
            if self.some(p):
                d[k] = self.r.choice(values)
        return d

    # Schemas

    def schema(self, depth):
        nested = [t for t in NESTED if t in self.types]
        scalars = [t for t in SCALARS if t in self.types] or ['int']
        if self.refs and self.some(0.3):
            return {'type': 'definition-ref', 'schema_ref': self.r.choice(self.refs)}
        t = self.r.choice(nested if nested and depth > 0 and self.some(0.7) else scalars)
        s = {'type': t}
        getattr(self, 'make_' + t.replace('-', '_'))(s, depth - 1)
        if t not in ('any', 'none', 'function-plain', 'function-wrap', 'function-before', 'function-after', 'callable', 'definitions', 'missing-sentinel', 'ellipsis', 'is-instance', 'is-subclass', 'arguments', 'arguments-v3', 'call', 'custom-error', 'json', 'chain', 'json-or-python', 'named-tuple', 'literal', 'generator'):
            self.options(s, 0.12, strict=[True, False])
        if self.some(0.1) and self.only != 'validate':
            s['serialization'] = self.serialization(depth - 1)
        if self.some(0.01):
            self.spoil(s)
        return s

    def spoil(self, s):
        k = self.r.choice(list(s))
        if self.some(0.4) and len(s) > 1:
            del s[k]
        else:
            s[k] = self.pick(None, 'x', -1, [], {}, X('int'))

    def serialization(self, depth):
        t = self.pick('function-plain', 'function-wrap', 'format', 'to-string')
        s = {'type': t}
        if t == 'format':
            s['formatting_string'] = self.pick('', '>5', '0.2f', 'x')
        elif t.startswith('function'):
            s['function'] = X(self.pick('same', 'to_text', 'twice', 's_unexpected', 'value_error', 'omit') if t == 'function-plain' else self.pick('w_call', 'w_never', 'w_twice'))
            if t == 'function-plain' and self.some(0.3):
                s |= {'function': X('s_mode'), 'info_arg': True}
            if self.some(0.2):
                # Without references: a function that serializes its result by itself never ends.
                refs, self.refs = self.refs, []
                s['return_schema'] = self.schema(min(depth, 0))
                self.refs = refs
        return self.options(s, 0.4, when_used=['always', 'unless-none', 'json', 'json-unless-none'])

    def make_any(self, s, d): ...

    make_none = make_bool = make_complex = make_callable = make_any

    def make_missing_sentinel(self, s, d): ...

    make_ellipsis = make_missing_sentinel

    def bounds(self, s, values):
        self.options(s, 0.15, gt=values, ge=values, lt=values, le=values)

    def make_int(self, s, d):
        self.bounds(s, [0, 1, 5, -3, 10**20])
        self.options(s, 0.1, multiple_of=[2, 3, 10**19])

    def make_float(self, s, d):
        self.bounds(s, [0.0, 1.5, 1, -3.25, 1e300])
        self.options(s, 0.15, multiple_of=[0.5, 0.1, 3.0], allow_inf_nan=[True, False])

    def make_decimal(self, s, d):
        self.bounds(s, [X("Decimal('0')"), X("Decimal('1.5')"), X("Decimal('-3')")])
        self.options(s, 0.15, multiple_of=[X("Decimal('0.5')"), X("Decimal('0.01')")], allow_inf_nan=[True, False], max_digits=[1, 3, 5], decimal_places=[0, 1, 2])

    def make_fraction(self, s, d):
        self.bounds(s, [X('Fraction(0)'), X('Fraction(1, 3)'), X('Fraction(5)')])
        self.options(s, 0.1, multiple_of=[X('Fraction(1, 2)')])

    def make_str(self, s, d):
        self.options(s, 0.15, min_length=[0, 1, 2, 3], max_length=[0, 1, 3, 5], pattern=['^a', r'\d+', r'^\w{2,}$', '(?i)AB', 'é', '[a-c]$'], strip_whitespace=[True, False], to_lower=[True], to_upper=[True], ascii_only=[True, False], regex_engine=['rust-regex', 'python-re'], coerce_numbers_to_str=[True, False])
        if 'pattern' in s and self.some(self.texts * 2):
            s['pattern'] = self.pattern()

    def make_bytes(self, s, d):
        self.options(s, 0.2, min_length=[0, 1, 3], max_length=[0, 1, 3])

    def times(self, s, values):
        self.bounds(s, [X(v) for v in values])

    def make_date(self, s, d):
        self.times(s, ['date(2020, 1, 1)', 'date(1970, 1, 1)', 'date(2030, 12, 31)'])

    def make_time(self, s, d):
        self.times(s, ['time(12)', 'time(0, 0, 1)', 'time(12, tzinfo=timezone.utc)'])
        self.options(s, 0.15, tz_constraint=['aware', 'naive', 0, 3600], microseconds_precision=['truncate', 'error'])

    def make_datetime(self, s, d):
        self.times(s, ['datetime(2020, 1, 1)', 'datetime(1970, 1, 1, tzinfo=timezone.utc)', 'datetime(2030, 1, 1, 12)'])
        self.options(s, 0.15, tz_constraint=['aware', 'naive', 0, -3600], microseconds_precision=['truncate', 'error'])

    def make_timedelta(self, s, d):
        self.times(s, ['timedelta(0)', 'timedelta(days=1)', 'timedelta(seconds=-5)'])
        self.options(s, 0.15, multiple_of=[X('timedelta(seconds=5)'), X('timedelta(milliseconds=100)')], microseconds_precision=['truncate', 'error'])

    def make_literal(self, s, d):
        s['expected'] = self.r.sample([1, 'a', True, False, None, 'b', b'a', X('Color.red'), X('Number.one'), 0, 1.5, '1'], self.r.randint(1, 4))

    def make_enum(self, s, d):
        name, members, sub = self.pick(('Color', ['red', 'one', 'half'], None), ('Number', ['one', 'two'], 'int'), ('Word', ['a', 'b'], 'str'))
        s |= {'cls': X(name), 'members': [X(f'{name}.{m}') for m in members]}
        if sub and self.some(0.8):
            s['sub_type'] = sub
        if self.some(0.1):
            s['missing'] = X(self.pick('same', 'value_error', 'to_text'))

    def make_is_instance(self, s, d):
        s['cls'] = X(self.pick('int', 'str', 'A', 'D', '(int, str)', 'Color'))
        self.options(s, 0.2, cls_repr=['Name'])

    def make_is_subclass(self, s, d):
        s['cls'] = X(self.pick('int', 'A', 'Exception'))
        self.options(s, 0.2, cls_repr=['Name'])

    def make_uuid(self, s, d):
        self.options(s, 0.3, version=[1, 3, 4, 5, 7])

    def make_url(self, s, d):
        self.options(s, 0.15, max_length=[10, 20], allowed_schemes=[['http', 'https'], ['redis']], host_required=[True, False], default_host=['localhost'], default_port=[80, 1234], default_path=['/x'], preserve_empty_path=[True, False])

    make_multi_host_url = make_url

    def info(self, s, name):
        s['function'] = {'type': 'no-info', 'function': X(name)}
        if self.some(0.3):
            s['function'] = {'type': 'with-info', 'function': X(self.pick(name, 'tell') if not name.startswith('w_') else name)}

    def make_function_plain(self, s, d):
        self.info(s, self.pick('same', 'to_text', 'twice', 'value_error', 'assertion', 'custom', 'known', 'omit', 'use_default', 'type_error', 'odd'))

    def make_function_before(self, s, d):
        self.make_function_plain(s, d)
        s['schema'] = self.schema(d)

    make_function_after = make_function_before

    def make_function_wrap(self, s, d):
        self.info(s, self.pick('w_call', 'w_catch', 'w_twice', 'w_loc', 'w_never'))
        s['schema'] = self.schema(d)

    def lengths(self, s):
        self.options(s, 0.15, min_length=[0, 1, 2], max_length=[0, 1, 2, 3], fail_fast=[True, False])

    def make_list(self, s, d):
        if self.some(0.9):
            s['items_schema'] = self.schema(d)
        self.lengths(s)
        self.filters(s, False)

    make_deque = make_set = make_frozenset = make_list

    def make_generator(self, s, d):
        s['items_schema'] = self.schema(d)
        self.options(s, 0.2, min_length=[0, 1, 2], max_length=[1, 2])

    def make_tuple(self, s, d):
        n = self.r.randint(0, 3)
        s['items_schema'] = [self.schema(d) for _ in range(n)]
        if n and self.some(0.5):
            s['variadic_item_index'] = self.r.randrange(n)
        self.lengths(s)

    def make_dict(self, s, d):
        if self.some(0.9):
            s['keys_schema'] = self.schema(0)
            s['values_schema'] = self.schema(d)
        self.lengths(s)
        self.filters(s, True)

    make_ordered_dict = make_dict

    def make_counter(self, s, d):
        s['keys_schema'] = self.schema(0)
        s['values_schema'] = {'type': 'int'}
        self.lengths(s)

    def make_default(self, s, d):
        s['schema'] = self.schema(d)
        if self.some(0.2):
            s['default_factory'] = X('make_list')
        elif self.some(0.1):
            s |= {'default_factory': X('from_data'), 'default_factory_takes_data': True}
        else:
            s['default'] = self.value(s['schema'], 1)
        self.options(s, 0.2, on_error=['raise', 'omit', 'default'], validate_default=[True, False], copy_default=[True, False])

    def make_nullable(self, s, d):
        s['schema'] = self.schema(d)

    def custom_error(self, s):
        if self.some(0.1):
            s['custom_error_type'] = 'own'
            s['custom_error_message'] = 'own {x}'
            s['custom_error_context'] = {'x': 'text'}

    def make_union(self, s, d):
        s['choices'] = [self.schema(d) for _ in range(self.r.randint(1, 4))]
        if self.some(0.1):
            s['choices'][0] = (s['choices'][0], 'label')
        self.options(s, 0.25, mode=['smart', 'left_to_right'], auto_collapse=[False])
        self.custom_error(s)

    def make_tagged_union(self, s, d):
        s['choices'] = {}
        for tag in self.r.sample(['x', 'y', 1], self.r.randint(1, 3)):
            choice = {'type': 'typed-dict'}
            self.make_typed_dict(choice, d)
            choice['fields'] = {'kind': {'type': 'typed-dict-field', 'schema': {'type': 'literal', 'expected': [tag]}}} | choice['fields']
            s['choices'][tag] = choice
        s['discriminator'] = self.pick('kind', 'kind', ['kind'], [['other'], ['kind']], X('kind_of'))
        self.options(s, 0.1, from_attributes=[True, False])
        self.custom_error(s)

    def make_chain(self, s, d):
        s['steps'] = [self.schema(d) for _ in range(self.r.randint(1, 3))]

    def make_lax_or_strict(self, s, d):
        s |= {'lax_schema': self.schema(d), 'strict_schema': self.schema(d)}

    def make_json_or_python(self, s, d):
        s |= {'json_schema': self.schema(d), 'python_schema': self.schema(d)}

    def make_custom_error(self, s, d):
        s |= {'schema': self.schema(d), 'custom_error_type': self.pick('own', 'less_than'), 'custom_error_context': {'x': 1, 'lt': 2}}
        if s['custom_error_type'] == 'own':
            s['custom_error_message'] = 'own {x}'

    def make_json(self, s, d):
        if self.some(0.8):
            s['schema'] = self.schema(d)

    def alias(self, d, *keys, p=0.2):
        for k in keys:
            if self.some(p):
                d[k] = 'A' if k == 'serialization_alias' else self.pick('A', 'B', ['A', 'x'], ['A', 0], [['A'], ['B', 1]])
        return d

    def field(self, t, d, *keys):
        f = {'type': t, 'schema': self.schema(d)}
        self.alias(f, *keys)
        if 'serialization_alias' in keys:
            self.options(f, 0.08, serialization_exclude=[True], serialization_exclude_if=[X('is_none')])
        return f

    def computed(self, s, d):
        if self.some(0.12):
            s['computed_fields'] = [self.options({'type': 'computed-field', 'property_name': n, 'return_schema': self.schema(min(d, 1))}, 0.2, alias=['P'], serialization_exclude_if=[X('is_none')]) for n in self.r.sample(['total', 'nothing', 'broken', 'a'], self.r.randint(1, 2))]

    def filters(self, s, for_dict):
        if self.some(0.06) and self.only != 'validate':
            keys = [X("{'a'}"), X("{'k', 'b'}"), X('{1}')] if for_dict else [X('{0}'), X('{1, 2}'), X('{-1}')]
            s['serialization'] = self.options({'type': 'include-exclude-dict' if for_dict else 'include-exclude-sequence'}, 0.6, include=keys, exclude=keys)

    def make_typed_dict(self, s, d):
        s['fields'] = {n: self.options(self.field('typed-dict-field', d, 'validation_alias', 'serialization_alias'), 0.3, required=[True, False]) for n in NAMES[: self.r.randint(0, 3)]}
        for f in s['fields'].values():
            if f['schema'].get('type') == 'default' and f.get('required'):
                del f['required']
        self.options(s, 0.2, total=[False], extra_behavior=['allow', 'forbid', 'ignore'])
        if s.get('extra_behavior') == 'allow' and self.some(0.4):
            s['extras_schema'] = self.schema(d)
        self.computed(s, d)

    def make_model(self, s, d):
        s['cls'] = X(self.pick('A', 'B'))
        self.options(s, 0.12, revalidate_instances=['always', 'never', 'subclass-instances'], frozen=[True], extra_behavior=['allow', 'forbid'])
        if self.some(0.15):
            s |= {'root_model': True, 'schema': self.schema(d)}
            return
        fields = {n: self.options(self.field('model-field', d, 'validation_alias', 'serialization_alias'), 0.05, frozen=[True]) for n in NAMES[: self.r.randint(0, 3)]}
        s['schema'] = inner = {'type': 'model-fields', 'fields': fields}
        self.options(inner, 0.15, extra_behavior=['allow', 'forbid', 'ignore'], from_attributes=[True, False], strict=[True, False])
        if inner.get('extra_behavior') == 'allow' and self.some(0.4):
            inner['extras_schema'] = self.schema(d)
        self.computed(inner, d)
        if self.some(0.2):
            s['config'] = self.config()

    def make_dataclass(self, s, d):
        s |= {'cls': X('D'), 'fields': NAMES}
        fields = [self.options({'type': 'dataclass-field', 'name': n, **self.field('dataclass-field', d, 'validation_alias', 'serialization_alias')}, 0.1, kw_only=[True, False], frozen=[True]) for n in NAMES]
        s['schema'] = self.options({'type': 'dataclass-args', 'dataclass_name': 'D', 'fields': fields}, 0.2, extra_behavior=['allow', 'forbid', 'ignore'])
        self.computed(s['schema'], d)
        self.options(s, 0.12, revalidate_instances=['always', 'never', 'subclass-instances'], frozen=[True])

    def make_named_tuple(self, s, d):
        s |= {'cls': X('N'), 'fields': [self.field('named-tuple-field', d, 'validation_alias') | {'name': n} for n in NAMES]}

    def make_arguments(self, s, d):
        modes = sorted((self.pick('positional_only', 'positional_or_keyword', 'positional_or_keyword', 'keyword_only') for _ in range(self.r.randint(0, 3))), key=['positional_only', 'positional_or_keyword', 'keyword_only'].index)
        s['arguments_schema'] = []
        for n, mode in zip(NAMES, modes):
            p = {'name': n, 'mode': mode, 'schema': self.schema(d)}
            s['arguments_schema'].append(self.alias(p, 'alias') if mode != 'positional_only' else p)
        if self.some(0.3):
            s['var_args_schema'] = self.schema(d)
        if self.some(0.3):
            s['var_kwargs_schema'] = self.schema(d)
        self.options(s, 0.15, validate_by_name=[True], validate_by_alias=[True])

    def make_arguments_v3(self, s, d):
        self.make_arguments(s, d)
        for k, name, mode in ('var_args_schema', 'args', 'var_args'), ('var_kwargs_schema', 'kwargs', 'var_kwargs_uniform'):
            if k in s:
                p = {'name': name, 'mode': mode, 'schema': s.pop(k)}
                at = len(s['arguments_schema'])
                if mode == 'var_args':
                    at = next((i for i, x in enumerate(s['arguments_schema']) if x['mode'] == 'keyword_only'), at)
                s['arguments_schema'].insert(at, p)
        self.options(s, 0.15, extra_behavior=['forbid', 'ignore'])

    def make_call(self, s, d):
        s['arguments_schema'] = a = {'type': 'arguments'}
        self.make_arguments(a, d)
        s['function'] = X('called')
        if self.some(0.3):
            s['return_schema'] = self.schema(d)

    def make_definitions(self, s, d):
        name = f'r{len(self.refs)}'
        self.refs.append(name)
        body = self.schema(max(d, 1))
        self.refs.remove(name)
        if body.get('type') in ('definition-ref', 'definitions'):
            body = {'type': 'list', 'items_schema': body}
        self.refs.append(name)
        s['schema'] = self.schema(d) if self.some(0.5) else {'type': 'definition-ref', 'schema_ref': name}
        self.refs.remove(name)
        self.defs = getattr(self, 'defs', {}) | {name: body}
        s['definitions'] = [body | {'ref': name}]

    def config(self):
        return self.options({}, 0.06, title=['T'], strict=[True], extra_fields_behavior=['allow', 'forbid'], typed_dict_total=[False], from_attributes=[True], loc_by_alias=[False], revalidate_instances=['always', 'subclass-instances'], validate_default=[True], str_max_length=[3], str_min_length=[2], str_strip_whitespace=[True], str_to_lower=[True], str_to_upper=[True], allow_inf_nan=[False], ser_json_timedelta=['iso8601', 'float'], ser_json_temporal=['seconds', 'milliseconds'], ser_json_bytes=['base64', 'hex'], ser_json_inf_nan=['constants', 'strings', 'null'], val_json_bytes=['base64', 'hex'], hide_input_in_errors=[True], coerce_numbers_to_str=[True], regex_engine=['python-re'], validate_by_alias=[True], validate_by_name=[True], serialize_by_alias=[True], polymorphic_serialization=[True], url_preserve_empty_path=[True])

    # Inputs

    ANY = [None, True, False, 0, 1, -1, 2, 5, 10**20, 0.0, 1.0, 1.5, -3.25, float('nan'), float('inf'), '', 'a', 'b', ' ab ', '1', '1.5', 'true', 'é', '\U0001f600', b'a', b'\xff', b'', [], [1], [1, 'a'], (), (1, 2), {}, {'a': 1}, {'b': 2, 'a': 'x'}, X('{1}'), X("frozenset(['a'])"), X("Decimal('1.5')"), X('date(2020, 1, 2)'), X('int'), X('Color.red'), X('Number.one'), X("Attributes(a=1, kind='x')"), X('new(A, a=1)'), X('new(SubA, a=1, b=2)'), X('D(1, 2)'), X('SubD(1)'), X('N(1, 2)'), X('ArgsKwargs((1,), {})'), X('object'), X('deque([1])'), X('Fraction(1, 2)'), X('...'), X('1j')]
    VALUES = {
        'none': [None],
        'bool': [True, False, 0, 1, 'yes', 'off', 'T', 1.0],
        'int': [0, 1, 2, 3, 5, 6, -4, 10**20, 2**63, -(2**63) - 1, '12', ' 7 ', '1_000', '1.0', 3.0, 3.5, '٣', X("Decimal('4')"), X('Number.two'), '-0', '+5'],
        'float': [0.0, 1.5, 2, -3.25, 1e300, '1e5', 'nan', '-inf', ' 2.5 ', 1e-320, X("Decimal('0.1')"), 0.1 + 0.2],
        'decimal': [X("Decimal('1.50')"), X("Decimal('NaN')"), X("Decimal('123.456')"), '0.01', '1e3', 2, 1.1, ' 5 ', 'x', X("Decimal('-0')")],
        'fraction': [X('Fraction(1, 3)'), '1/3', 1, 0.5, '2.5', 'x', '1/0', X("Decimal('0.5')")],
        'complex': [X('1+2j'), '1+2j', 1, 1.5, 'j', 'x', '(1+2j)'],
        'str': ['', 'a', 'ab', 'abc', 'abcdef', ' Ab ', 'É', '12', '\U0001f600x', b'ab', b'\xff', 5, X('Word.a'), X("bytearray(b'q')")],
        'bytes': [b'', b'ab', b'\xff\x00', 'ab', 'YWI=', '6162', X("bytearray(b'abcd')")],
        'date': [X('date(2020, 1, 2)'), X('datetime(2020, 1, 2)'), X('datetime(2020, 1, 2, 3)'), '2020-01-02', '2020-01-02T00:00:00', 1577836800, 0, '0', '2020-13-01', '20200102', 1577836800000],
        'time': [X('time(12, 30)'), X('time(1, 2, 3, 4, tzinfo=timezone.utc)'), '12:30', '12:30:01.123456789Z', '12:30+05:30', 3600, 0.5, '25:00', 86400],
        'datetime': [X('datetime(2020, 1, 2, 3, 4)'), X('datetime(2020, 1, 2, tzinfo=timezone(timedelta(hours=2)))'), X('date(2020, 1, 2)'), '2020-01-02T03:04:05', '2020-01-02 03:04:05.1234567+01:00', '2020-01-02T03:04Z', 1577836800.5, '1577836800000', '2020-02-30T00:00', 0, -1],
        'timedelta': [X('timedelta(seconds=10)'), X('timedelta(days=-1, microseconds=5)'), 'P1DT2H', '-PT5.5S', '1 day, 02:03:04', '01:02:03.000001', 5, -2.5, 'P1Y', 'x', 10**15],
        'enum': ['red', 1, 0.5, 2, 'a', 'c', X('Color.one'), X('Number.two'), X('Word.b'), '1'],
        'uuid': ['12345678-1234-4234-8234-123456789012', X("UUID('12345678-1234-1234-8234-123456789012')"), '12345678123412348234123456789012', 'urn:uuid:12345678-1234-7234-8234-123456789012', b'1' * 16, '1234', '{12345678-1234-5234-8234-123456789012}'],
        'url': ['http://example.com', 'https://user:pw@example.com:8080/a/b?x=1&y=2#f', 'redis://localhost/1', 'http://EXAMPLE.com/é', 'http://münchen.de', 'http://1.2.3', 'http://[::1]:80/', 'mailto:a@b', 'x', '', 'http://a b', 'file:///etc', 'HTTP:example.com', X("Url('http://q.com/')")],
        'multi-host-url': ['http://a.com:1,b.com:2/x', 'postgres://u:p@h1,u2@h2:5/db', 'redis://', 'http://a,', X("MultiHostUrl('http://a,b/')"), 'x'],
        'is-subclass': [X('int'), X('bool'), X('SubA'), X('ValueError')],
        'callable': [X('len'), X('int')],
        'ellipsis': [X('...')],
    }

    def value(self, s, depth=4):
        """An input for the schema s: right in most of its parts."""
        if self.some(0.08) or depth < 0:
            return self.r.choice(self.ANY)
        try:
            t = s.get('type')
            name = 'value_' + str(t).replace('-', '_')
            if hasattr(self, name):
                return getattr(self, name)(s, depth - 1)
            v = self.r.choice(self.VALUES.get(t, self.ANY))
            if type(v) in (str, bytes) and self.some(self.texts):
                return self.changed(v)
            if type(v) in (int, float) and self.some(self.texts):
                return self.number()
            return v
        except (AttributeError, IndexError, KeyError, TypeError, ValueError):
            return self.r.choice(self.ANY)  # spoil() has made a schema of another shape

    # What texts of numbers, times, URLs and so on are made of.
    PIECES = [*'0123456789' * 2, *'-+.:/eETZzPYMDWHSjJ_ ,@?#%&=[]()\\"\'xX', '\t', '\n', '\x00', '\x1c', '\x7f', '\x85', '\xa0', '\u2003', '\u0663', '\uff11', '\xe9', '\u0130', '\xdf', '\u200d', '\U0001f600', '00', '99', '60', '24', '1e5', 'inf', 'nan', '%41', '%zz', '..', '//', 'xn--', '::', '0x', '9' * 20]

    def changed(self, v):
        """v with one to three small changes."""
        text = v.decode('latin-1') if isinstance(v, bytes) else v
        for _ in range(self.r.randint(1, 3)):
            i = self.r.randint(0, len(text))
            text = text[:i] + self.pick('', self.r.choice(self.PIECES), self.r.choice(self.PIECES)) + text[i + self.pick(0, 1, 1, 2) :]
        return text.encode('utf-8') if isinstance(v, bytes) else text

    def number(self):
        kind = self.r.random()
        if kind < 0.4:
            return self.r.randint(-(10 ** self.r.randint(1, 25)), 10 ** self.r.randint(1, 25))
        if kind < 0.7:
            return self.r.uniform(-1, 1) * 10.0 ** self.r.randint(-20, 25)
        return round(self.r.uniform(-(10 ** self.r.randint(1, 12)), 10 ** self.r.randint(1, 12)), self.r.randint(0, 9))

    def pattern(self):
        """A regular expression that both engines or one of them may refuse."""
        atoms = ['a', 'b', '1', '.', r'\d', r'\w', r'\s', r'\W', '[a-c]', '[^a]', r'[\d_]', 'é', r'\.', r'\b', '^', '$', r'\pL', r'\p{Lu}', '(?i)', '(?=a)', r'\1', '[[:alpha:]]', r'\x41', r'\u00e9', r'\Z', r'\z', r'\A', '[a&&b]', '{', ']']
        return ''.join(self.pick('{}', '{}', '({})', '(?:{})?', '{}+', '{}*', '{}{{1,2}}', '{}|', '(?P<n>{})').format(self.r.choice(atoms)) for _ in range(self.r.randint(1, 5)))

    def value_literal(self, s, d):
        e = s.get('expected')
        return self.r.choice(e) if isinstance(e, list) and e and self.some(0.8) else self.r.choice(self.ANY)

    def inner(self, s, d):
        return self.value(s.get('schema') or {}, d)

    value_default = value_custom_error = value_function_before = value_function_after = value_function_wrap = inner

    def value_nullable(self, s, d):
        return None if self.some(0.3) else self.inner(s, d)

    def value_definitions(self, s, d):
        return self.inner(s, d)

    def value_definition_ref(self, s, d):
        return self.value(getattr(self, 'defs', {}).get(s.get('schema_ref'), {}), d - 1)

    def value_list(self, s, d):
        items = [self.value(s.get('items_schema') or {}, d) for _ in range(self.r.randint(0, 3))]
        kind = self.r.random()
        if kind < 0.75:
            return items
        if kind < 0.85:
            return tuple(items)
        if kind < 0.9:
            return X(f'deque({src(items)})')
        return X(f'Once({src(items)})') if kind < 0.95 else X(f'dict.fromkeys({src([1, 2])}).keys()')

    value_deque = value_generator = value_set = value_frozenset = value_list

    def value_tuple(self, s, d):
        items = s.get('items_schema')
        items = [self.value(x, d) for x in items] if isinstance(items, list) else []
        at = s.get('variadic_item_index')
        if isinstance(at, int) and 0 <= at < len(items):
            items[at : at + 1] = [self.value(s['items_schema'][at], d) for _ in range(self.r.randint(0, 3))]
        if self.some(0.1):
            items.append(1)
        elif self.some(0.1) and items:
            items.pop()
        return items if self.some(0.4) else tuple(items)

    def value_dict(self, s, d):
        out = {}
        for _ in range(self.r.randint(0, 3)):
            k = self.value(s.get('keys_schema') or {}, 0)
            out[k if isinstance(k, X) or isinstance(k, (str, int, bytes)) else 'k'] = self.value(s.get('values_schema') or {}, d)
        return self.unhashable(out)

    def unhashable(self, d):
        return {k: v for k, v in d.items() if not (isinstance(k, X) and re.search(r'^\{|deque|new\(|D\(|bytearray|Once|dict\.', k))}

    value_ordered_dict = value_dict

    def value_counter(self, s, d):
        v = self.value_dict(s, d)
        return X(f'Counter({src(v)})') if self.some(0.3) else v

    def value_union(self, s, d):
        c = s.get('choices')
        c = self.r.choice(c) if isinstance(c, list) and c else {}
        return self.value(c[0] if isinstance(c, tuple) else c, d)

    def value_tagged_union(self, s, d):
        c = s.get('choices')
        if not isinstance(c, dict) or not c:
            return {}
        tag = self.r.choice(list(c))
        v = self.value(c[tag], d) if isinstance(c[tag], dict) else {}
        if isinstance(v, dict) and self.some(0.9):
            v['kind'] = tag
        return v

    def value_chain(self, s, d):
        return self.value((s.get('steps') or [{}])[0], d)

    def value_lax_or_strict(self, s, d):
        return self.value(s.get(self.pick('lax_schema', 'strict_schema')) or {}, d)

    def value_json_or_python(self, s, d):
        return self.value(s.get(self.pick('json_schema', 'python_schema')) or {}, d)

    def value_json(self, s, d):
        t = self.json(self.inner(s, d))
        return t if self.some(0.7) else t.encode('utf-8', 'surrogatepass')

    def value_fields(self, fields, d):
        out = {}
        for n, f in fields:
            if self.some(0.1):
                continue
            v = self.value(f.get('schema') or {}, d)
            alias = f.get('validation_alias', f.get('alias'))
            if alias is None or self.some(0.15):
                out[n] = v
            elif isinstance(alias, str):
                out[alias] = v
            elif isinstance(alias, list):
                path = alias[0] if isinstance(alias[0], list) else alias
                if len(path) == 1:
                    out[path[0]] = v
                else:
                    out[path[0]] = {path[1]: v} if isinstance(path[1], str) else [v, v]
        if self.some(0.15):
            out['z'] = self.r.choice(self.ANY)
        return out

    def value_typed_dict(self, s, d):
        f = s.get('fields')
        return self.value_fields(f.items(), d) if isinstance(f, dict) else {}

    value_model_fields = value_typed_dict

    def value_model(self, s, d):
        v = self.value(s.get('schema') or {}, d + 1)
        if s.get('root_model'):
            return X(f'new({s.get("cls")}, root={src(v)})') if self.some(0.2) else v
        if isinstance(v, dict) and all(isinstance(k, str) and k.isidentifier() for k in v) and self.some(0.3):
            words = ''.join(f', {k}={src(x)}' for k, x in v.items())
            return X(self.pick(f'new({s.get("cls")}{words})', f'new(SubA{words})', f'Attributes({words[2:]})'))
        return v

    def value_dataclass(self, s, d):
        f = (s.get('schema') or {}).get('fields')
        v = self.value_fields([(x.get('name'), x) for x in f], d) if isinstance(f, list) else {}
        kind = self.r.random()
        if kind < 0.6:
            return v
        if kind < 0.75:
            return X(f'ArgsKwargs({src(tuple(v.values()))})')
        return X(f'{self.pick("D", "SubD")}({", ".join(map(src, list(v.values())[:3]))})')

    def value_named_tuple(self, s, d):
        v = self.value_fields([(x.get('name'), x) for x in s.get('fields') or [] if isinstance(x, dict)], d)
        return self.pick(v, list(v.values()), X(f'ArgsKwargs((), {src({str(k): x for k, x in v.items()})})'))

    def value_arguments(self, s, d):
        args, kwargs = [], {}
        for p in s.get('arguments_schema') or []:
            v = self.value(p.get('schema') or {}, d)
            mode = p.get('mode')
            if self.some(0.08):
                continue
            if mode == 'var_args':
                args.append(v)
            elif mode == 'var_kwargs_uniform':
                kwargs['more'] = v
            elif mode == 'positional_only' or (mode != 'keyword_only' and self.some(0.5) and not kwargs):
                args.append(v)
            else:
                kwargs[p['alias'] if isinstance(p.get('alias'), str) and self.some(0.8) else p['name']] = v
        if 'var_args_schema' in s and self.some(0.5):
            args.append(self.value(s['var_args_schema'], d))
        if 'var_kwargs_schema' in s and self.some(0.5):
            kwargs['more'] = self.value(s['var_kwargs_schema'], d)
        kind = self.r.random()
        if kind < 0.6:
            return X(f'ArgsKwargs({src(tuple(args))}, {src(kwargs)})')
        return kwargs if kind < 0.8 else tuple(args)

    value_arguments_v3 = value_arguments

    def value_call(self, s, d):
        return self.value(s.get('arguments_schema') or {}, d + 1)

    def json(self, v):
        """The JSON text of a value; expressions become text."""

        def plain(v):
            if isinstance(v, X):
                m = re.search(r"'([^']*)'", v)
                return m[1] if m else 1
            if isinstance(v, bytes):
                return v.decode('latin-1')
            if isinstance(v, dict):
                return {k if isinstance(k, str) and not isinstance(k, X) else str(plain(k)): plain(x) for k, x in v.items()}
            if isinstance(v, (list, tuple)):
                return [plain(x) for x in v]
            return v

        t = json.dumps(plain(v), ensure_ascii=self.some(0.5), indent=self.pick(None, None, 1))
        if self.some(max(0.05, self.texts / 2)) and t:
            i = self.r.randrange(len(t))
            t = self.pick(t[:i], t[:i] + self.pick(',', '"', '\\', '0', '}', '\n', '\\u12', '\\ud800', '-', '1e', '\x01', ' ', ':', '[' * 5) + t[i:], t[:i] + t[i + 1 :])
        return t

    def strings(self, v):
        if isinstance(v, dict) and not isinstance(v, X):
            return {str(k): self.strings(x) for k, x in v.items()}
        if isinstance(v, X):
            m = re.search(r"'([^']*)'", v)
            return m[1] if m else '1'
        return v.decode('latin-1') if isinstance(v, bytes) else str(v)

    def filter(self, depth):
        """An include or exclude argument."""
        keys = self.r.sample(['a', 'b', 'c', 'z', 'total', 'P', '__all__', 0, 1, -1, 'kind', 'k'], self.r.randint(0, 4))
        if self.some(0.4) or depth == 0:
            return X('{' + ', '.join(map(repr, keys)) + '}') if keys else X('set()')
        return {k: self.filter(depth - 1) if self.some(0.5) else self.pick(True, True, X('...'), False, None) for k in keys}

    def assignment(self, s):
        old = {n: self.r.choice(self.ANY) for n in NAMES}
        words = ', '.join(f'{n}={src(x)}' for n, x in old.items())
        obj = {'model': X(f'new({s.get("cls")}, {words})'), 'dataclass': X(f'D({words})'), 'typed-dict': old}[s['type']]
        name = self.pick(*NAMES, *NAMES, 'z')
        try:
            inner = s['fields'] if s['type'] == 'typed-dict' else s['schema']['fields']
            field = inner[name] if isinstance(inner, dict) else inner[NAMES.index(name)]
            value = self.value(field['schema'])
        except (AttributeError, IndexError, KeyError, TypeError, ValueError):
            value = self.r.choice(self.ANY)
        return (obj, name, value)

    def case(self, seed):
        schema = self.schema(self.r.choice([0, 1, 1, 2, 2, 3, 4]))
        calls = []
        for _ in range(4):
            v = self.value(schema)
            o = self.options({}, 0.06, strict=[True, False], context=[{'c': 1}], from_attributes=[True, False], extra=['allow', 'ignore', 'forbid'], by_alias=[True], by_name=[True], allow_partial=[True, 'trailing-strings'])
            calls.append(['validate_python', v, o])
            j = {k: x for k, x in o.items() if k != 'from_attributes'}
            calls.append(['validate_json', self.json(v), j])
            if self.some(0.3):
                calls.append(['validate_strings', self.strings(v), j])
            if self.some(0.1):
                calls.append(['isinstance_python', v, {k: x for k, x in o.items() if k != 'allow_partial'}])
            if schema.get('type') in ('model', 'dataclass', 'typed-dict') and self.some(0.5):
                o = self.options({}, 0.06, strict=[True, False], context=[{'c': 1}], from_attributes=[True, False], extra=['allow', 'ignore', 'forbid'], by_alias=[True], by_name=[True])
                calls.append(['validate_assignment', self.assignment(schema), o])
            o = self.options({}, 0.08, by_alias=[True, False], exclude_unset=[True], exclude_defaults=[True], exclude_none=[True], round_trip=[True], warnings=[False, 'error', 'none'], serialize_as_any=[True], polymorphic_serialization=[True, False], include=[X("{'a', 0}"), {'a': X('{0}')}, {0: True, 'b': True}], exclude=[X("{'a', 0}"), {'a': X('{0}')}, {'__all__': X("{'a'}")}], fallback=[X('to_text')])
            for k in 'include', 'exclude':
                if self.some(0.12):
                    o[k] = self.filter(2)
            if self.some(0.1):
                o['exclude_computed_fields'] = True
            calls.append(['serialize', v, self.options(o, 0.5, mode=['json'])])
        if self.only:
            calls = [c for c in calls if (c[0] == 'serialize') == (self.only == 'serialize')]
        return {'id': seed, 'schema': schema, 'config': self.config() or None, 'calls': calls, 'only': self.only}


def as_text(case):
    return {'id': case['id'], 'only': case['only'], 'schema': src(case['schema']), 'config': src(case['config']), 'calls': [[m, src(v), src(o)] for m, v, o in case['calls']]}


class Child:
    """One of the two Pythons. A case that ends the process or takes too long has the result ['crash ...'] or ['timeout']."""

    def __init__(self, command, seconds, temp):
        self.command, self.seconds, self.temp, self.process = command, seconds, temp, None

    def start(self):
        env = {'PATH': '/usr/bin:/bin', 'HOME': self.temp, 'TZ': 'UTC', 'PYTHONHASHSEED': '0', 'PYTHONUTF8': '1', 'PYTHONDONTWRITEBYTECODE': '1'}
        self.log = tempfile.TemporaryFile(dir=self.temp)
        self.process = subprocess.Popen(self.command, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=self.log, env=env, cwd=self.temp, text=True, encoding='utf-8')
        self.lines = queue.Queue()
        threading.Thread(target=self.read, args=(self.process.stdout, self.lines), daemon=True).start()

    @staticmethod
    def read(f, lines):
        for line in f:
            lines.put(line)
        lines.put(None)

    def run(self, case):
        first = self.process is None
        if first:
            self.start()
        try:
            self.process.stdin.write(json.dumps(case) + '\n')
            self.process.stdin.flush()
            for wait in (60 if first else self.seconds), self.seconds:
                line = self.lines.get(timeout=wait)
                if line is None:
                    raise BrokenPipeError
                answer = json.loads(line)
            return answer['out']
        except queue.Empty:
            self.stop()
            return ['timeout']
        except BrokenPipeError:
            code = self.process.wait()
            self.log.seek(0)
            text = self.log.read().decode('utf-8', 'replace')
            self.process = None
            found = re.search(r'^(fatal error|panic|runtime): .*', text, re.M)
            return [f'crash {code}: ' + (found[0] if found else text[-400:])]

    def stop(self):
        if self.process is not None:
            self.process.kill()
            self.process.wait()
            self.process = None


def plain(text):
    """A result without the repr of ValidatorIterator, which shows the structs of the original, and without the words for too deep recursion."""
    text = re.sub(r'ValidatorIterator\(index=.*', 'ValidatorIterator(..', text, flags=re.S)
    text = re.sub(r'input_value=SerializationIterator\(ind.*?, input_type', 'input_value=SerializationIterator(.., input_type', text, flags=re.S)  # it ends with an address
    return re.sub(r'(RecursionError: )(Stack overflow \(used \d+ kB\)|maximum recursion depth exceeded).*', r'\1..', text)


def without_panics(a, b):
    """The results of the calls where the original does not panic."""
    if a[0].startswith('crash') and not b[0].startswith('crash'):
        return [], []
    if len(a) != len(b):
        return a, b
    pairs = [(x, y) for x, y in zip(map(plain, a), map(plain, b)) if 'PANIC ' not in x and 'PanicException' not in x]
    return [x for x, _ in pairs], [y for _, y in pairs]


def order_only(x, y):
    """Whether the results differ only in the order of their characters: a set with NaN or with objects whose hash is their address."""
    return len(x) == len(y) and all(sorted(p) == sorted(q) for p, q in zip(x, y))


MISSING = re.compile(r'Unknown (serialization )?schema type|not there yet')


def missing(x, y):
    """Whether orochi lacks a type of the case that the original knows."""
    return any(MISSING.search(q) and p != q for p, q in zip(x, y))


def smaller(v):
    """Values that are a step simpler than v."""
    if isinstance(v, X):
        return
    if isinstance(v, dict):
        # A schema inside takes the place of the whole.
        for x in [x for k, x in v.items() if k not in ('serialization', 'function')]:
            for y in x if isinstance(x, list) else [x]:
                if isinstance(y, dict) and 'type' in v and 'type' in y:
                    yield y
        for k in v:
            if k != 'type':
                yield {n: x for n, x in v.items() if n != k}
        for k, x in v.items():
            for y in smaller(x) if k not in ('type', 'mode') else ():
                yield {**v, k: y}
    elif isinstance(v, (list, tuple)):
        for i in range(len(v)):
            yield v[:i] + v[i + 1 :]
        for i, x in enumerate(v):
            for y in smaller(x):
                yield v[:i] + type(v)([y]) + v[i + 1 :]
    elif isinstance(v, str) and len(v) > 1:
        yield v[: len(v) // 2]
        yield v[len(v) // 2 :]
        yield v[1:]
        yield v[:-1]


def kind(got):
    """What the shape of a difference is, to see the same one only a few times."""
    return re.sub(r"\d+|'[^']*'", '_', got)[:70]


class Fuzzer:
    def __init__(self, a, b, tries):
        self.a, self.b, self.tries = a, b, tries

    def differ(self, case):
        t = as_text(case)
        x, y = without_panics(self.a.run(t), self.b.run(t))
        return None if x == y else (x, y)

    def varies(self, t):
        """Whether the original gives another result in a new process, where the addresses are others."""
        # The addresses of types and functions of C have the same low bits in each process.
        if re.search(r'(?<![\w.])(len|int|object|str|type|\.\.\.)(?!\w|\()', ' '.join(v for _, v, _ in t['calls'])):
            return True
        seen = set()
        for _ in range(10):
            self.a.stop()
            seen.add(str(without_panics(self.a.run(t), self.a.run(t))[0]))
            if len(seen) > 1:
                return True
        return False

    def reduce(self, case):
        """A small case that still differs in the same way."""
        x, y = self.differ(case) or ([], [])
        if len(x) == len(y):
            calls = case['calls']
            for c in calls:
                one = {**case, 'calls': [c]}
                if self.differ(one):
                    case = one
                    break
            else:
                if self.differ({**case, 'calls': []}):
                    case = {**case, 'calls': []}
        left = self.tries
        moved = True

        def good(new):
            d = self.differ(new)
            # A schema that is wrong now shows another difference than the first one: keep to those that build in the original.
            return d is not None and not missing(*d) and (len(d[0]) < 2 or not any(r.startswith(('SchemaError', 'raises KeyError')) for r in d[0][:2]) or case['calls'] == [])

        while moved and left > 0:
            moved = False
            for part in 'config', 'schema', 'calls':
                for new in [None] if part == 'config' and case[part] else smaller(case[part]):
                    if part == 'calls' and any(len(c) != 3 or not isinstance(c[2], dict) or c[0] not in METHODS or (c[0] == 'validate_assignment' and not (isinstance(c[1], tuple) and len(c[1]) == 3)) for c in new):
                        continue
                    left -= 1
                    if left <= 0:
                        break
                    if good({**case, part: new}):
                        case, moved = {**case, part: new}, True
                        break
                if moved:
                    break
        return case


def main():
    a = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    a.add_argument('--site', required=True)
    a.add_argument('--python', help='the binary of orochi; without it the original is compared with itself')
    a.add_argument('--seed', type=int, default=1)
    a.add_argument('--cases', type=int, default=2000)
    a.add_argument('--types', help='the types of schemas to make, separated by commas (default: all)')
    a.add_argument('--only', choices=['validate', 'serialize'], help='only SchemaValidator or only SchemaSerializer, whose inputs are then not validated')
    a.add_argument('--texts', type=float, default=0.1, help='the share of numbers and texts that are changed at random (default 0.1)')
    a.add_argument('--show', type=int, default=10, help='differences to reduce and print (default 10)')
    a.add_argument('--each', type=int, default=1, help='differences of the same kind to print (default 1)')
    a.add_argument('--seconds', type=float, default=10, help='seconds for a case (default 10)')
    a.add_argument('--trace', help='write the seed of the case that runs to this file')
    a.add_argument('--tries', type=int, default=400, help='steps for reducing one difference (default 400)')
    a.add_argument('--minutes', type=float, help='start no case after this time')
    o = a.parse_args()
    end = time.monotonic() + 60 * (o.minutes or 0)
    types = o.types.split(',') if o.types else SCALARS + NESTED
    if wrong := set(types) - set(SCALARS + NESTED):
        sys.exit(f'unknown types {sorted(wrong)}; there are {SCALARS + NESTED}')
    site = os.path.abspath(o.site)
    child = str(HERE / 'fuzz_child.py')
    with tempfile.TemporaryDirectory() as temp:
        first = Child([sys.executable, '-B', child, json.dumps([str(TESTDATA), site])], o.seconds, temp)
        orochi = [os.path.abspath(o.python), child, json.dumps([str(TESTDATA), str(TESTDATA / 'site')])] if o.python else first.command
        second = Child(orochi, o.seconds, temp)
        f = Fuzzer(first, second, o.tries)
        bad, shown, valid, flaky, absent, order = 0, collections.Counter(), 0, [], 0, 0
        try:
            for seed in range(o.seed, o.seed + o.cases):
                if o.minutes and time.monotonic() > end:
                    o.cases = seed - o.seed
                    break
                case = Maker(seed, types, o.only, o.texts).case(seed)
                t = as_text(case)
                if 'definition-ref' in t['schema'] and re.search(r"'function': (to_text|twice|w_twice|tell)\b", t['schema']):
                    continue  # a value that doubles in each of 255 levels takes all memory in both
                if o.trace:
                    pathlib.Path(o.trace).write_text(f'{seed}\n')
                x = first.run(t)
                y = second.run(t)
                valid += x[0] == 'None'
                x, y = without_panics(x, y)
                if x == y:
                    continue
                if f.differ(case) is None:
                    flaky.append(seed)
                    continue
                if missing(x, y):
                    absent += 1
                    continue
                if ("'set'" in t['schema'] or "'frozenset'" in t['schema']) and (order_only(x, y) or f.varies(t)):
                    order += 1
                    continue
                bad += 1
                got = next((q for p, q in zip(x, y) if p != q), str(y))
                if shown[kind(got)] >= o.each or sum(shown.values()) >= o.show:
                    continue
                shown[kind(got)] += 1
                small = f.reduce(case)
                x, y = f.differ(small) or (x, y)
                t = as_text(small)
                print(f'\n== seed {seed}\nschema = {t["schema"]}')
                if small['config']:
                    print(f'config = {t["config"]}')
                for c in t['calls']:
                    print(f'{c[0]}({c[1]}' + (f', **{c[2]}' if c[2] != '{}' else '') + ')')
                for p, q in zip(x, y):
                    if p != q:
                        print(f'  original: {p[:1500]}\n  orochi:   {q[:1500]}')
                if len(x) != len(y):
                    print(f'  original: {x}\n  orochi:   {y}'[:3000])
                sys.stdout.flush()
        finally:
            first.stop()
            second.stop()
    if flaky:
        print(f'\nnot the same in a second run: seeds {flaky[:20]}')
    if order:
        print(f'\n{order} cases differ in the order of a set only, which depends on addresses')
    if absent:
        print(f'\n{absent} cases have a type that orochi does not know yet')
    print(f'\n{bad} of {o.cases} cases differ (seeds {o.seed} to {o.seed + o.cases - 1}; {valid} schemas are valid for the original)')
    return 1 if bad else 0


if __name__ == '__main__':
    sys.exit(main())
