#!/bin/sh
# Runs the go command with the regcheck build of orochi, which checks each access of
# the evaluation loops to a register of a frame (internal/vm/regcheck_on.go):
#
#   tools/regcheck.sh test -run 'TestPrograms' ./internal/vm
#   tools/regcheck.sh build -o /tmp/orochi-regcheck ./cmd/orochi
#
# It runs in the root of the repository. Python code takes 10 to 50 times as long, and a
# difference ends the process; with OROCHI_REGCHECK_OUT=<file>, an absolute path, each
# kind of difference is added to that file instead.
#
# GO names the go command (default: go).
set -eu
[ $# -ge 1 ] || { echo "usage: $0 <go command> [arguments]" >&2; exit 2; }
cd "$(dirname "$0")/.."
copies=$(mktemp -d)
trap 'rm -rf "$copies"' EXIT
${GO:-go} run ./tools/regcheckgen "$copies"
command=$1
shift
# The sweeps before calls (OROCHI_FRAMESTRESS=both) would take most of the time.
OROCHI_FRAMESTRESS=${OROCHI_FRAMESTRESS:-poison}
export OROCHI_FRAMESTRESS
${GO:-go} "$command" -tags framestress,regcheck -overlay "$copies/overlay.json" "$@"
