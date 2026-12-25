package vm

import "sync"

// threadChunks keeps the chunks of the thread states that ended with no
// frame pushed, cleared, for the thread states that come after them. Each
// Run of the Go API makes a thread state, as each callback of a C thread
// into PyGILState_Ensure does in CPython, and its first call would
// otherwise allocate a chunk of 32 KiB of localsplus and one of frame
// structs. orochi: CPython's clear_datastack frees the chunks with
// _PyObject_VirtualFree, to the allocator whose next push_chunk reuses
// their memory.
var threadChunks chunkPools

// chunkPools are pools of the chunks of the data stack of the standard size
// (datastackChunkValues), of those that greenlets begin with
// (greenletChunkValues), and of the chunks of frame structs.
type chunkPools struct {
	data     sync.Pool
	greenlet sync.Pool
	frames   sync.Pool
}

// greenletChunkValues is the number of Values in the first chunk of the data
// stack of a greenlet: enough for the calls of most, of which a program can have
// thousands that wait.
const greenletChunkValues = 512

// greenletChunk returns a first chunk for the data stack of a greenlet.
func (p *chunkPools) greenletChunk() *datastackChunk {
	if chunk, _ := p.greenlet.Get().(*datastackChunk); chunk != nil {
		return chunk
	}
	return &datastackChunk{data: make([]Value, greenletChunkValues)}
}

// dataChunk returns a chunk of the data stack of the standard size, after
// previous.
func (p *chunkPools) dataChunk(previous *datastackChunk) *datastackChunk {
	chunk, _ := p.data.Get().(*datastackChunk)
	if chunk == nil {
		chunk = &datastackChunk{data: make([]Value, datastackChunkValues)}
	}
	chunk.previous = previous
	return chunk
}

// frameChunk returns a chunk of frame structs, after previous.
func (p *chunkPools) frameChunk(previous *frameChunk) *frameChunk {
	chunk, _ := p.frames.Get().(*frameChunk)
	if chunk == nil {
		chunk = new(frameChunk)
	}
	chunk.previous = previous
	return chunk
}

// recycle gives the chunks of ts, which runs no Python code any more, back
// to the pools when none of its frames is pushed. Every frame then has
// ended through _PyThreadState_PopFrame, after its frame object, if it had
// one, took a copy of it (take_ownership), so nothing outside ts points
// into the chunks; recycle clears what they hold, so that a pooled chunk
// keeps nothing of ts alive. The chunks of a thread state that ends with
// frames on it (a Go panic through them) are left to Go's collector:
// frame objects may still point at those frames. recycle reports whether it
// took the chunks, which ts then has to let go.
func (p *chunkPools) recycle(ts *ThreadState) bool {
	if ts.currentFrame != nil {
		return false
	}
	if d := ts.datastack; d != nil && (d.previous != nil || d.top != 0) {
		return false
	}
	if f := ts.framestack; f != nil && (f.previous != nil || f.top != 0) {
		return false
	}
	for _, chunk := range [...]*datastackChunk{ts.datastack, ts.spareChunk} {
		if chunk == nil {
			continue
		}
		pool := &p.data
		switch len(chunk.data) {
		case datastackChunkValues:
		case greenletChunkValues:
			pool = &p.greenlet
		default:
			continue
		}
		// The slots at and above dirty hold nothing (datastackChunk).
		clear(chunk.data[:max(chunk.dirty, chunk.top)])
		chunk.previous, chunk.top, chunk.dirty = nil, 0, 0
		pool.Put(chunk)
	}
	for chunk := ts.frameChunks; chunk != nil; {
		next := chunk.next
		clear(chunk.frames[:chunk.usedAbove()])
		chunk.previous, chunk.next, chunk.top = nil, nil, 0
		p.frames.Put(chunk)
		chunk = next
	}
	return true
}
