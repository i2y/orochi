from oraclelib import *

i, s, f = cs.int_schema(), cs.str_schema(), cs.model_field
tf = cs.typed_dict_field


class M(Model):
    pass


long = cs.str_schema(min_length=3)
two = {'a': tf(long), 'b': tf(long)}
kinds = [
    ('list', cs.list_schema(long), [['abc', 'x'], ['x', 'abc'], ['x', 'y'], ('abc', 'x')], ['["abc", "x"]', '["abc", "xy', '["abc", ', '["ab', '[', '["abc"', '["x", "abc"', '{"a": "abc"']),
    ('set', cs.set_schema(i), [[1, 'x'], ['x', 1]], ['[1, 2, "x', '[1, 2']),
    ('frozenset', cs.frozenset_schema(i), [[1, 'x']], ['[1, "x']),
    ('tuple', cs.tuple_variable_schema(i), [(1, 'x')], ['[1, "x', '[1, 2']),
    ('positional tuple', cs.tuple_positional_schema([i, i]), [(1, 'x')], ['[1, 2', '[1, ']),
    ('deque', cs.deque_schema(i), [(1, 'x')], ['[1, "x']),
    ('dict', cs.dict_schema(s, i), [{'a': 1, 'b': 'x'}, {'a': 'x', 'b': 1}, {'a': 'x'}], ['{"a": 1, "b": "x"', '{"a": 1, "b": 2', '{"a": 1, "b', '{"a": 1, "b":']),
    ('nested lists', cs.list_schema(cs.list_schema(i)), [[[1], ['x']], [[1], [1, 'x']], [[1, 'x'], [1]]], ['[[1], [2, "x', '[[1], [2, 3', '[[1, "x"], [2']),
    ('dict of lists', cs.dict_schema(s, cs.list_schema(long)), [{'a': ['abc'], 'b': ['abc', 'x']}], ['{"a": ["abc"], "b": ["abc", "x']),
    ('typed dict', cs.typed_dict_schema(two), [{'a': 'abc', 'b': 'x'}, {'a': 'x', 'b': 'abc'}, {'a': 'abc'}, {'b': 'abc', 'a': 'x'}], ['{"a": "abc", "b": "abc', '{"a": "abc", "b": "x', '{"a": "ab', '{"b": "abc", "a": "x"']),
    ('typed dict, total=False', cs.typed_dict_schema(two, total=False), [{'a': 'abc', 'b': 'x'}, {'a': 'x', 'b': 'abc'}, {'a': 'x'}, {'a': 'abc', 'z': 1}, {'b': 'abc', 'a': 'x'}], ['{"a": "abc", "b": "abc', '{"a": "abc", "b": "x', '{"a": "ab', '{"z": 1, "a": "x"']),
    ('model', cs.model_schema(M, cs.model_fields_schema({'a': f(long), 'b': f(cs.with_default_schema(long, default='D'))})), [{'a': 'abc', 'b': 'x'}], ['{"a": "abc", "b": "x', '{"a": "abc']),
    ('model in a list', cs.list_schema(cs.model_schema(M, cs.model_fields_schema({'a': f(long)}))), [[{'a': 'abc'}, {'a': 'x'}]], ['[{"a": "abc"}, {"a": "x']),
    ('union', cs.union_schema([cs.list_schema(i), cs.dict_schema(s, i)]), [[1, 'x'], {'a': 1, 'b': 'x'}], ['[1, "x', '{"a": 1, "b": "x']),
    ('nullable, default and functions', cs.nullable_schema(cs.with_default_schema(cs.no_info_after_validator_function(lambda v: v, cs.list_schema(i)), default=None)), [[1, 'x']], ['[1, "x']),
    ('json', cs.json_schema(cs.list_schema(i)), ['[1, "x"]', '[1, 2'], ['"[1, 2"']),
    ('int', i, ['x'], ['12', '-', '1.', '"12']),
    ('str', long, ['x'], ['"abc', '"ab']),
]
for name, schema, py, js in kinds:
    title(name)
    v = SchemaValidator(schema)
    for x in py:
        for mode in True, 'trailing-strings':
            print(f'  py {show(x)} {mode} -> {outcome(v.validate_python, x, allow_partial=mode)}')
    for x in js:
        for mode in 'on', 'trailing-strings', 'off':
            print(f'  json {x} {mode} -> {outcome(v.validate_json, x, allow_partial=mode)}')
title('strings')
print(outcome(SchemaValidator(cs.typed_dict_schema(two, total=False)).validate_strings, {'a': 'abc', 'b': 'x'}, allow_partial=True))
title('Python inputs that are no lists')
v = SchemaValidator(cs.list_schema(i))
for x in once('generator', lambda: iter([1, 'x'])), {1: 2, 'x': 3}.keys(), {1, 2}:
    print(f'  {named(x) if isinstance(x, once) else type(x).__name__} -> {outcome(v.validate_python, fresh(x), allow_partial=True)}')
title('info in partial mode')
seen = []
v = SchemaValidator(cs.list_schema(cs.no_info_plain_validator_function(lambda v: seen.append(v) or 1 / (v != 2))))
print(outcome(v.validate_python, [1, 2, 3], allow_partial=True), seen)
