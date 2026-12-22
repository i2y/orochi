//go:build darwin || linux

package orochi

import (
	"net"
	"strings"
	"testing"
)

// TestSandboxUUIDNode checks that code in a sandbox gets UUIDs with a random
// node, which has the multicast bit that no address of a network card has,
// and not the MAC address of the host.
func TestSandboxUUIDNode(t *testing.T) {
	// The network does not give the address either.
	for _, sandbox := range []Sandbox{{}, {Net: []string{"0.0.0.0/0", "::/0"}}} {
		testSandboxUUIDNode(t, sandbox)
	}
}

func testSandboxUUIDNode(t *testing.T, sandbox Sandbox) {
	t.Helper()
	out := runSandboxed(t, sandbox, nil, nil, `
import _uuid, uuid
nodes = {uuid.uuid1().node, uuid.uuid1().node, uuid.UUID(bytes=_uuid.generate_time_safe()[0]).node}
print(len(nodes), all(n >> 40 & 1 for n in nodes), uuid.getnode() >> 40 & 1)
print(uuid.uuid1().version, uuid.uuid1().variant == uuid.RFC_4122, uuid.uuid1().time < uuid.uuid1().time)
for n in nodes | {uuid.getnode()}:
    print('node', format(n, '012x'))
`)
	if !strings.HasPrefix(out, "1 True 1\n1 True True\n") {
		t.Errorf("got:\n%s", out)
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, iface := range ifaces {
		mac := strings.ReplaceAll(iface.HardwareAddr.String(), ":", "")
		if mac != "" && strings.Contains(out, "node "+mac) {
			t.Errorf("the sandbox shows the address of %s:\n%s", iface.Name, out)
		}
	}
}
