
import sys
import _imp
import _frozen_importlib as _bootstrap
import _frozen_importlib_external as _bootstrap_external
import _io


def _embedded_join(*parts):
    parts = [p for p in parts if p]
    if not parts:
        return ''
    out = parts[0]
    for part in parts[1:]:
        if out.endswith(_embedded_sep):
            out += part
        else:
            out += _embedded_sep + part
    return out


class _EmbeddedTraversable:
    def __init__(self, root, rel):
        self._root = root
        self._rel = rel.strip('/')

    @property
    def name(self):
        return self._rel.rstrip('/').rpartition('/')[2]

    def joinpath(self, *parts):
        rel = self._rel
        for part in parts:
            part = str(part).replace(_embedded_sep, '/').strip('/')
            if part:
                rel = rel + '/' + part if rel else part
        return _EmbeddedTraversable(self._root, rel)

    def __truediv__(self, part):
        return self.joinpath(part)

    def open(self, mode='r', encoding=None, errors=None):
        if mode not in ('r', 'rb'):
            raise ValueError('embedded resources are read-only')
        data = _embedded_read(self._rel)
        if mode == 'rb':
            return _io.BytesIO(data)
        return _io.StringIO(data.decode(encoding or 'utf-8', errors or 'strict'))

    def read_bytes(self):
        return _embedded_read(self._rel)

    def read_text(self, encoding=None, errors=None):
        return _embedded_read(self._rel).decode(encoding or 'utf-8', errors or 'strict')

    def iterdir(self):
        for name in _embedded_listdir(self._rel):
            yield self.joinpath(name)

    def is_file(self):
        return _embedded_stat(self._rel) == 1

    def is_dir(self):
        return _embedded_stat(self._rel) == 2

    def exists(self):
        return _embedded_stat(self._rel) != 0

    def __str__(self):
        if self._rel:
            return _embedded_join(self._root, self._rel.replace('/', _embedded_sep))
        return self._root

    # A program can open the files of the packages in its executable by their
    # paths, as those of a folder, for which files() returns a pathlib.Path.
    __fspath__ = __str__


_as_file_registered = False


def _register_as_file():
    # importlib.resources.as_file copies a Traversable that is not a
    # pathlib.Path to a temporary file whose name has a random prefix. A
    # resource that is read by its name, such as ensurepip's pip wheel, whose
    # file name pip parses, must keep its name, so the embedded files are
    # copied into a temporary directory under their own names.
    global _as_file_registered
    if _as_file_registered:
        return
    _as_file_registered = True
    import contextlib
    import pathlib
    import tempfile
    from importlib.resources import _common

    @contextlib.contextmanager
    def _temp_named_file(path):
        with tempfile.TemporaryDirectory() as directory:
            result = pathlib.Path(directory, path.name)
            result.write_bytes(path.read_bytes())
            yield result

    @_common.as_file.register(_EmbeddedTraversable)
    def _(path):
        if path.is_dir():
            return _common._temp_dir(path)
        return _temp_named_file(path)


class _EmbeddedResourceReader:
    def __init__(self, root, rel):
        self._root = root
        self._rel = rel

    def files(self):
        _register_as_file()
        return _EmbeddedTraversable(self._root, self._rel)

    def open_resource(self, resource):
        return self.files().joinpath(resource).open('rb')

    def resource_path(self, resource):
        raise FileNotFoundError(resource)

    def is_resource(self, resource):
        return self.files().joinpath(resource).is_file()

    def contents(self):
        return (item.name for item in self.files().iterdir())


class _EmbeddedImporter(_bootstrap_external._LoaderBasics):
    def __init__(self, root, prefix):
        self.archive = root
        self.prefix = prefix

    def _modpath(self, fullname):
        return self.prefix + fullname.rpartition('.')[2]

    def _paths(self, fullname):
        modpath = self._modpath(fullname)
        init = modpath + '/__init__.py'
        if _embedded_stat(init) == 1:
            return modpath, init, True
        source = modpath + '.py'
        if _embedded_stat(source) == 1:
            return modpath, source, False
        return modpath, None, False

    def find_spec(self, fullname, target=None):
        modpath, source, ispackage = self._paths(fullname)
        if source is not None:
            return _bootstrap.spec_from_loader(fullname, self, is_package=ispackage)
        if _embedded_stat(modpath) == 2:
            location = _embedded_join(self.archive, modpath.replace('/', _embedded_sep))
            spec = _bootstrap.ModuleSpec(fullname, None, is_package=True)
            spec.submodule_search_locations.append(location)
            return spec
        return None

    def _source_rel(self, fullname):
        modpath, source, ispackage = self._paths(fullname)
        if source is None:
            raise ImportError("can't find embedded module {!r}".format(fullname), name=fullname)
        return modpath, source, ispackage

    def is_package(self, fullname):
        return self._source_rel(fullname)[2]

    def get_filename(self, fullname):
        modpath, source, ispackage = self._source_rel(fullname)
        return _embedded_join(self.archive, source.replace('/', _embedded_sep))

    def get_data(self, pathname):
        root = self.archive.rstrip(_embedded_sep) + _embedded_sep
        path = str(pathname)
        if path == self.archive:
            rel = ''
        elif path.startswith(root):
            rel = path[len(root):].replace(_embedded_sep, '/')
        else:
            raise OSError(0, '', path)
        return _embedded_read(rel)

    def get_source(self, fullname):
        try:
            data = self.get_data(self.get_filename(fullname))
        except OSError as exc:
            raise ImportError('source not available through get_data()', name=fullname) from exc
        return _bootstrap_external.decode_source(data)

    def get_resource_reader(self, fullname):
        modpath, source, ispackage = self._source_rel(fullname)
        if ispackage:
            rel = modpath
        else:
            rel = modpath.rpartition('/')[0]
        return _EmbeddedResourceReader(self.archive, rel)

    def iter_modules(self, prefix=''):
        # The modules and packages of this directory, as (prefix + name,
        # ispkg), for pkgutil.iter_modules, which asks an importer that is
        # not a FileFinder or a zipimporter for them; listed as pkgutil
        # lists a directory of the file system (_iter_file_finder_modules).
        rel = self.prefix.rstrip('/') or '.'
        if _embedded_stat(rel) != 2:
            return
        suffixes = sorted((-len(suffix), suffix) for suffix in (
            _bootstrap_external.SOURCE_SUFFIXES +
            _bootstrap_external.BYTECODE_SUFFIXES +
            _bootstrap_external.EXTENSION_SUFFIXES))

        def modulename(filename):
            # inspect.getmodulename
            for neglen, suffix in suffixes:
                if filename.endswith(suffix):
                    return filename[:neglen]
            return None

        try:
            filenames = sorted(_embedded_listdir(rel))
        except OSError:
            filenames = []
        yielded = {}
        for fn in filenames:
            modname = modulename(fn)
            if modname == '__init__' or modname in yielded:
                continue
            path = self.prefix + fn
            ispkg = False
            if not modname and _embedded_stat(path) == 2 and '.' not in fn:
                modname = fn
                try:
                    dircontents = _embedded_listdir(path)
                except OSError:
                    dircontents = ()
                for subname in dircontents:
                    if modulename(subname) == '__init__':
                        ispkg = True
                        break
                else:
                    continue  # not a package
            if modname and '.' not in modname:
                yielded[modname] = 1
                yield prefix + modname, ispkg

    def _find_children(self):
        # As FileFinder._find_children, for the files of this directory.
        rel = self.prefix.rstrip('/') or '.'
        try:
            names = _embedded_listdir(rel)
        except OSError:
            return
        for name in names:
            if name == '__pycache__':
                continue
            kind = _embedded_stat(self.prefix + name)
            if kind == 2 and '.' not in name:
                yield name
            elif kind == 1 and name.endswith('.py'):
                yield name[:-3]

    def discover(self, parent=None):
        # The specs of the modules of this directory, as FileFinder.discover
        # yields them: PathFinder.discover asks each finder of a path for
        # them, and traceback looks among them for a module with a name like
        # the one that was not found.
        if parent and parent.submodule_search_locations is None:
            raise ValueError(f'{parent} is not a package module')

        module_prefix = f'{parent.name}.' if parent else ''
        for child_name in self._find_children():
            if spec := self.find_spec(module_prefix + child_name):
                yield spec

    def _embedded_pycache_path(self, rel):
        directory, sep, tail = rel.rpartition('/')
        if not tail.endswith('.py'):
            return None
        tag = sys.implementation.cache_tag
        if sys.flags.optimize:
            tag += '.opt-' + str(sys.flags.optimize)
        filename = tail[:-3] + '.' + tag + '.pyc'
        if directory:
            directory += '/'
        return directory + '__pycache__/' + filename

    def _cache_path(self, rel):
        if not _embedded_cache_dir:
            return None
        magic = _imp.pyc_magic_number_token.to_bytes(4, 'little').hex()
        opt = 'opt-' + str(sys.flags.optimize)
        path = _embedded_join(_embedded_cache_dir, magic, opt, rel.replace('/', _embedded_sep))
        if path.endswith('.py'):
            path = path + 'c'
        return path

    def _code_from_pyc_data(self, data, pyc_path, source_path, read_source, fullname,
                            embedded=False):
        if data is None:
            return None
        exc_details = {'name': fullname, 'path': pyc_path}
        try:
            flags = _bootstrap_external._classify_pyc(data, fullname, exc_details)
            if not flags & 0b1:
                raise ImportError('embedded cache is not hash-based', **exc_details)
            check_source = flags & 0b10 != 0
            if (_imp.check_hash_based_pycs != 'never' and
                    (check_source or _imp.check_hash_based_pycs == 'always')):
                source_hash = _imp.source_hash(_imp.pyc_magic_number_token, read_source())
                _bootstrap_external._validate_hash_pyc(data, source_hash, fullname, exc_details)
            if embedded:
                # The library's own bytecode, when the library is part of the
                # executable: unmarshaled from the bytes read and checked
                # above, without the verifier, as the frozen modules are.
                code = _embedded_code(pyc_path, data)
                if code is not None:
                    _bootstrap._verbose_message('code object from {!r}', pyc_path)
                    if source_path is not None:
                        _imp._fix_co_filename(code, source_path)
                    return code
            return _bootstrap_external._compile_bytecode(
                data[16:], name=fullname, bytecode_path=pyc_path,
                source_path=source_path)
        except (ImportError, EOFError):
            return None

    def _code_from_cache(self, cache_path, source_path, read_source, fullname):
        return self._code_from_pyc_data(
            _embedded_cache_read(cache_path), cache_path,
            source_path, read_source, fullname)

    def get_code(self, fullname):
        modpath, rel, ispackage = self._source_rel(fullname)
        source_path = self.get_filename(fullname)
        source_bytes = None

        def read_source():
            nonlocal source_bytes
            if source_bytes is None:
                source_bytes = _embedded_read(rel)
            return source_bytes

        embedded_pyc = self._embedded_pycache_path(rel)
        if embedded_pyc is not None:
            try:
                data = _embedded_read(embedded_pyc)
            except OSError:
                data = None
            code = self._code_from_pyc_data(
                data, embedded_pyc, source_path, read_source, fullname, True)
            if code is not None:
                return code
        cache_path = self._cache_path(rel)
        if cache_path is not None:
            code = self._code_from_cache(cache_path, source_path, read_source, fullname)
            if code is not None:
                return code
        source_bytes = read_source()
        code = _bootstrap._call_with_frames_removed(
            compile, source_bytes, source_path, 'exec', dont_inherit=True)
        if cache_path is not None and not sys.dont_write_bytecode:
            source_hash = _imp.source_hash(_imp.pyc_magic_number_token, source_bytes)
            data = _bootstrap_external._code_to_hash_pyc(code, source_hash, True)
            _embedded_cache_write(cache_path, bytes(data))
        return code


class _EmbeddedFileLoader(_bootstrap_external._LoaderBasics):
    # The loader of a script of the embedded files that a run runs as the
    # __main__ module, as a SourceFileLoader is the loader of a script on
    # disk (set_main_loader): the run of the program of an orochi-compile
    # binary runs its entry with one. path is the script's path at the
    # root.

    def __init__(self, fullname, path):
        self.name = fullname
        self.path = path

    def __eq__(self, other):
        return (self.__class__ == other.__class__ and
                self.__dict__ == other.__dict__)

    def __hash__(self):
        return hash(self.name) ^ hash(self.path)

    def _rel(self, pathname):
        root = _embedded_root.rstrip(_embedded_sep) + _embedded_sep
        path = str(pathname)
        if path.startswith(root):
            return path[len(root):].replace(_embedded_sep, '/')
        raise OSError(0, '', path)

    def get_filename(self, name=None):
        if name is not None and name != self.name:
            raise ImportError('loader for %s cannot handle %s' %
                              (self.name, name), name=name)
        return self.path

    def get_data(self, path):
        return _embedded_read(self._rel(path))

    def get_source(self, fullname):
        path = self.get_filename(fullname)
        try:
            data = self.get_data(path)
        except OSError as exc:
            raise ImportError('source not available through get_data()',
                              name=fullname) from exc
        return _bootstrap_external.decode_source(data)

    def get_code(self, fullname):
        source_path = self.get_filename(fullname)
        return _bootstrap._call_with_frames_removed(
            compile, self.get_data(source_path), source_path, 'exec',
            dont_inherit=True)

    def get_resource_reader(self, fullname):
        rel = self._rel(self.get_filename(fullname))
        return _EmbeddedResourceReader(_embedded_root, rel.rpartition('/')[0])


def _embedded_path_hook(path):
    if not isinstance(path, str):
        raise ImportError('path is not in the embedded standard library')
    root = _embedded_root
    if path == root:
        return _EmbeddedImporter(root, '')
    root = _embedded_root_of(path) or root
    if path == root:
        return _EmbeddedImporter(root, '')
    prefix = root + ('' if root.endswith(_embedded_sep) else _embedded_sep)
    if path.startswith(prefix):
        rel = path[len(prefix):].replace(_embedded_sep, '/').strip('/')
        # A file is no directory of modules: runpy.run_path runs it as a script.
        if rel and '..' not in rel.split('/') and _embedded_stat(rel) != 1:
            return _EmbeddedImporter(root, rel + '/')
    raise ImportError('path is not in the embedded standard library')


sys.path_hooks.insert(0, _embedded_path_hook)
for _path in list(sys.path):
    if _path == _embedded_root or str(_path).startswith(_embedded_root + ('' if _embedded_root.endswith(_embedded_sep) else _embedded_sep)):
        sys.path_importer_cache.pop(_path, None)
del _path
