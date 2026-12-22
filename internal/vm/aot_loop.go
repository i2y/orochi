package vm

// The loops of compiled code: the interpreter enters the Go code of a loop
// where a JUMP_BACKWARD goes back to the loop's header, in the frame that
// runs the code, whatever kind of code it is: a function, a generator, a
// module.
//
// orochi: none of this is CPython's.

// AOTLoop is a compiled loop of a code object; see aotrt.Loop.
type AOTLoop struct {
	Header int
	Back   []int
	Enter  func(ts *ThreadState, frame *AOTFrame) int
}

// The results of AOTLoop.Enter that are not an instruction.
const (
	// AOTLoopRefused: the code did nothing.
	AOTLoopRefused = -1
	// AOTLoopRaised: the instruction at instrPtr raised.
	AOTLoopRaised = -2
)
