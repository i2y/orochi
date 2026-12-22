# The classes of collections are imported when a validator first needs them:
# something that is not a class is an error each time, and is not kept.
import collections

from pydantic_core import SchemaValidator

for name, schema in ('deque', 'deque'), ('OrderedDict', 'ordered-dict'), ('Counter', 'counter'):
    v = SchemaValidator({'type': schema})
    real = getattr(collections, name)
    for wrong in None, 5, 'x':
        setattr(collections, name, wrong)
        for value in [], {}, 1:
            try:
                print(name, v.validate_python(value))
            except TypeError as e:
                print(name, e)
    setattr(collections, name, real)
    print(name, v.isinstance_python(1), v.validate_python(real()))
    # The class that it found stays.
    setattr(collections, name, None)
    print(name, v.isinstance_python(1), v.validate_python(real()))
    setattr(collections, name, real)
