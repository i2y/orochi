package vm

// fastIterKind tags the built-in iterator types whose next step FOR_ITER
// takes in evalFast. evalFast switches on the tag, which Go compiles to a
// jump table, so an iterator of any other type (a generator, enumerate,
// zip, dict items) pays one bounds check on its way to the driver, where a
// chain of type comparisons would cost it one comparison per kind. Only
// types that cannot be subclassed carry a tag, so the tag is exact.
type fastIterKind uint8

const (
	fastIterNone fastIterKind = iota
	fastIterList
	fastIterRange
	fastIterTuple
	fastIterDictKeys
	fastIterDictValues
	fastIterStr
	fastIterBytes
	fastIterByteArray
	fastIterSet
	fastIterListReversed
)
