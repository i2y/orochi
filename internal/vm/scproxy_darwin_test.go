//go:build darwin

package vm

import "testing"

// TestSCProxyDifferential compares the SystemConfiguration proxy lookup
// and urllib.request's import-time use of the module with CPython on the
// same machine, so both see the same system proxy configuration.
func TestSCProxyDifferential(t *testing.T) {
	checkSameAsCPython(t, `import _scproxy
print('settings', repr(_scproxy._get_proxy_settings()))
print('proxies', repr(_scproxy._get_proxies()))
import urllib.request
print('urllib', urllib.request.getproxies() == _scproxy._get_proxies())
`)
}
