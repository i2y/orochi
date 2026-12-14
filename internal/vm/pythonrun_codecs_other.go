//go:build !darwin && !linux

// The tokenizer's file codecs where the _io module is not built.

package vm

import (
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/tokenizer"
)

// OpenReadline is tokenizer.Codecs.OpenReadline. Without _io there is no
// text stream to decode a file with: the encoding is as unknown as if the
// codec registry had no search function for it, so that the tokenizer
// decodes UTF-8, latin-1 and ASCII itself and reports the others.
func (fe *frontEnd) OpenReadline(encoding string, data []byte) (tokenizer.ReadlineFunc, *pyerr.Exception) {
	return nil, pyerr.New("LookupError", "unknown encoding: "+encoding)
}
