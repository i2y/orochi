import os, sys
expected = os.getcwd()
if sys.flags.safe_path:
    expected = None
path0 = getattr(sys, '_path0', '<missing>')
print('path0', repr(path0), path0 == expected)
print('argv0', repr(sys.argv[0]))
print('firstmatch', bool(sys.path) and sys.path[0] == expected)
