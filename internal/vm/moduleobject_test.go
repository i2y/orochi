package vm

// Differential tests of modules (moduleobject.go).

import "testing"

// TestModuleOriginShadowing checks the message of a failed attribute lookup
// on a module whose origin cannot be encoded or has a null character. It runs
// without -P, with which the origin is not looked at.
func TestModuleOriginShadowing(t *testing.T) {
	runWithArgs(t, []string{"-s", "-B"}, `
import os, sys, types

class Spec:
    pass

def show(origin, initializing):
    m = types.ModuleType('nm')
    m.__spec__ = s = Spec()
    s.origin = origin
    s.has_location = True
    s._initializing = initializing
    try:
        m.attr
    except Exception as e:
        print(type(e).__name__, ascii(str(e)).replace(os.getcwd(), 'CWD'))

long = 'a' * 5000
for origin in ('/a\udc80/b.py', '/a\ud800/b.py', '/a\0/b.py', '\0', '/a/\0', '/\xe9/b.py',
               '/\U0001f600/__init__.py', '', 'nosep', '__init__.py', '/__init__.py',
               '/' + long + '/b.py', '/' + long + '/__init__.py',
               os.getcwd() + '/b\udc80.py', os.getcwd() + '/b.py',
               os.getcwd() + '/p\udc80/__init__.py', os.getcwd() + '/json.py'):
    show(origin, True)
    show(origin, False)
`)
}
