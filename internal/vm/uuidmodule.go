// Modules/_uuidmodule.c of CPython 3.15.3: the _uuid module.
//
// orochi: C's module calls the system's uuid functions. Here they are:
//   - darwin (uuidmodule_darwin.go): libSystem's uuid_generate_time.
//   - linux (uuidmodule_linux.go): a function that does what the manual
//     page uuid_generate_time_safe(3) says, with the generator below. No
//     other process takes part, so the status is always -1, that the UUID
//     was not generated in a multiprocessing-safe way.
//   - windows (uuidmodule_windows.go): rpcrt4's UuidCreateSequential.
//
// In a sandbox, no UUID shows the MAC address of the host: on darwin and
// linux the node is random there.

package vm

import (
	"crypto/rand"
	"encoding/binary"
	"sync"
	"time"
)

// uuid_time_state is a generator of UUIDs of version 1 (RFC 9562, section
// 5.1), which keeps their times apart as uuid1() of Lib/uuid.py does. It is
// the run's (_PyRuntimeState.uuid). The clock sequence is random, instead of
// one in stable storage, and stays the same for the run.
type uuid_time_state struct {
	mu             sync.Mutex
	started        bool
	node           [6]byte
	clock_seq      uint16
	last_timestamp uint64
}

// uuid_random_node returns a random node with the multicast bit set (RFC
// 9562, section 6.10), which no address of a network card has.
func uuid_random_node() (node [6]byte) {
	rand.Read(node[:])
	node[0] |= 0x01
	return node
}

// generate_time returns the bytes of a new UUID, made at the time now.
// get_node returns the node the first time.
func (st *uuid_time_state) generate_time(now time.Time, get_node func() [6]byte) (out [16]byte) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.started {
		var seq [2]byte
		rand.Read(seq[:])
		st.clock_seq = binary.BigEndian.Uint16(seq[:])
		st.node = get_node()
		st.started = true
	}

	// 0x01b21dd213814000 is the number of 100-ns intervals between the
	// UUID epoch 1582-10-15 00:00:00 and the Unix epoch 1970-01-01 00:00:00.
	timestamp := uint64(now.UnixNano()/100) + 0x01b21dd213814000
	if timestamp <= st.last_timestamp {
		timestamp = st.last_timestamp + 1
	}
	st.last_timestamp = timestamp

	const version, variant = 1, 0b10
	binary.BigEndian.PutUint32(out[0:], uint32(timestamp))                        // time_low
	binary.BigEndian.PutUint16(out[4:], uint16(timestamp>>32))                    // time_mid
	binary.BigEndian.PutUint16(out[6:], version<<12|uint16(timestamp>>48)&0x0fff) // ver, time_high
	binary.BigEndian.PutUint16(out[8:], variant<<14|st.clock_seq&0x3fff)          // var, clock_seq
	copy(out[10:], st.node[:])
	return out
}

func uuid_exec(ts *ThreadState, module Value) int {
	if PyModule_AddIntConstant(ts, module, "has_uuid_generate_time_safe", uuid_has_generate_time_safe) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, module, "has_stable_extractable_node", uuid_has_stable_node()) < 0 {
		return -1
	}
	return 0
}

// uuidmodule is the definition of the _uuid module.
var uuidmodule = PyModuleDef{
	MName:    "_uuid",
	MMethods: uuid_methods,
	MExec:    uuid_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__uuid makes the _uuid module.
func PyInit__uuid(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &uuidmodule)
}

func init() {
	PyImport_AppendInittab("_uuid", PyInit__uuid)
}
