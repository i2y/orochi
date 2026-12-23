// Package greenlet adds greenlet, coroutines that switch to one another from
// any depth of calls, to the interpreters of a Go program that embeds orochi.
// Import it for its effect:
//
//	import _ "github.com/i2y/orochi/greenlet"
//
// Every interpreter that the program opens after that can import greenlet 3.5.6,
// whose module is written in Go and whose Python file is part of the program.
// SQLAlchemy needs it for its asyncio extension.
//
// A greenlet is a goroutine. The Python code of one thread, or of one Run, still
// runs one piece at a time. But a Go function that Python code calls in a
// greenlet other than the main one runs on another goroutine than the one that
// called Run, and so perhaps on another thread of the operating system: a
// program that called runtime.LockOSThread for its Go functions must send their
// work back to the locked goroutine. The Thread that the function gets is valid
// there. If the function panics, the panic goes on where Run was called, with a
// [Panic] as its value. A call of runtime.Goexit ends the goroutine of Run too.
//
// The greenlets that wait when a Run ends get the exception GreenletExit, so that
// their finally blocks run, and are gone. In a Run that is cancelled, or that has
// used up its steps, they get the KeyboardInterrupt that its other code got, and
// their handlers have what is left of the same grace. Interpreter.Close ends them
// without running their code. The Executes of an Executor are parts of one
// thread, which keeps its greenlets from one to the next.
//
// The orochi command imports this package, unless it is built with the tag
// orochi_nogreenlet. A program that does not import it holds nothing of it.
package greenlet

import (
	_ "github.com/i2y/orochi/internal/greenlet"
	"github.com/i2y/orochi/internal/vm"
)

// Panic is the value of a panic that began in a Go function called in a greenlet
// other than the main one: the value and the stack of the original panic.
type Panic = vm.GreenletPanic
