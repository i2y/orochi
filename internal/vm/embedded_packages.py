import os as _os
import pathlib as _pathlib
from importlib import metadata as _metadata


class _EmbeddedDistribution(_metadata.Distribution):
    # A distribution of the embedded files, as importlib.metadata's
    # PathDistribution is one of a directory of sys.path.

    def __init__(self, info):
        self._info = info
        # pip reads _path of a PathDistribution, for the location that its
        # messages show and to see that the environment does not own the files.
        self._path = _pathlib.Path(_embedded_root, info)

    def read_text(self, filename):
        rel = self._info + '/' + str(filename)
        if _embedded_stat(rel) != 1:
            return None
        return _embedded_read(rel).decode('utf-8')

    def locate_file(self, path):
        return _EmbeddedTraversable(_embedded_root, '').joinpath(path)


def _find_distributions(context=None):
    # A search of given directories finds the packages with the directory of the
    # standard library, in which theirs is. So pip, which asks for one entry of
    # sys.path after the other, sees them installed outside of the environment.
    # A package of the same name that an import finds first, because it is on
    # sys.path, hides the one here.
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
            if given and any(_metadata.MetadataPathFinder.find_distributions(
                    _metadata.DistributionFinder.Context(name=found))):
                continue
            yield dist
