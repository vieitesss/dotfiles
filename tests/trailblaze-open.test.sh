#!/usr/bin/env bash
# Tests that draw-map --open opens a map only when no browser tab has it.
#
# Usage: ./tests/trailblaze-open.test.sh
#
# HOME, the cache and the opener are throwaway, so no real browser is touched.

set -eu

repo_root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd -P)
draw="$repo_root/agents/skills/trailblaze/scripts/draw-map"
tmp=$(CDPATH='' cd "$(mktemp -d "${TMPDIR:-/tmp}/trailblaze-open.XXXXXX")" && pwd -P)
trap 'rm -rf "$tmp"' EXIT

export HOME="$tmp/home" XDG_CACHE_HOME="$tmp/cache"
mkdir -p "$tmp/bin"
# shellcheck disable=SC2016 # $1 belongs to the generated script
printf '#!/bin/sh\necho "$1" >> "%s/opened"\n' "$tmp" > "$tmp/bin/xdg-open"
cp "$tmp/bin/xdg-open" "$tmp/bin/open"
chmod +x "$tmp/bin/"*
PATH="$tmp/bin:$PATH"
printf '[{"number":1,"title":"T","body":"","url":"u"}]\n' > "$tmp/maps.json"

profile="$HOME/.config/zen/a.Default (release)"
page="$XDG_CACHE_HOME/trailblaze/demo.html"
failures=0

reset() {
    rm -rf "$HOME" "$XDG_CACHE_HOME" "$tmp/opened"
    mkdir -p "$profile/sessionstore-backups"
    ln -s "127.0.0.1:+$$" "$profile/lock"
}

# Save a session whose only tab is at URL, as one literal-only LZ4 block.
save_session() {
    python3 - "$1" "$profile/sessionstore-backups/recovery.jsonlz4" <<'PY'
import json, struct, sys
url, path = sys.argv[1:]
data = json.dumps({"windows": [{"tabs": [{"index": 1, "entries": [{"url": url}]}]}]}).encode()
n = len(data) - 15
block = b"\xf0" + b"\xff" * (n // 255) + bytes([n % 255]) + data
open(path, "wb").write(b"mozLz40\0" + struct.pack("<I", len(data)) + block)
PY
}

draw_open() { "$draw" --json "$tmp/maps.json" demo --open >/dev/null 2>&1; }

expect_opens() {
    local got=0
    [ ! -f "$tmp/opened" ] || got=$(wc -l < "$tmp/opened")
    if [ "$got" -eq "$1" ]; then echo "ok: $2"
    else echo "FAIL: $2 (opened $got times, expected $1)"; failures=$((failures + 1)); fi
}

reset; draw_open
expect_opens 1 "opens when no browser has a saved session"

reset; save_session "file://$page"; draw_open
expect_opens 0 "leaves an open tab alone"

reset; save_session "file://$page#12"; draw_open
expect_opens 0 "recognises a tab showing a linked map"

reset; save_session "file://$page.other"; draw_open
expect_opens 1 "opens when only another page is open"

draw_open
expect_opens 1 "second agent does not reopen before the browser saves"

touch -d '1 minute ago' "$page.opened" 2>/dev/null || touch -t 202001010000 "$page.opened"
draw_open
expect_opens 2 "reopens once a later save shows the tab closed"

reset; save_session "file://$page"
sleep 0 & dead=$!; wait "$dead"
ln -sfn "127.0.0.1:+$dead" "$profile/lock"; draw_open
expect_opens 1 "ignores the session of a browser that crashed"

reset; printf 'garbage-garbage-garbage' > "$profile/sessionstore-backups/recovery.jsonlz4"; draw_open
expect_opens 1 "opens when the session is unreadable"

[ "$failures" -eq 0 ]
