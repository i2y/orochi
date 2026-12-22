// Translates Modules/rotatingtree.c and Modules/rotatingtree.h of CPython
// 3.15.3: the binary search trees of the profiler (lsprofmodule.go), which
// move the nodes that are looked up often closer to their root.

package vm

import "unsafe"

// rotating_node_t is a node of a tree. orochi: it is the first field of the
// nodes' structs, which a *rotating_node_t is cast to, as in C.
type rotating_node_t struct {
	key   unsafe.Pointer
	left  *rotating_node_t
	right *rotating_node_t
}

// KEY_LOWER_THAN orders the keys by their addresses. orochi: a key is a
// pointer into Go's heap, whose objects do not move.
func KEY_LOWER_THAN(key1, key2 unsafe.Pointer) bool { return uintptr(key1) < uintptr(key2) }

/* The randombits() function below is a fast-and-dirty generator that
 * is probably irregular enough for our purposes.  Note that it's biased:
 * I think that ones are slightly more probable than zeroes.  It's not
 * important here, though.
 */

// rotating_random is the state of the generator. orochi: C's is one of the
// process with a mutex of its own; here each profiler has one, which the
// GIL of its interpreter protects.
type rotating_random struct {
	random_value  uint32
	random_stream uint32
}

func (r *rotating_random) randombits(bits uint) uint32 {
	if r.random_stream < 1<<bits {
		if r.random_value == 0 { // orochi: the value that C starts with
			r.random_value = 1
		}
		r.random_value *= 1082527
		r.random_stream = r.random_value
	}
	result := r.random_stream & (1<<bits - 1)
	r.random_stream >>= bits
	return result
}

// RotatingTree_Add inserts a new node into the tree. (*root) is modified to
// point to the new root.
func RotatingTree_Add(root **rotating_node_t, node *rotating_node_t) {
	for *root != nil {
		if KEY_LOWER_THAN(node.key, (*root).key) {
			root = &(*root).left
		} else {
			root = &(*root).right
		}
	}
	node.left = nil
	node.right = nil
	*root = node
}

// RotatingTree_Get locates the node with the given key. This is the most
// complicated function because it occasionally rebalances the tree to move
// the resulting node closer to the root.
func RotatingTree_Get(r *rotating_random, root **rotating_node_t, key unsafe.Pointer) *rotating_node_t {
	if r.randombits(3) != 4 {
		/* Fast path, no rebalancing */
		node := *root
		for node != nil {
			if node.key == key {
				return node
			}
			if KEY_LOWER_THAN(key, node.key) {
				node = node.left
			} else {
				node = node.right
			}
		}
		return nil
	}
	pnode := root
	node := *pnode
	if node == nil {
		return nil
	}
	for {
		if node.key == key {
			return node
		}
		rotate := r.randombits(1) == 0
		var next *rotating_node_t
		if KEY_LOWER_THAN(key, node.key) {
			next = node.left
			if next == nil {
				return nil
			}
			if rotate {
				node.left = next.right
				next.right = node
				*pnode = next
			} else {
				pnode = &node.left
			}
		} else {
			next = node.right
			if next == nil {
				return nil
			}
			if rotate {
				node.right = next.left
				next.left = node
				*pnode = next
			} else {
				pnode = &node.right
			}
		}
		node = next
	}
}

// RotatingTree_Enum enumerates all nodes in the tree. The callback enumfn
// should return zero to continue the enumeration, or non-zero to interrupt
// it. A non-zero value is directly returned by RotatingTree_Enum.
func RotatingTree_Enum(root *rotating_node_t, enumfn func(node *rotating_node_t) int) int {
	for root != nil {
		result := RotatingTree_Enum(root.left, enumfn)
		if result != 0 {
			return result
		}
		node := root.right
		result = enumfn(root)
		if result != 0 {
			return result
		}
		root = node
	}
	return 0
}
