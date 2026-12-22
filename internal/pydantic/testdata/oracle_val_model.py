from oraclelib import *

f, i, s = cs.model_field, cs.int_schema(), cs.str_schema()
d = cs.with_default_schema


class A(Model):
    def __init__(self, **k):
        validators[type(self)].validate_python(k, self_instance=self)


class SubA(A):
    pass


class B(Model):
    pass


class Plain:
    """Without the slots of a model."""


def fields(**k):
    return cs.model_fields_schema({'a': f(i), 'b': f(d(s, default='B'))}, **k)


a_schema = cs.model_schema(A, fields())
validators = {A: SchemaValidator(a_schema), SubA: SchemaValidator(cs.model_schema(SubA, fields()))}


def bare(cls, **attributes):
    m = cls.__new__(cls)
    for k, x in attributes.items():
        object.__setattr__(m, k, x)
    return m


py = [{'a': 1}, {'a': '1', 'b': 'x', 'c': 1}, {'a': 'x'}, {}, once('A(a=1)', lambda: A(a=1)), once('SubA(a=1)', lambda: SubA(a=1)), once('bare A', lambda: bare(A)), once('B()', B), None, 1, [], A]
js = ['{"a": 1}', '{"a": "x"}', '{}', '[]', 'null']
check('model', a_schema, py, js, [{'a': '1'}, 'x'])
for revalidate in 'always', 'never', 'subclass-instances':
    schema = cs.model_schema(A, fields(), revalidate_instances=revalidate)

    def changed(cls=A):
        m = cls(a=1)
        m.__dict__['a'] = '77'
        m.__dict__['zz'] = 5
        return m

    one(f'revalidate_instances={revalidate}', schema, [once('changed A', changed), once('changed SubA', lambda: changed(SubA)), once('bare A', lambda: bare(A, a=1))])
    v = SchemaValidator(schema)
    m, n = A(a=1), SubA(a=1)
    print('  the same object:', v.validate_python(m) is m, v.validate_python(n) is n, type(v.validate_python(n)).__name__)
one('revalidate in the config', cs.model_schema(A, fields()), [once('changed A', changed)], config={'revalidate_instances': 'always'})
one('revalidate in the config of the model', cs.model_schema(A, fields(), config={'revalidate_instances': 'always'}), [once('changed A', changed)])
one('strict in the schema', cs.model_schema(A, fields(), strict=True), [{'a': 1}, once('A(a=1)', lambda: A(a=1)), once('SubA(a=1)', lambda: SubA(a=1))], ['{"a": 1}', '{"a": "1"}'])
one('strict in the config of the model', cs.model_schema(A, fields(), config={'strict': True}), [{'a': 1}, {'a': '1'}, once('A(a=1)', lambda: A(a=1))], ['{"a": "1"}'])
for extra in 'allow', 'forbid', 'ignore':
    one(f'extra {extra}', cs.model_schema(B, fields(), extra_behavior=extra), [{'a': 1, 'c': 2}], ['{"a": 1, "c": [2]}'])
    one(f'extra {extra} in the config of the model', cs.model_schema(B, fields(), config={'extra_fields_behavior': extra}), [{'a': 1, 'c': 2}])
one('extra of the fields wins', cs.model_schema(B, fields(extra_behavior='forbid'), config={'extra_fields_behavior': 'allow'}), [{'a': 1, 'c': 2}])
one('title in the config', cs.model_schema(B, fields(), config={'title': 'Title'}), [1])
print(SchemaValidator(cs.model_schema(B, fields(), config={'title': 'Title'})).title, SchemaValidator(a_schema).title, SchemaValidator(a_schema, {'title': 'Outer'}).title)
one('from_attributes', cs.model_schema(B, fields(), config={'from_attributes': True}), [once('A(a=1)', lambda: A(a=1)), once('bare Plain', lambda: bare(Plain, a='3')), 1])
one('a class without slots', cs.model_schema(Plain, fields()), [{'a': 1}])


class Post(Model):
    def init(self, context):
        self.__dict__['seen'] = (context, dict(self.__dict__))
        if self.__dict__['a'] == 13:
            raise ValueError('thirteen')
        if self.__dict__['a'] == 14:
            raise RuntimeError('fourteen')
        self.__pydantic_private__ = {'_p': 1}


one('post_init', cs.model_schema(Post, fields(), post_init='init'), [{'a': 1}, {'a': 13}, {'a': 14}, {'a': 'x'}], ['{"a": 1}'], context='C')
one('post_init that is not there', cs.model_schema(Post, fields(), post_init='nope'), [{'a': 1}])
one('nested, errors of post_init', cs.list_schema(cs.model_schema(Post, fields(), post_init='init')), [[{'a': 1}, {'a': 13}, {'a': 'x'}]])


class Init(Model):
    def __init__(self, **data):
        self.__pydantic_validator__.validate_python({**data, 'a': data.get('a', 0) if data.get('a') != 5 else 'five'}, self_instance=self)
        if data.get('a') == 13:
            raise ValueError('thirteen')


init_schema = cs.model_schema(Init, fields(), custom_init=True)
Init.__pydantic_validator__ = SchemaValidator(init_schema)
one('custom_init', init_schema, [{'a': 1}, {'b': 'q'}, {'a': 5}, {'a': 13}, {1: 2}, 1, once('Init(a=1)', lambda: Init(a=1))], ['{"a": 1}', '{"a": 5}', '1'])
one('custom_init, nested', cs.list_schema(init_schema), [[{'a': 1}, {'a': 5}, {'a': 13}]])


class Root(Model):
    pass


root = cs.model_schema(Root, cs.list_schema(i), root_model=True)
check('root model', root, [[1, '2'], ['x'], 1, once('Root', lambda: bare(Root, root=[1], __pydantic_fields_set__={'root'}))], ['[1]', '["x"]'], ['x'])
one('root model with a default', cs.model_schema(Root, d(i, default=42), root_model=True), [1, 'x', {}])
one('root model with post_init', cs.model_schema(Post, i, root_model=True, post_init='init'), [1])
v = SchemaValidator(root)
m = v.validate_python([1])
say('assignment to root', v.validate_assignment, m, 'root', ['5'])
say('assignment to another name', v.validate_assignment, m, 'x', 1)
say('a wrong value', v.validate_assignment, m, 'root', 'x')
one('root model, revalidate', cs.model_schema(Root, cs.list_schema(i), root_model=True, revalidate_instances='always'), [once('Root', lambda: bare(Root, root=['7'], __pydantic_fields_set__=set()))])

title('self_instance')
v = SchemaValidator(a_schema)
m = bare(A)
print(v.validate_python({'a': 1}, self_instance=m) is m, show(m))
m = bare(A)
print(v.validate_json('{"a": 2}', self_instance=m) is m, show(m))
m = bare(A)
say('wrong', v.validate_python, {'a': 'x'}, self_instance=m)
print(show(m))
say('an instance of another class', lambda: show(v.validate_python({'a': 1}, self_instance=bare(B))))
say('an instance as input', lambda: show(v.validate_python(A(a=3), self_instance=bare(A))))
nested = SchemaValidator(cs.model_schema(B, cs.model_fields_schema({'n': f(a_schema)})))
say('nested', lambda: nested.validate_python({'n': {'a': 1}}, self_instance=bare(B)))

title('validate_assignment')
v = SchemaValidator(cs.model_schema(B, cs.model_fields_schema({'a': f(i), 'z': f(i, frozen=True)}), config={'extra_fields_behavior': 'allow'}))
for name, value in ('a', '5'), ('a', 'x'), ('z', 5), ('new', 1):
    m = v.validate_python({'a': 1, 'z': 2})
    m.__pydantic_fields_set__.clear()
    say(f'  {name} = {value!r}', v.validate_assignment, m, name, value)
    print('   ', show(m))
v = SchemaValidator(cs.model_schema(B, fields(), frozen=True))
say('  frozen', v.validate_assignment, v.validate_python({'a': 1}), 'a', 2)
say('  frozen, nested errors', SchemaValidator(cs.list_schema(cs.model_schema(B, fields(), frozen=True))).validate_assignment, [], 'a', 2)
v = SchemaValidator(cs.model_schema(Post, fields(), post_init='init'))
m = v.validate_python({'a': 1})
say('  post_init is not called', v.validate_assignment, m, 'a', 13)

title('get_default_value')
for schema in a_schema, d(a_schema, default={'a': 1}), d(a_schema, default={'a': 1}, validate_default=True), d(i, default='x', validate_default=True), i:
    say(f'  {schema["type"]}', SchemaValidator(schema).get_default_value)

title('isinstance_python')
for x in {'a': 1}, {'a': 'x'}, A(a=1), 1:
    print(' ', named(x), SchemaValidator(a_schema).isinstance_python(x), SchemaValidator(a_schema).isinstance_python(x, strict=True))
schemas(
    'wrong schemas',
    {'type': 'model'},
    {'type': 'model', 'cls': A},
    {'type': 'model', 'cls': 'A', 'schema': fields()},
    {'type': 'model', 'cls': A, 'schema': 1},
    {'type': 'model', 'cls': A, 'schema': fields(), 'config': 1},
    {'type': 'model', 'cls': A, 'schema': fields(), 'revalidate_instances': 'x'},
    {'type': 'model', 'cls': A, 'schema': fields(), 'config': {'extra_fields_behavior': 'x'}},
    {'type': 'model', 'cls': A, 'schema': i},
    {'type': 'model', 'cls': A, 'schema': i, 'root_model': 'x'},
)
