// Translates src/recursion_guard.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

// recursionGuardLimit is RECURSION_GUARD_LIMIT of a release build.
const recursionGuardLimit = 255

// recursionKey is what the guard remembers: the input object, by identity, and
// the node of the validator or serializer tree that is at work on it. The node
// is a *definition.
type recursionKey struct {
	obj  *vm.Object
	n    uint64
	node any
}

func newRecursionKey(obj Value, node any) recursionKey {
	return recursionKey{obj.O, uint64(obj.N), node}
}

// recursionError is RecursionError; recursionOK stands for Ok.
type recursionError uint8

const (
	recursionOK     recursionError = iota
	recursionCyclic                // the object is in itself
	recursionDepth                 // too deep
)

// recursionState is RecursionState: the objects that are being validated or
// serialized through a definition, and the depth.
type recursionState struct {
	// keys are the keys in the order of enter, until there are too many to
	// search; from then on set has them.
	keys  []recursionKey
	set   map[recursionKey]struct{}
	depth int
}

const recursionArraySize = 16

// enter is RecursionGuard::new: it records that node works on obj. When it
// returns recursionOK, the caller calls leave with the same arguments at the
// end, also after an error.
func (s *recursionState) enter(obj Value, node any) recursionError {
	key := newRecursionKey(obj, node)
	if s.set != nil {
		if _, found := s.set[key]; found {
			return recursionCyclic
		}
	} else {
		for i := range s.keys {
			if s.keys[i] == key {
				return recursionCyclic
			}
		}
		if len(s.keys) == recursionArraySize {
			s.set = make(map[recursionKey]struct{}, 2*recursionArraySize)
			for _, k := range s.keys {
				s.set[k] = struct{}{}
			}
			s.keys = nil
		}
	}
	if s.depth >= recursionGuardLimit {
		if s.set != nil {
			// As in the crate, where the key of a failed guard stays.
			s.set[key] = struct{}{}
		}
		return recursionDepth
	}
	s.depth++
	if s.set != nil {
		s.set[key] = struct{}{}
	} else {
		s.keys = append(s.keys, key)
	}
	return recursionOK
}

// leave ends the last enter that has not ended.
func (s *recursionState) leave(obj Value, node any) {
	s.depth--
	if s.set != nil {
		delete(s.set, newRecursionKey(obj, node))
		return
	}
	last := len(s.keys) - 1
	s.keys[last] = recursionKey{}
	s.keys = s.keys[:last]
}

// incrDepth is incr_depth: it reports whether the limit is reached; if not,
// the caller calls decrDepth at the end.
func (s *recursionState) incrDepth() bool {
	if s.depth >= recursionGuardLimit {
		return true
	}
	s.depth++
	return false
}

// decrDepth is decr_depth.
func (s *recursionState) decrDepth() { s.depth-- }

// atDepthLimit is at_depth_limit.
func (s *recursionState) atDepthLimit() bool { return s.depth >= recursionGuardLimit }
