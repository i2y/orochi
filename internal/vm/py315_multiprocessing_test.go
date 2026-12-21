//go:build darwin || linux

package vm

import "testing"

func TestPy315MultiprocessingDocsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, surfacePrelude+`
import _multiprocessing, inspect
print(_multiprocessing.__doc__)
show('sem_unlink', _multiprocessing.sem_unlink)
S = _multiprocessing.SemLock
show('SemLock', S)
for name in sorted(vars(S)):
    # The members have the docstring '' in C, which PyMemberDef.Doc cannot tell from none.
    if name not in ('__module__', '__doc__', 'handle', 'kind', 'maxvalue', 'name'):
        show(name, vars(S)[name])
print(inspect.signature(S.acquire), inspect.signature(S.__exit__), inspect.signature(S._rebuild))
`)
}
