//go:build darwin || linux

// Tests of the _csv module (csvmodule.go), whose programs run with
// orochi and with CPython 3.14 (checkSameAsCPython), which must print
// the same.

package vm

import "testing"

// csvPrelude defines the helpers of the _csv tests.
const csvPrelude = `import _csv, io
class X:
    def __str__(self):
        return 'X!'
def show(f, *args, **kw):
    try:
        r = f(*args, **kw)
    except Exception as e:
        print(type(e).__name__, e)
    else:
        print(repr(r))
def rd(*args, **kw):
    try:
        return list(_csv.reader(*args, **kw))
    except Exception as e:
        return type(e).__name__ + ': ' + str(e)
def wr(rows, *args, **kw):
    s = io.StringIO()
    try:
        w = _csv.writer(s, *args, **kw)
        for row in rows:
            w.writerow(row)
    except Exception as e:
        return type(e).__name__ + ': ' + str(e)
    return s.getvalue()
`

// TestCsvModule compares the module's interface with CPython's: names,
// constants, error type and the documentation of the functions.
func TestCsvModule(t *testing.T) {
	checkSameAsCPython(t, csvPrelude+`
print(sorted(k for k in vars(_csv) if not k.startswith('__')))
print(_csv.QUOTE_MINIMAL, _csv.QUOTE_ALL, _csv.QUOTE_NONNUMERIC, _csv.QUOTE_NONE, _csv.QUOTE_NOTNULL if hasattr(_csv, 'QUOTE_NOTNULL') else '-')
print(_csv.Error, _csv.Error.__mro__[:2], type(_csv.Error))
print(repr(_csv.__doc__))
print(repr(_csv.reader.__doc__), repr(_csv.reader.__text_signature__))
print(repr(_csv.writer.__doc__))
print(_csv.reader.__name__, _csv.writer.__name__, _csv.Dialect.__name__)
print(repr(_csv.Dialect.__doc__))
print(_csv._dialects is _csv._dialects, type(_csv._dialects))
print(sorted(_csv.list_dialects()))
show(_csv.field_size_limit)
print(_csv.field_size_limit())
show(_csv.field_size_limit, 'x')
print(_csv.field_size_limit(100), _csv.field_size_limit())
_csv.field_size_limit(2**31 * 2)
print(_csv.field_size_limit())
`)
}

// TestCsvReader compares the parser: the rows it makes of the inputs,
// the dialect arguments and the errors of the data and the arguments.
func TestCsvReader(t *testing.T) {
	checkSameAsCPython(t, csvPrelude+`
print(rd([]))
print(rd(['']))
print(rd(['a,b,c']))
print(rd(['a,b', '1,2']))
print(rd(['"a",b']), rd(['"a""b",c']))
print(rd(['a,', ',b', ',']))
print(rd(['a\r\nb,c']))
print(rd(['"a\nb",c']))
print(rd(['a,b'], delimiter=';'))
print(rd(['a;b'], delimiter=';'))
print(rd(['a\tb'], delimiter='\t'))
print(rd(['aXXb'], delimiter='XX'))
print(rd(['a b'], delimiter=' ', skipinitialspace=True))
print(rd(['a, b'], skipinitialspace=True))
print(rd(['"a" ,b'], skipinitialspace=True))
print(rd(['a,,b'], strict=True))
print(rd(['"a,b'], strict=True))
print(rd(['"a"b,c']))
print(rd(['"a"b,c'], strict=True))
print(rd(['ab,c'], quotechar=None))
print(rd(['a"b,c'], quotechar=None))
print(rd(['ab'], doublequote=False))
print(rd(['"a"b'], doublequote=False))
print(rd(['"a""b"'], doublequote=False))
print(rd(['a\\,b'], escapechar='\\'))
print(rd(['"a\\"b"'], escapechar='\\'))
print(rd(42))
print(rd([42]))
print(rd(['a', 42]))
print(rd(['a', None]))
it = _csv.reader(['a,b', '1,2'])
print(next(it), next(it))
show(next, it)
print(type(_csv.reader([])), type(_csv.reader([])).__name__)
print(rd(['a,b'], dialect='excel'))
show(_csv.reader, ['a'], unknown=1)
show(_csv.reader, ['a'], delimiter='')
print(rd(['a,b'], quoting=_csv.QUOTE_NONE))
print(rd(['"a",b'], quoting=_csv.QUOTE_NONE))
`)
}

// TestCsvWriter compares the writer: the rows it writes, the quoting
// styles and the errors of the arguments.
func TestCsvWriter(t *testing.T) {
	checkSameAsCPython(t, csvPrelude+`
print(repr(wr([])))
print(repr(wr([[]])))
print(repr(wr([['a', 'b'], ['1', '2']])))
print(repr(wr([['a,b', 'c"d', 'e\nf']])))
print(repr(wr([[1, 2.5, None, True]])))
print(repr(wr([['a']], quoting=_csv.QUOTE_ALL)))
print(repr(wr([[1, 'a']], quoting=_csv.QUOTE_NONNUMERIC)))
print(repr(wr([['a,b']], quoting=_csv.QUOTE_NONE)))
print(repr(wr([['a,b']], quoting=_csv.QUOTE_NONE, escapechar='\\')))
print(repr(wr([['a']], quoting=_csv.QUOTE_ALL, escapechar='\\')))
print(repr(wr([['a']], delimiter=';')))
print(repr(wr([['a', 'b']], delimiter='\t')))
print(repr(wr([['a']], lineterminator='\n')))
print(repr(wr([['a']], lineterminator='')))
print(repr(wr([['a']], lineterminator='xx')))
print(repr(wr([['a', None]], quoting=_csv.QUOTE_NOTNULL) if hasattr(_csv, 'QUOTE_NOTNULL') else '-'))
print(repr(wr([['a', None]], quoting=_csv.QUOTE_STRINGS) if hasattr(_csv, 'QUOTE_STRINGS') else '-'))
print(repr(wr([[1, 'a']], quoting=_csv.QUOTE_STRINGS) if hasattr(_csv, 'QUOTE_STRINGS') else '-'))
print(repr(wr([[b'x', 'y']])))
print(repr(wr([['a']], quotechar='xx')))
show(_csv.writer, io.StringIO(), unknown=1)
s = io.StringIO()
w = _csv.writer(s)
print(type(w), w.writerow(['a', 'b']), repr(s.getvalue()))
w.writerows([['1'], ['2']])
print(repr(s.getvalue()))
show(w.writerow, 'abc')
print(repr(s.getvalue()))
show(w.writerow, [1, 'a', 2.5, None])
print(repr(s.getvalue()))
s2 = io.StringIO()
w2 = _csv.writer(s2)
r = w2.writerow([_csv.Error('x')]) if False else 0
show(w.writerow, [X()])
print(repr(s.getvalue()[-6:]))
`)
}

// TestCsvDialects compares the dialect registry: registering, getting
// and removing dialects, the Dialect type and inheritance.
func TestCsvDialects(t *testing.T) {
	checkSameAsCPython(t, csvPrelude+`
_csv.register_dialect('t1', delimiter=';', quoting=_csv.QUOTE_ALL)
d = _csv.get_dialect('t1')
print(d.delimiter, d.quoting, d.lineterminator, d.quotechar, d.doublequote, d.skipinitialspace, d.escapechar, d.strict)
print(rd(['a;b'], dialect='t1'))
print(repr(wr([['a']], dialect='t1')))
print(sorted(_csv.list_dialects()))
_csv.unregister_dialect('t1')
print(sorted(_csv.list_dialects()))
show(_csv.get_dialect, 't1')
show(_csv.unregister_dialect, 't1')
show(_csv.register_dialect, 'excel')
show(_csv.register_dialect, 5)
show(_csv.get_dialect, 5)
class D(_csv.Dialect):
    delimiter = '|'
    quotechar = '"'
    lineterminator = '\r\n'
    quoting = _csv.QUOTE_MINIMAL
    doublequote = True
    skipinitialspace = False
    escapechar = None
    strict = False
_csv.register_dialect('t2', dialect=D)
print(rd(['a|b'], dialect='t2'))
_csv.unregister_dialect('t2')
_csv.register_dialect('t3', delimiter='|')
print(rd(['a|b'], dialect='t3'))
_csv.unregister_dialect('t3')
try:
    inst = _csv.Dialect()
except Exception as e:
    print(type(e).__name__, e)
else:
    print(type(inst).__name__)
d2 = _csv.get_dialect('excel')
print(type(d2), d2.delimiter, d2.quoting)
print(rd(['a,b'], dialect=d2))
print(repr(wr([['a,b']], dialect=d2)))
show(rd, ['a'], dialect='nosuch')
`)
}

// TestCsvIteratorAdvancesReader checks a reader whose iterator calls the
// reader and then ends, where CPython appends to a NULL list.
func TestCsvIteratorAdvancesReader(t *testing.T) {
	checkRaisesHere(t, `
import _csv
class Lines:
    def __init__(self): self.n = 0
    def __iter__(self): return self
    def __next__(self):
        self.n += 1
        if self.n == 1: return 'a,"b'
        if self.n == 2:
            t(next, r)
            raise StopIteration
        if self.n == 3: return 'c,"d'
        if self.n == 5: return 'e,f'
        raise StopIteration
def t(f, *args):
    try: print(f(*args))
    except Exception as e: print(type(e).__name__, e)
r = _csv.reader(Lines())
t(next, r)
t(next, r)
t(next, r)
`, `['c', 'd']
Error iterator has already advanced the reader
['e', 'f']
StopIteration 
`)
}
