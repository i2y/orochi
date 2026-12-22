package vm

import "testing"

// TestStaticStringsShared compares which strings are the same object in
// every interpreter: the ones that CPython allocates statically.
func TestStaticStringsShared(t *testing.T) {
	checkSameAsCPython(t, `
import sys
from concurrent import interpreters
strings = ['<dictcomp>', '<genexpr>', '<lambda>', '<listcomp>', '<module>', '<NULL>', '<setcomp>', '<string>',
           '<unknown>', '}}', '{{', '%%', '.defaults', '.<locals>', '', '.format', '<GC>', '.generic_base',
           'json.decoder', '.kwdefaults', 'list index out of range', '<native>', '1e309', '.type_params', 'utf-8',
           '__init__', '__name__', '_', 'x', '\\n', '\\0', '\\xff', 'a string of this program', '{{}}']
ids = [id(sys.intern(str(s.encode(), 'utf-8'))) for s in strings]
interp = interpreters.create()
interp.prepare_main(strings=tuple(strings), ids=tuple(ids))
interp.exec("""if 1:
    import sys
    for s, i in zip(strings, ids):
        t = sys.intern(str(s.encode(), 'utf-8'))
        print(ascii(s), id(t) == i, sys._is_immortal(t) if id(t) == i else '')
""")
interp.close()
`)
}
