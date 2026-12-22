"""The persistent collections of the package rpds that jsonschema and referencing use, as copies of built-in ones."""


class HashTrieMap(dict):
    @classmethod
    def convert(cls, value):
        return value if isinstance(value, cls) else cls(value)

    def insert(self, key, value):
        new = HashTrieMap(self)
        new[key] = value
        return new

    def remove(self, key):
        new = HashTrieMap(self)
        del new[key]
        return new

    def discard(self, key):
        return self.remove(key) if key in self else self

    def update(self, *maps, **more):
        new = HashTrieMap(self)
        for m in (*maps, more):
            dict.update(new, m)
        return new

    def __hash__(self):
        return hash(frozenset(self.items()))


class HashTrieSet(frozenset):
    def insert(self, value):
        return HashTrieSet(self | {value})

    def remove(self, value):
        if value not in self:
            raise KeyError(value)
        return HashTrieSet(self - {value})

    def update(self, *values):
        return HashTrieSet(self.union(*values))


class List(tuple):
    def __new__(cls, *values):
        return super().__new__(cls, values[0] if len(values) == 1 and hasattr(values[0], '__iter__') else values)

    def push_front(self, value):
        return List([value, *self])

    @property
    def first(self):
        return self[0]

    @property
    def rest(self):
        return List(self[1:])

    def drop_first(self):
        return List(self[1:])
