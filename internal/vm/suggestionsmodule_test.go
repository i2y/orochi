package vm

import "testing"

// TestSuggestionsModule compares _suggestions with CPython's: the module's
// function, documentation and descriptors, the suggestions and the error
// messages.
func TestSuggestionsModule(t *testing.T) {
	checkSameAsCPython(t, `
import _suggestions

def show(label, f, *args):
    try:
        r = f(*args)
    except Exception as e:
        print(label, type(e).__name__, str(e))
    else:
        print(label, repr(r))

print('names', [k for k in vars(_suggestions) if not k.startswith('__')])
print('module', _suggestions.__name__, repr(_suggestions.__doc__))
f = _suggestions._generate_suggestions
print('func', type(f).__name__, f.__name__, f.__text_signature__)
show('typo', f, ['print', 'input', 'len'], 'pritn')
show('same', f, ['append', 'extend'], 'append')
show('far', f, ['abc'], 'xyz')
show('empty', f, [], 'x')
show('case', f, ['Print'], 'print')
show('closest', f, ['hello', 'help', 'shell'], 'helo')
show('long', f, ['a' * 41], 'a' * 40)
show('many', f, ['x%d' % i for i in range(800)], 'x1')
show('nonstr-list', f, [1], 'x')
show('nonstr-item', f, ['a'], 1)
show('notalist-int', f, 1, 'x')
show('notalist-str', f, 'abc', 'x')
show('notalist-tuple', f, ('print',), 'pritn')
show('subclass-list', f, type('L', (list,), {})(['print']), 'pritn')
show('onearg', f, ['a'])
show('threeargs', f, ['a'], 'x', 'y')
show('noargs', f)
show('unicode', f, ['\u00e9t\u00e9'], '\u00e9t\u00e8')
`)
}
