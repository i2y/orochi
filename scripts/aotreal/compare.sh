#!/bin/bash
# Compares a program that uses packages of a folder, compiled by orochi-compile,
# with the same program in the interpreter: stdout, stderr and the exit status.
#
#   go build -o /tmp/orochi ./cmd/orochi
#   go build -o /tmp/orochi-compile ./cmd/orochi-compile
#   scripts/aotreal/compare.sh -b /tmp -s <site-packages> [-d <package>]... program.py <package>...
#
# The packages are folders or modules of the folder that -s names. They are
# copied beside the program, since orochi-compile compiles what lies there. The
# files of a package that are no Python code are in the binary only with -d.
# Nothing is installed or downloaded. The binary runs twice, the second time
# with GOGC=20, which moves the garbage collections to other places. Folder
# names and addresses are masked. A program for it prints the same each time:
# no times, no order of a set, no count that depends on a weak reference.
set -u
usage() { sed -n '2,16s/^# \{0,1\}//p' "$0" >&2; exit 2; }
bin= site= data=()
while getopts b:s:d: o; do
  case $o in
  b) bin=$(cd "$OPTARG" && pwd) || exit 2 ;;
  s) site=$(cd "$OPTARG" && pwd) || exit 2 ;;
  d) data+=("$OPTARG") ;;
  *) usage ;;
  esac
done
shift $((OPTIND - 1))
[ -n "$bin" ] && [ -n "$site" ] && [ $# -ge 1 ] && [ -f "$1" ] || usage
root=$(cd "$(dirname "$0")/../.." && pwd)
program=$1
shift

work=$(mktemp -d "${TMPDIR:-/tmp}/aotreal.XXXXXX") || exit 1
work=$(cd "$work" && pwd -P)
trap 'rm -rf "$work"' EXIT
app=$work/app
mkdir "$app" "$work/home" "$work/cwd"
for p in "$@"; do
  if [ -d "$site/$p" ]; then
    (cd "$site" && tar cf - --exclude __pycache__ --exclude '*.so' "$p") | tar xf - -C "$app" || exit 1
  else
    cp "$site/$p.py" "$app/" || exit 1
  fi
done
cp "$program" "$app/main.py" || exit 1

# run NAME [VARIABLE=VALUE]... -- COMMAND... leaves NAME.out and NAME.err.
run() {
  local name=$1 vars=()
  shift
  while [ "$1" != -- ]; do vars+=("$1"); shift; done
  shift
  (cd "$work/cwd" && exec env -i PATH=/usr/bin:/bin HOME="$work/home" TMPDIR="${TMPDIR:-/tmp}" PYTHONHASHSEED=1 ${vars[@]+"${vars[@]}"} \
    "$@" >"$work/$name.out" 2>"$work/$name.err" </dev/null)
  echo "exit status $?" >>"$work/$name.out"
  for f in "$work/$name.out" "$work/$name.err"; do
    sed -e "s|$app|ROOT|g" -e "s|$work/program|ROOT|g" -e 's/0x[0-9a-f]\{8,\}/0xADDRESS/g' "$f" >"$f.masked"
  done
}

# The first run compiles the modules, and warns of what the compiler warns of.
run first -- "$bin/orochi" "$app/main.py"
run interpreter -- "$bin/orochi" "$app/main.py"
echo "interpreter: $(wc -l <"$work/interpreter.out" | tr -d ' ') lines, $(tail -1 "$work/interpreter.out")"
if ! cmp -s "$work/first.out.masked" "$work/interpreter.out.masked"; then
  echo "the program does not print the same twice in the interpreter:"
  diff "$work/first.out.masked" "$work/interpreter.out.masked" | head -20
  exit 1
fi

flags=()
for d in ${data[@]+"${data[@]}"}; do flags+=(-data "$app/$d"); done
if ! "$bin/orochi-compile" ${flags[@]+"${flags[@]}"} -orochi "$root" -o "$work/program" "$app/main.py" 2>"$work/build"; then
  tail -20 "$work/build"
  echo "orochi-compile failed"
  exit 1
fi
grep -o 'compiled [0-9].* modules' "$work/build"

status=0
for gogc in 100 20; do
  run compiled GOGC=$gogc -- "$work/program"
  for f in out err; do
    if ! cmp -s "$work/interpreter.$f.masked" "$work/compiled.$f.masked"; then
      echo "GOGC=$gogc: std$f differs:"
      diff "$work/interpreter.$f.masked" "$work/compiled.$f.masked" | head -20
      status=1
    fi
  done
done
[ $status = 0 ] && echo "the compiled program does the same"
exit $status
