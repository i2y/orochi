// The linux part of uuidmodule.go: uuid_generate_time_safe, from its manual
// page (uuid_generate(3)): a UUID of the current time and the local
// ethernet MAC address, if there is one, and a status that says whether it
// was generated in a safe manner.

package vm

import (
	"net"
	"time"
)

const uuid_has_generate_time_safe = 1

// uuid_has_stable_node is HAVE_UUID_GENERATE_TIME_SAFE_STABLE_MAC, which
// configure defines where the machine that builds CPython has a network
// card. orochi: on a machine without one, uuid.getnode() is then the random
// node of the run, a value like the one that it would make itself.
func uuid_has_stable_node() int64 { return 1 }

// uuid_get_node returns the address of a network interface, a universally
// administered one if there is one, as uuid.getnode() prefers
// (_is_universal of Lib/uuid.py), or a random node.
func uuid_get_node() [6]byte {
	var local []byte
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		mac := iface.HardwareAddr
		if len(mac) != 6 || iface.Flags&net.FlagLoopback != 0 || [6]byte(mac) == ([6]byte{}) {
			continue
		}
		if mac[0]&0x02 == 0 {
			return [6]byte(mac)
		}
		if local == nil {
			local = mac
		}
	}
	if local != nil {
		return [6]byte(local)
	}
	return uuid_random_node()
}

func py_uuid_generate_time_safe(ts *ThreadState, _ Value) Value {
	get_node := uuid_get_node
	if ts.interp.sandbox != nil {
		get_node = uuid_random_node
	}
	uuid := ts.interp.runtime.uuid.generate_time(time.Now(), get_node)
	return PyTuple_Pack(PyBytes_FromString(string(uuid[:])), PyLong_FromLong(-1))
}

var uuid_methods = []PyMethodDef{
	{MlName: "generate_time_safe", MlMeth: methNoargs(py_uuid_generate_time_safe), MlFlags: METH_NOARGS},
}
