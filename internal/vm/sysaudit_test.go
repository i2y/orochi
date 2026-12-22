package vm

import "testing"

// TestSysAuditCompileEvent compares the audit events of compile(), eval()
// and exec() of a source, a syntax tree and a code object.
func TestSysAuditCompileEvent(t *testing.T) {
	checkSameAsCPython(t, `
import ast, sys, symtable
log = []
def hook(event, args):
    if on and event in ('compile', 'exec'):
        log.append((event, [type(a).__name__ if isinstance(a, (type(show.__code__), ast.AST)) else a for a in args]))
def show(name, f):
    global on
    log.clear()
    on = True
    try:
        f()
    except Exception as e:
        on = False
        print(name, type(e).__name__, e)
    on = False
    print(name, log)
on = False
sys.addaudithook(hook)
tree = ast.parse('1', mode='eval')
code = compile('1', 'c', 'eval')
show('eval', lambda: eval('1'))
show('eval bytes', lambda: eval(b' 2'))
show('eval code', lambda: eval(code))
show('exec', lambda: exec('pass'))
show('exec non-ascii', lambda: exec('x = "\u3042"', {}))
show('exec bytearray', lambda: exec(bytearray(b'pass\n')))
show('compile', lambda: compile('1', 'f\u3042', 'eval'))
show('compile bytes name', lambda: compile('1', b'name', 'single'))
show('compile tree', lambda: compile(tree, 'f', 'eval'))
show('compile to tree', lambda: compile('1', 'f', 'eval', ast.PyCF_ONLY_AST))
show('parse', lambda: ast.parse('a = 1'))
show('error', lambda: compile('a b', 'f', 'exec'))
show('null', lambda: compile('a\0b', 'f', 'exec'))
show('bad mode', lambda: compile('a', 'f', 'other'))
show('symtable', lambda: symtable.symtable('a', 'f', 'exec'))

def refuse(event, args):
    if refusing and event == 'compile':
        raise RuntimeError('refused', args)
refusing = False
sys.addaudithook(refuse)
for f in (lambda: eval('1'), lambda: exec('1'), lambda: compile('1', 'f', 'eval'), lambda: ast.parse('1'),
          lambda: symtable.symtable('1', 'f', 'exec'), lambda: eval(code)):
    refusing = True
    try:
        r = f()
        refusing = False
        print(r)
    except RuntimeError as e:
        refusing = False
        print(e)
`)
}
