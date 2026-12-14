"""distutils.version for the benchmarks' pinned dependencies (old Django and
SymPy import LooseVersion); distutils itself was removed in Python 3.12."""
import re


class Version:
    def __init__(self, vstring=None):
        if vstring:
            self.parse(vstring)

    def __repr__(self):
        return f"{self.__class__.__name__} ('{self}')"

    def _cmp(self, other):
        if isinstance(other, str):
            other = self.__class__(other)
        elif not isinstance(other, Version):
            return NotImplemented
        return self._compare(other)

    def __eq__(self, other):
        c = self._cmp(other)
        return c if c is NotImplemented else c == 0

    def __lt__(self, other):
        c = self._cmp(other)
        return c if c is NotImplemented else c < 0

    def __le__(self, other):
        c = self._cmp(other)
        return c if c is NotImplemented else c <= 0

    def __gt__(self, other):
        c = self._cmp(other)
        return c if c is NotImplemented else c > 0

    def __ge__(self, other):
        c = self._cmp(other)
        return c if c is NotImplemented else c >= 0

    __hash__ = None


class LooseVersion(Version):
    component_re = re.compile(r"(\d+ | [a-z]+ | \.)", re.VERBOSE)

    def parse(self, vstring):
        self.vstring = vstring
        parts = [x for x in self.component_re.split(vstring) if x and x != "."]
        for i, obj in enumerate(parts):
            try:
                parts[i] = int(obj)
            except ValueError:
                pass
        self.version = parts

    def __str__(self):
        return self.vstring

    def _compare(self, other):
        a, b = self.version, other.version
        return (a > b) - (a < b)


class StrictVersion(Version):
    version_re = re.compile(r"^(\d+) \. (\d+) (\. (\d+))? ([ab](\d+))?$", re.VERBOSE | re.ASCII)

    def parse(self, vstring):
        m = self.version_re.match(vstring)
        if not m:
            raise ValueError("invalid version number '%s'" % vstring)
        major, minor, patch, prerelease, prerelease_num = m.group(1, 2, 4, 5, 6)
        self.version = (int(major), int(minor), int(patch) if patch else 0)
        self.prerelease = (prerelease[0], int(prerelease_num)) if prerelease else None

    def __str__(self):
        v = ".".join(map(str, self.version if self.version[2] else self.version[:2]))
        return v + (self.prerelease[0] + str(self.prerelease[1]) if self.prerelease else "")

    def _compare(self, other):
        if self.version != other.version:
            return (self.version > other.version) - (self.version < other.version)
        if not self.prerelease and not other.prerelease:
            return 0
        if self.prerelease and not other.prerelease:
            return -1
        if not self.prerelease and other.prerelease:
            return 1
        return (self.prerelease > other.prerelease) - (self.prerelease < other.prerelease)
