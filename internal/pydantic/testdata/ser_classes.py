# The classes of the objects that functions of a serialization get.
import warnings

from pydantic_core import SchemaSerializer, core_schema as cs

seen = []


def f(value, handler, info):
    seen.extend((handler, info))
    return handler(value)


s = SchemaSerializer(cs.any_schema(serialization=cs.wrap_serializer_function_ser_schema(f, info_arg=True)))
s.to_python([1])
s = SchemaSerializer(cs.generator_schema())
seen.append(s.to_python(iter([1])))


def show(f):
    try:
        print(f())
    except Exception as e:
        print(type(e).__name__, e)


for o in seen:
    t = type(o)
    print('==', t, t.__basicsize__, t.__dictoffset__, t.__doc__, t.__module__, t.__base__)
    for k, v in sorted(vars(t).items()):
        print(k, type(v).__name__, repr(getattr(v, '__doc__', None)) if k != '__module__' else v, getattr(v, '__text_signature__', None))
    show(lambda: t())
    show(lambda: setattr(o, 'x', 1))
    show(lambda: setattr(o, 'mode', 1))
    show(lambda: delattr(o, 'include'))
    show(lambda: type('X', (t,), {}))
    show(lambda: hash(o) == hash(o))
    show(lambda: o == o)

print('== used while it runs')
handlers = []


def again(value, handler):
    handlers.append(handler)
    return handler(value) if len(handlers) == 1 else handlers[0](value)


s = SchemaSerializer(cs.list_schema(cs.any_schema(serialization=cs.wrap_serializer_function_ser_schema(again))))
show(lambda: s.to_python([1, 2]))
for f in (lambda v: repr(handlers[0]), lambda v: handlers[0](v), lambda v: str(handlers[0])):
    handlers.clear()
    inner = cs.any_schema(serialization=cs.plain_serializer_function_ser_schema(f))
    s = SchemaSerializer(cs.any_schema(serialization=cs.wrap_serializer_function_ser_schema(again, schema=inner)))
    show(lambda: s.to_python(1))


class Reads:
    """Uses the iterator that reads it."""

    use = None

    def __iter__(self):
        return self

    def __next__(self):
        if self.use is None:
            return 1
        return self.use(self.outer)


s = SchemaSerializer(cs.generator_schema())
for use in (next, repr, lambda o: o.index, iter):
    r = Reads()
    r.outer = s.to_python(r)
    print(next(r.outer))
    r.use = use
    show(lambda: next(r.outer))
warnings.simplefilter('error')
s = SchemaSerializer(cs.generator_schema(cs.int_schema()))
it = s.to_python(iter([1, 'x', 2]))
for _ in range(4):
    show(lambda: next(it))
