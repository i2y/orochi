//go:build testcapi

package compiler

// CleanDoc is _PyCompile_CleanDoc, for _testinternalcapi.compiler_cleandoc.
func CleanDoc(doc string) string { return cleanDoc(doc) }
