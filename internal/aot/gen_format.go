package aot

import (
	"bytes"
	"go/format"
	"runtime"
	"sync"
)

// formatPiece is how much of a file formatGo formats at once, in bytes.
const formatPiece = 1 << 18

// formatGo is format.Source for a file of generated Go. The file of a large
// program has millions of lines, and format.Source holds the syntax tree of all
// of them, which takes many times the memory of the text. So the file is
// formatted in pieces, which end where a function ends: nothing that gofmt does
// to a declaration depends on one that a blank line parts from it.
func formatGo(src []byte) ([]byte, error) { return formatPieces(src, formatPiece) }

// formatPieces is formatGo with pieces of at least size bytes.
func formatPieces(src []byte, size int) ([]byte, error) {
	pieces := goPieces(src, size)
	if len(pieces) == 1 {
		return format.Source(src)
	}
	outs, errs := make([][]byte, len(pieces)), make([]error, len(pieces))
	var wg sync.WaitGroup
	next := make(chan int)
	for range min(4, runtime.GOMAXPROCS(0)) {
		wg.Go(func() {
			for i := range next {
				outs[i], errs[i] = format.Source(pieces[i])
			}
		})
	}
	for i := range pieces {
		next <- i
	}
	close(next)
	wg.Wait()
	n := 0
	for i, err := range errs {
		if err != nil {
			// The error of the whole file has the right lines.
			if _, all := format.Source(src); all != nil {
				err = all
			}
			return nil, err
		}
		n += len(outs[i]) + 1
	}
	out := make([]byte, 0, n)
	for i := range outs {
		if i > 0 {
			out = append(out, '\n')
		}
		out = append(append(out, bytes.Trim(outs[i], "\n")...), '\n')
		outs[i] = nil
	}
	return out, nil
}

// goPieces cuts src, a file of Go, into pieces of at least size bytes, but for
// the last. Each one ends with the brace of a declaration that a blank line
// follows, with which the next one begins: format.Source puts "package p;"
// before a piece, and to gofmt a comment on that line is no doc comment. Where
// the text can have such lines elsewhere, in a raw string or in a comment, all of
// it is one piece.
func goPieces(src []byte, size int) [][]byte {
	if bytes.IndexByte(src, '`') >= 0 || bytes.Contains(src, []byte("/*")) {
		return [][]byte{src}
	}
	var pieces [][]byte
	end := []byte("\n}\n\n")
	for len(src) > size {
		i := bytes.Index(src[size:], end)
		if i < 0 {
			break
		}
		n := size + i + len(end) - 1
		if len(bytes.TrimSpace(src[n:])) == 0 {
			break
		}
		pieces = append(pieces, src[:n])
		src = src[n:]
	}
	return append(pieces, src)
}
