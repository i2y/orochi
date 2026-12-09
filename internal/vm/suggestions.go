// Translates Python/suggestions.c of CPython 3.14.6: the "Did you mean"
// suggestions of AttributeError, NameError and ImportError messages.

package vm

import "math"

const (
	MAX_CANDIDATE_ITEMS = 750
	MAX_STRING_SIZE     = 40

	MOVE_COST = 2
	CASE_COST = 1
)

// LEAST_FIVE_BITS returns the five low bits of n.
func LEAST_FIVE_BITS(n byte) byte { return n & 31 }

// substitution_cost is the cost of replacing a with b.
func substitution_cost(a, b byte) int {
	if LEAST_FIVE_BITS(a) != LEAST_FIVE_BITS(b) {
		// Not the same, not a case flip.
		return MOVE_COST
	}
	if a == b {
		return 0
	}
	if 'A' <= a && a <= 'Z' {
		a += 'a' - 'A'
	}
	if 'A' <= b && b <= 'Z' {
		b += 'a' - 'A'
	}
	if a == b {
		return CASE_COST
	}
	return MOVE_COST
}

// levenshtein_distance calculates the Levenshtein distance between a and
// b, or returns max_cost + 1 once it exceeds max_cost.
func levenshtein_distance(a, b string, maxCost int, buffer []int) int {
	// Trim away common affixes.
	for len(a) != 0 && len(b) != 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) != 0 && len(b) != 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	if len(a) == 0 || len(b) == 0 {
		return (len(a) + len(b)) * MOVE_COST
	}
	if len(a) > MAX_STRING_SIZE || len(b) > MAX_STRING_SIZE {
		return maxCost + 1
	}
	// Prefer shorter buffer
	if len(b) < len(a) {
		a, b = b, a
	}
	// quick fail when a match is impossible.
	if (len(b)-len(a))*MOVE_COST > maxCost {
		return maxCost + 1
	}
	// Instead of producing the whole traditional len(a)-by-len(b) matrix,
	// we can update just one row in place. Initialize the buffer row
	tmp := MOVE_COST
	for i := 0; i < len(a); i++ {
		// cost from b[:0] to a[:i+1]
		buffer[i] = tmp
		tmp += MOVE_COST
	}
	result := 0
	for bIndex := 0; bIndex < len(b); bIndex++ {
		code := b[bIndex]
		// cost(b[:b_index], a[:0]) == b_index * MOVE_COST
		result = bIndex * MOVE_COST
		distance := result
		minimum := math.MaxInt
		for index := 0; index < len(a); index++ {
			// 1) Previous distance in this row is cost(b[:b_index], a[:index])
			substitute := distance + substitution_cost(code, a[index])
			// 2) cost(b[:b_index], a[:index+1]) from previous row
			distance = buffer[index]
			// 3) existing result is cost(b[:b_index+1], a[index])
			insertDelete := min(result, distance) + MOVE_COST
			result = min(insertDelete, substitute)
			// cost(b[:b_index+1], a[:index+1])
			buffer[index] = result
			if result < minimum {
				minimum = result
			}
		}
		if minimum > maxCost {
			// Everything in this row is too big, so bail early.
			return maxCost + 1
		}
	}
	return result
}

// _Py_CalculateSuggestions returns the item of the list dir closest to
// name, or NULL when none is close enough (or on error).
func _Py_CalculateSuggestions(ts *ThreadState, dir, name Value) Value {
	items := asList(dir).ObItem
	if len(items) >= MAX_CANDIDATE_ITEMS {
		return NULL
	}
	suggestionDistance := math.MaxInt
	suggestion := NULL
	nameStr, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(name))
	if !ok {
		return NULL
	}
	buffer := make([]int, MAX_STRING_SIZE)
	for _, item := range items {
		if _PyUnicode_Equal(asStr(name), asStr(item)) {
			continue
		}
		itemStr, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(item))
		if !ok {
			return NULL
		}
		// No more than 1/3 of the involved characters should need changed.
		maxDistance := (len(nameStr) + len(itemStr) + 3) * MOVE_COST / 6
		// Don't take matches we've already beaten.
		maxDistance = min(maxDistance, suggestionDistance-1)
		currentDistance := levenshtein_distance(nameStr, itemStr, maxDistance, buffer)
		if currentDistance > maxDistance {
			continue
		}
		if suggestion.IsNULL() || currentDistance < suggestionDistance {
			suggestion = item
			suggestionDistance = currentDistance
		}
	}
	return suggestion
}

// _Py_UTF8_Edit_Cost returns the Levenshtein distance between the strs a
// and b, up to max_cost (-1: unbounded), or -1 on error.
func _Py_UTF8_Edit_Cost(ts *ThreadState, a, b Value, maxCost int) int {
	utf8A, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(a))
	if !ok {
		return -1
	}
	utf8B, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(b))
	if !ok {
		return -1
	}
	if maxCost == -1 {
		maxCost = MOVE_COST * max(len(utf8A), len(utf8B))
	}
	if utf8A == utf8B {
		// Both strings are the same (by identity)
		return 0
	}
	return levenshtein_distance(utf8A, utf8B, maxCost, make([]int, MAX_STRING_SIZE))
}
