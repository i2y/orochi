import os as _os
import pathlib as _pathlib
from importlib import metadata as _metadata


class _EmbeddedDistribution(_metadata.Distribution):
    # A distribution of the embedded files, as importlib.metadata's
    # PathDistribution is one of a directory of sys.path.

    def __init__(self, info):
        self._info = info
        self._parent = info.rpartition('/')[0]
        # pip reads _path of a PathDistribution, for the location that its
        # messages show and to see that the environment does not own the files.
        self._path = _pathlib.Path(_embedded_root, info)

    def read_text(self, filename):
        rel = self._info + '/' + str(filename)
        if _embedded_stat(rel) != 1:
            return None
        return _embedded_read(rel).decode('utf-8')

    def locate_file(self, path):
        return _EmbeddedTraversable(_embedded_root, self._parent).joinpath(path)


def _find_distributions(context, first):
    # A search of given directories finds the packages with the directory of the
    # standard library, in which theirs is. So pip, which asks for one entry of
    # sys.path after the other, sees them installed outside of the environment.
    # A package of the same name that an import finds first, because it is on
    # sys.path, hides the one here. In a search without directories it comes
    # before the one here by itself, unless this finder is before the PathFinder
    # (first).
    given = context is not None and 'path' in vars(context)
    if given and _os.path.dirname(_embedded_root) not in context.path:
        return
    name = None if context is None else context.name
    if name is not None:
        name = _metadata.Prepared.normalize(name)
    for entry in _embedded_listdir(''):
        if entry.endswith('.dist-info'):
            dist = _EmbeddedDistribution(entry)
            found = _metadata.Prepared.normalize(dist.metadata['Name'])
            if name is not None and name != found:
                continue
            if (given or first) and any(_metadata.MetadataPathFinder.find_distributions(
                    _metadata.DistributionFinder.Context(name=found))):
                continue
            yield dist


def _find_program_distributions(dirs, context=None):
    # The distributions of the program of an orochi-compile binary, for the
    # entries of the searched path that are in dirs, as MetadataPathFinder finds
    # those of a directory: by the name of their .dist-info or .egg-info.
    import sys

    path = sys.path if context is None else context.path
    name = None if context is None else context.name
    if name is not None:
        name = _metadata.Prepared.normalize(name)
    for entry in path:
        entry = str(entry)
        root = _embedded_root_of(entry)
        if root is None:
            continue
        rel = entry[len(root):].replace(_embedded_sep, '/').strip('/')
        if rel not in dirs:
            continue
        for info in _embedded_listdir(rel):
            stem, _, suffix = info.rpartition('.')
            if suffix.lower() not in ('dist-info', 'egg-info') or _embedded_stat(rel + '/' + info) != 2:
                continue
            if name is None or name == _metadata.Prepared.normalize(stem.partition('-')[0]):
                yield _EmbeddedDistribution(rel + '/' + info)
