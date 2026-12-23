"""What Django 3.2 needs on a Python after 3.11, for which it was not written. Later versions of Django need nothing of this.

- django.utils.version imports distutils, which Python 3.12 removed.
- django.template.context copies super(), which does not work any more since Python 3.14.
- django.utils.deprecation and asgiref use asyncio.coroutines._is_coroutine, which Python 3.14 has no more.

And what the commands of Django, of any version, need on orochi:

- django.test.runner imports ctypes, which orochi has not, for the option --parallel only.
"""
import asyncio
import importlib.util
import re
import sys
import types


class LooseVersion:
    def __init__(self, text):
        self.version = [int(x) if x.isdigit() else x for x in re.split(r'(\d+|[a-z]+|\.)', text) if x and x != '.']

if 'distutils' not in sys.modules:
    package, module = types.ModuleType('distutils'), types.ModuleType('distutils.version')
    package.__path__ = []
    package.version, module.LooseVersion = module, LooseVersion
    sys.modules.update({'distutils': package, 'distutils.version': module})

if not hasattr(asyncio.coroutines, '_is_coroutine'):
    asyncio.coroutines._is_coroutine = object()

if importlib.util.find_spec('_ctypes') is None:
    sys.modules.setdefault('ctypes', types.ModuleType('ctypes'))


def patch_context():
    from django.template.context import BaseContext

    def __copy__(self):
        duplicate = object.__new__(type(self))
        duplicate.__dict__.update(self.__dict__)
        duplicate.dicts = self.dicts[:]
        return duplicate
    BaseContext.__copy__ = __copy__
