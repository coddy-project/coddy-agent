#!/bin/sh
# Exercise the real Makefile without building or running the test suites.
set -eu

make_bin=${1:-make}
make_bin=$(command -v "$make_bin")
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/coddy-make-config.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
cp "$root/Makefile" "$work/Makefile"
cd "$work"
mkdir -p bin external/ui
cat > bin/probe <<'EOF'
#!/bin/sh
set -eu
command=${0##*/}
case "$command:$1" in
    go:test|npm:test|python3:-m|node:--test) expected= ;;
    go:build|npm:install|npm:run) expected=$BUILD_CONFIG ;;
    go:env) exit 0 ;;
    *) printf 'Unexpected command: %s %s\n' "$command" "$*" >&2; exit 1 ;;
esac
if [ "${CODDY_CONFIG-<unset>}" != "$expected" ]; then
    printf '%s %s: expected CODDY_CONFIG=<%s>, got <%s>\n' \
        "$command" "$*" "$expected" "${CODDY_CONFIG-<unset>}" >&2
    exit 1
fi
EOF
chmod +x bin/probe
for command in go npm python3 node; do
    ln -s probe "bin/$command"
done
export PATH="$work/bin:$PATH"
unset CODDY_CONFIG MAKEFLAGS MAKEOVERRIDES MFLAGS

BUILD_CONFIG=operator.yaml CODDY_CONFIG=operator.yaml \
    "$make_bin" -s build test test-matrix test-race test-cache test-perf TAGS='http ui' TEST_TAG_SETS=cli
BUILD_CONFIG=operator.yaml \
    "$make_bin" -s test test-matrix test-race test-cache test-perf build TAGS='http ui' TEST_TAG_SETS=cli CODDY_CONFIG=operator.yaml
BUILD_CONFIG='<unset>' "$make_bin" -s build test TAGS='http ui'
