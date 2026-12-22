from importlib import metadata as _metadata


class _EmbeddedDistribution(_metadata.Distribution):
    # A distribution of the embedded files, as importlib.metadata's
    # PathDistribution is one of a directory of sys.path.

    def __init__(self, info):
        self._info = info

    def read_text(self, filename):
        rel = self._info + '/' + str(filename)
        if _embedded_stat(rel) != 1:
            return None
        return _embedded_read(rel).decode('utf-8')

    def locate_file(self, path):
        return _EmbeddedTraversable(_embedded_root, '').joinpath(path)


def _find_distributions(context=None):
    # A search of given directories does not find what is in none of them.
    if context is not None and 'path' in vars(context):
        return
    name = None if context is None else context.name
    if name is not None:
        name = _metadata.Prepared.normalize(name)
    for entry in _embedded_listdir(''):
        if entry.endswith('.dist-info'):
            dist = _EmbeddedDistribution(entry)
            if name is None or _metadata.Prepared.normalize(dist.metadata['Name']) == name:
                yield dist
