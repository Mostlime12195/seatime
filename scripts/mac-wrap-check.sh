#!/bin/sh
# macOS check of the two parts of SeaTime that count typing: a tool started
# behind a terminal of its own (seatime wrap), and the loader of the app
# reader (seatime textbox). Used by .github/workflows/macos.yml and runnable
# on any Mac with Go:  sh scripts/mac-wrap-check.sh
# Everything lives under a temp directory. It ends with "mac wrap check: PASS"
# or the failing step.
set -eu
[ "$(uname -s)" = Darwin ] || { echo "macOS only"; exit 1; }
T=$(mktemp -d -t seatime-wrap)
trap 'rm -rf "$T"' EXIT INT TERM
fail() { echo "FAIL: $*"; exit 1; }
step() { printf '\n== %s\n' "$*"; }

step build
go build -o "$T/seatime" ./cmd/seatime
export SEATIME_HOME="$T/data"
mkdir -p "$SEATIME_HOME"

step "a tool behind a terminal of its own"
# script(1) gives the terminal to start from; the tool says whether it was
# started through SeaTime (SEATIME_WRAP is set for it only then), which
# terminal it got, and ends with a code of its own
code=0
script -q /dev/null "$T/seatime" wrap -- /bin/sh -c 'echo "through=$SEATIME_WRAP"; tty; stty size; exit 7' > "$T/out.txt" 2>&1 || code=$?
cat "$T/out.txt"
[ -f "$SEATIME_HOME/seatime.log" ] && cat "$SEATIME_HOME/seatime.log"
grep -q 'through=1' "$T/out.txt" || fail "the tool was started directly, not through SeaTime"
grep -q '/dev/ttys' "$T/out.txt" || fail "the tool has no terminal"
[ "$code" = 7 ] || fail "exit code $code, want the tool's 7"

step "switched off for one run"
script -q /dev/null env SEATIME_WRAP=0 "$T/seatime" wrap -- /bin/sh -c 'echo "through=$SEATIME_WRAP"' > "$T/off.txt" 2>&1 || true
cat "$T/off.txt"

step "the app reader loads"
"$T/seatime" textbox --test --seconds 5 | tee "$T/box.txt"
grep -q 'could not be used' "$T/box.txt" && fail "the system's interface could not be loaded"
grep -q '^Permission:' "$T/box.txt" || fail "the app reader did not get as far as the permission"

echo; echo "mac wrap check: PASS"
