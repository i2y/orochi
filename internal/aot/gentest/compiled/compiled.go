// Package compiled is the Go that internal/aot.Generate writes for the
// corpus of package gentest (zz_generated.go, which go generate in
// internal/aot/gentest writes), and the access of the tests to its
// counters. Importing it registers the compiled functions.
package compiled

// Counts are the counts of a function's compiled code: how often it ran,
// stopped and unwound after a callee's error, its stops by instruction:
// before the instruction (StopsAt) and after it, a call that wrote its
// result (AftersAt), and its stops by kind (Kinds, indexed by
// internal/aot.StopKind; every stop has one); and the pending work that it
// did at the checks of the eval breaker, by instruction (PendingAt).
type Counts struct {
	Entries, Stops, Unwinds int64
	StopsAt, AftersAt       []int64
	Kinds                   []int64
	PendingAt               []int64
}

// Names returns module.qualname of the compiled functions, by index.
func Names() []string { return aotCountNames[:] }

// Snapshot returns the counts of each compiled function, by index.
func Snapshot() []Counts {
	c := make([]Counts, len(aotCounts))
	for i := range aotCounts {
		c[i] = Counts{
			Entries:   aotCounts[i][0].Load(),
			Stops:     aotCounts[i][1].Load(),
			Unwinds:   aotCounts[i][2].Load(),
			StopsAt:   make([]int64, len(aotStopsAt[i])),
			AftersAt:  make([]int64, len(aotAftersAt[i])),
			Kinds:     make([]int64, len(aotKinds[i])),
			PendingAt: make([]int64, len(aotPendingAt[i])),
		}
		for k := range aotKinds[i] {
			c[i].Kinds[k] = aotKinds[i][k].Load()
		}
		for pc := range aotStopsAt[i] {
			c[i].StopsAt[pc] = aotStopsAt[i][pc].Load()
			c[i].AftersAt[pc] = aotAftersAt[i][pc].Load()
			c[i].PendingAt[pc] = aotPendingAt[i][pc].Load()
		}
	}
	return c
}

// Entries returns how often the compiled code of function i ran.
func Entries(i int) int64 { return aotCounts[i][0].Load() }

// At returns the stops of the compiled code of function i at instruction
// pc: before it and after it, as Snapshot gives them in StopsAt and
// AftersAt.
func At(i, pc int) (before, after int64) {
	return aotStopsAt[i][pc].Load(), aotAftersAt[i][pc].Load()
}

// PendingAt returns how often the compiled code of function i did the
// pending work of the check of the eval breaker at instruction pc.
func PendingAt(i, pc int) int64 { return aotPendingAt[i][pc].Load() }

// Unwinds returns how often the compiled code of function i unwound its
// frame after an error.
func Unwinds(i int) int64 { return aotCounts[i][2].Load() }

// Reset sets the counts to zero.
func Reset() {
	for i := range aotCounts {
		for j := range aotCounts[i] {
			aotCounts[i][j].Store(0)
		}
		for pc := range aotStopsAt[i] {
			aotStopsAt[i][pc].Store(0)
			aotAftersAt[i][pc].Store(0)
			aotPendingAt[i][pc].Store(0)
		}
		for k := range aotKinds[i] {
			aotKinds[i][k].Store(0)
		}
	}
}

// Sites returns the stops that the compiled code of function i tests: for
// each, the instruction and the kind, sorted.
func Sites(i int) [][2]int { return aotStopSites[i] }

// SetCounting turns the counts on or off (the benchmarks turn them off).
func SetCounting(on bool) { aotCounting = on }
