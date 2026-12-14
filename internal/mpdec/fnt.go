package mpdec

// fntWorthwhile reports whether the number-theoretic transform should be
// used for the product of vectors of the given lengths.
func fntWorthwhile(m, n int) bool { return false }

// mulWordsFNT multiplies through the number-theoretic transform.
func mulWordsFNT(u, v []uint64) []uint64 { return mulWordsKaratsuba(u, v) }

// divWordsDispatch divides u by v (len(v) >= 2, u >= v).
func divWordsDispatch(u, v []uint64) (q, r []uint64) { return divModWordsBase(u, v) }
