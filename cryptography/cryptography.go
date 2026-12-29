// Package cryptography adds the package cryptography to the interpreters of a
// Go program that embeds orochi. Import it for its effect:
//
//	import _ "github.com/i2y/orochi/cryptography"
//
// Every interpreter that the program opens after that can import cryptography
// 46.0.3, whose Python files are part of the program and whose compiled module
// is written in Go, over Go's crypto packages. A cryptography that is on
// Options.Path comes first.
//
// It has the hashes, HMAC, HKDF and HKDFExpand, AESGCM, and RSA: keys, their
// serialization, signatures and encryption. The rest of the package raises
// cryptography.exceptions.UnsupportedAlgorithm, as the package does for what
// the library below it does not have, and cryptography.x509 cannot be imported.
//
// The orochi command imports this package, unless it is built with the tag
// orochi_nocryptography. A program that does not import it holds nothing of it.
package cryptography

import (
	_ "github.com/i2y/orochi/internal/cryptography"
)
