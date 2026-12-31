package web

import "runtime"

// LetOthersRun gives the goroutines that are ready to run their turn when Go has one
// processor for all. An interpreter calls it before every few requests, or before each
// round of its event loop. Go would come to them, too, but late: as long as a request
// wakes the interpreter and the interpreter the next request, it goes on with these, and
// looks for others only at every 61st goroutine that it starts, or when a time slice of
// 10 ms ends. Connections whose requests net/http has not read yet waited for more than
// a second.
//
// With more processors another one takes them. The number can change while the program runs.
func LetOthersRun() {
	if runtime.GOMAXPROCS(0) == 1 {
		runtime.Gosched()
	}
}
