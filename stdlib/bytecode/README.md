# The compiled bytecode of the embedded standard library

Release commits put `lib-pyc.zip` here: the pyc files of the sources in `../lib.zip`, compiled by
`go generate ./stdlib` (tools/gen-stdlib-code) and named as the importer looks for them, such as
`json/__pycache__/__init__.orochi-314.pyc`. Package stdlib then serves them over the sources.

git ignores the file, so other commits have only this README, and the importer compiles the
embedded sources instead. See "Making a release" in docs/go-api.md.

The package embeds this directory (`//go:embed all:bytecode`), and the pattern must match a file:
this README is that file when `lib-pyc.zip` is absent.
