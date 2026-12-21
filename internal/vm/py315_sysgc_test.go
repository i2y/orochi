// Differential tests of gc, sys and _warnings of CPython 3.15: every program runs with orochi
// and with the CPython 3.15 reference; standard output, standard error and
// exit status must match.

package vm

import "testing"

// TestPy315GCGetStats checks the candidates and duration keys that
// gc.get_stats of 3.15 adds to each generation's dictionary. The values
// themselves depend on the run, so only the keys and types are printed.
func TestPy315GCGetStats(t *testing.T) {
	checkSameAsCPython(t, `
import gc
stats = gc.get_stats()
for gen in stats:
    print(sorted(gen.keys()))
    print('candidates type:', type(gen['candidates']).__name__)
    print('duration type:', type(gen['duration']).__name__)
print('done')
`)
}

// --- item 5: sys ---

// TestPy315SysAbiInfo checks sys.abi_info of 3.15.
func TestPy315SysAbiInfo(t *testing.T) {
	checkSameAsCPython(t, `
import sys
print(sys.abi_info)
print(type(sys.abi_info).__name__)
print(sorted(sys.abi_info.__dict__.items()))
print('done')
`)
}

// --- item 5: warnings ---

// TestPy315WarningsCategory checks the category validation of warn of
// 3.15: a type that is no Warning subclass names its class, and other
// objects their type.
func TestPy315WarningsCategory(t *testing.T) {
	checkSameAsCPython(t, `
import warnings
for cat in [int, 1, type, Warning, None]:
    try:
        warnings.warn('x', category=cat)
        print(repr(cat), 'accepted')
    except BaseException as e:
        print(repr(cat) + ':', type(e).__name__, e)
print('done')
`)
}

// TestPy315WarningsModuleGlobals checks the module_globals validation of
// warn_explicit of 3.15.
func TestPy315WarningsModuleGlobals(t *testing.T) {
	checkSameAsCPython(t, `
import warnings
try: warnings.warn_explicit('x', UserWarning, 'f.py', 1, module_globals=42)
except BaseException as e: print('mg int:', type(e).__name__, e)
try: warnings.warn_explicit('x', UserWarning, 'f.py', 1, module_globals=[])
except BaseException as e: print('mg list:', type(e).__name__, e)
print('done')
`)
}

// TestPy315WarningsRegexSetoption checks the /regex/ syntax of the message
// and module fields of -W options of 3.15: a field wrapped in slashes is a
// regular expression, any other field is escaped, and an invalid regular
// expression is an _OptionError.
func TestPy315WarningsRegexSetoption(t *testing.T) {
	checkSameAsCPython(t, `
import warnings
warnings._setoption('error:/this is/')
try:
    warnings.warn('this is regex stuff')
    print('not raised')
except UserWarning:
    print('regex message error fired')
warnings.resetwarnings()
warnings._setoption('error:this is.*')
try:
    warnings.warn('this isXXXX')
    print('literal-no-match ok')
except UserWarning:
    print('UNEXPECTED: literal treated as regex')
warnings.resetwarnings()
try:
    warnings._setoption('error:/[/')
    print('no error')
except warnings._OptionError as e:
    print('OptionError:', e)
try:
    warnings._setoption('ignore:::/(/')
    print('no error2')
except warnings._OptionError as e:
    print('OptionError2:', e)
`)
}

// TestPy315WarningsMatchFilename checks the matching of module names of
// 3.15: with no module a regex module filter matches the file name of the
// warning, its .py stripped, slashes dots, at each dotted position.
func TestPy315WarningsMatchFilename(t *testing.T) {
	checkSameAsCPython(t, `
import warnings
warnings.filterwarnings('error', module=r'tmp\.p101')
try:
    warnings.warn_explicit('direct', UserWarning, 'foo/tmp/p101.py', 5)
    print('no error raised')
except UserWarning as e:
    print('caught:', e)
warnings.resetwarnings()
warnings.filterwarnings('error', module=r'foo')
try:
    warnings.warn_explicit('second', UserWarning, 'foo/tmp/p101.py', 6)
    print('no error2')
except UserWarning as e:
    print('caught2:', e)
warnings.resetwarnings()
warnings.filterwarnings('error', module=r'p101')
try:
    warnings.warn_explicit('third', UserWarning, 'foo/tmp/p101.py', 7)
    print('no error3')
except UserWarning as e:
    print('caught3:', e)
warnings.resetwarnings()
# __init__.py strips to the package name
warnings.filterwarnings('error', module=r'\.pkg$')
try:
    warnings.warn_explicit('init', UserWarning, 'a/pkg/__init__.py', 1)
    print('no error4')
except UserWarning as e:
    print('caught4:', e)
warnings.resetwarnings()
warnings.filterwarnings('error', module=r'pkg')
try:
    warnings.warn_explicit('init2', UserWarning, 'a/pkg/__init__.py', 1)
    print('no error5')
except UserWarning as e:
    print('caught5:', e)
warnings.resetwarnings()
# an empty file name matches as <unknown>
warnings.filterwarnings('error', module=r'<unknown>')
try:
    warnings.warn_explicit('x', UserWarning, '', 1)
    print('no error6')
except UserWarning:
    print('empty-name caught')
warnings.resetwarnings()
# <...> file names match as they are
warnings.filterwarnings('error', module=r'<string>')
try:
    warnings.warn_explicit('y', UserWarning, '<string>', 1)
    print('no error7')
except UserWarning:
    print('bracket caught')
warnings.resetwarnings()
# an exact-string module filter never matches a warning with no module
warnings.filters.insert(0, ('error', None, Warning, 'zzz', 0))
try:
    warnings.warn_explicit('z', UserWarning, 'zzz.py', 1)
    print('exact-str no match, printed')
except UserWarning:
    print('UNEXPECTED exact match')
`)
}
