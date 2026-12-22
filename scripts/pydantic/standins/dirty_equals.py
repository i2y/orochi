"""The part of the package dirty_equals that the tests of pydantic-core and Pydantic use: objects that are equal to every value they describe."""

import json
import math
import re


class _Meta(type):
    # A class without arguments stands for its instance: value == IsStr.
    def __eq__(self, other):
        return self is other or (not isinstance(other, _Meta) and self() == other)

    def __hash__(self):
        return id(self)

    def __and__(self, other):
        return _Both(self, other)

    def __or__(self, other):
        return _Either(self, other)

    def __invert__(self):
        return _Not(self)


class DirtyEquals(metaclass=_Meta):
    def __init__(self, *args, **kwargs):
        self._args, self._kwargs = args, kwargs

    def equals(self, other):
        raise NotImplementedError

    def __eq__(self, other):
        try:
            return bool(self.equals(other))
        except (TypeError, ValueError):
            return False

    def __ne__(self, other):
        return not self == other

    __hash__ = None

    def __and__(self, other):
        return _Both(self, other)

    def __or__(self, other):
        return _Either(self, other)

    def __invert__(self):
        return _Not(self)

    def __repr__(self):
        words = [repr(a) for a in self._args] + [f'{k}={v!r}' for k, v in self._kwargs.items()]
        return f'{type(self).__name__}({", ".join(words)})'


class _Both(DirtyEquals):
    def equals(self, other):
        return all(a == other for a in self._args)


class _Either(DirtyEquals):
    def equals(self, other):
        return any(a == other for a in self._args)


class _Not(DirtyEquals):
    def equals(self, other):
        return not self._args[0] == other


class AnyThing(DirtyEquals):
    def equals(self, other):
        return True


class IsOneOf(DirtyEquals):
    def equals(self, other):
        return any(a == other for a in self._args)


class IsInstance(DirtyEquals):
    def __class_getitem__(cls, item):
        return cls(item)

    def equals(self, other):
        if self._kwargs.get('only_direct_instance'):
            return type(other) is self._args[0]
        return isinstance(other, self._args[0])


class FunctionCheck(DirtyEquals):
    def equals(self, other):
        return self._args[0](other)


class HasRepr(DirtyEquals):
    def equals(self, other):
        return self._args[0] == repr(other)


class HasAttributes(DirtyEquals):
    def equals(self, other):
        want = dict(*self._args, **self._kwargs)
        return all(hasattr(other, k) and v == getattr(other, k) for k, v in want.items())


class Contains(DirtyEquals):
    def equals(self, other):
        return all(a in other for a in self._args)


class _Number(DirtyEquals):
    types = ()

    def __init__(self, *, approx=None, delta=None, gt=None, lt=None, ge=None, le=None):
        super().__init__(**{k: v for k, v in locals().items() if k in ('approx', 'delta', 'gt', 'lt', 'ge', 'le') and v is not None})

    def equals(self, other):
        if not isinstance(other, self.types) or isinstance(other, bool):
            return False
        k = self._kwargs
        if 'approx' in k and abs(other - k['approx']) > k.get('delta', abs(k['approx']) / 100):
            return False
        return not (
            ('gt' in k and not other > k['gt'])
            or ('lt' in k and not other < k['lt'])
            or ('ge' in k and not other >= k['ge'])
            or ('le' in k and not other <= k['le'])
        )


class IsInt(_Number):
    types = int


class IsFloat(_Number):
    types = float


class IsNonNegative(_Number):
    types = (int, float)

    def equals(self, other):
        return super().equals(other) and other >= 0


class IsFloatNan(DirtyEquals):
    def equals(self, other):
        return isinstance(other, float) and math.isnan(other)


class IsAnyStr(DirtyEquals):
    types = (str, bytes)

    def __init__(self, *, min_length=None, max_length=None, regex=None, regex_flags=0):
        super().__init__(**{k: v for k, v in locals().items() if k in ('min_length', 'max_length', 'regex', 'regex_flags') and v})

    def equals(self, other):
        if not isinstance(other, self.types):
            return False
        k = self._kwargs
        if len(other) < k.get('min_length', 0) or ('max_length' in k and len(other) > k['max_length']):
            return False
        # A dot of a pattern also matches a line feed, as in the package.
        return 'regex' not in k or re.fullmatch(k['regex'], other, k.get('regex_flags', 0) | re.DOTALL) is not None


class IsStr(IsAnyStr):
    types = str


class IsBytes(IsAnyStr):
    types = bytes


class IsJson(DirtyEquals):
    def equals(self, other):
        if not isinstance(other, (str, bytes)):
            return False
        value = json.loads(other)
        if self._kwargs:
            return self._kwargs == value
        return not self._args or self._args[0] == value


class IsDict(DirtyEquals):
    def equals(self, other):
        return isinstance(other, dict) and dict(*self._args, **self._kwargs) == other


class IsPartialDict(DirtyEquals):
    def equals(self, other):
        want = dict(*self._args, **self._kwargs)
        return isinstance(other, dict) and all(k in other and v == other[k] for k, v in want.items())


class IsStrictDict(DirtyEquals):
    def equals(self, other):
        want = dict(*self._args, **self._kwargs)
        return isinstance(other, dict) and want == other and list(want) == list(other)


class IsListOrTuple(DirtyEquals):
    types = (list, tuple)

    def __init__(self, *items, positions=None, check_order=True, length=None):
        super().__init__(*items, **{k: v for k, v in {'positions': positions, 'length': length}.items() if v is not None})
        self._order = check_order

    def equals(self, other):
        if not isinstance(other, self.types):
            return False
        length = self._kwargs.get('length')
        if isinstance(length, tuple):
            low, high = length
            if len(other) < low or (high is not None and len(other) > high):
                return False
        elif length is not None and len(other) != length:
            return False
        if 'positions' in self._kwargs:
            return all(v == other[i] for i, v in self._kwargs['positions'].items())
        if not self._args and length is not None:
            return True
        if len(self._args) != len(other):
            return False
        if self._order:
            return all(a == b for a, b in zip(self._args, other))
        rest = list(other)
        for a in self._args:
            for i, b in enumerate(rest):
                if a == b:
                    del rest[i]
                    break
            else:
                return False
        return True


class IsList(IsListOrTuple):
    types = list


class IsTuple(IsListOrTuple):
    types = tuple
