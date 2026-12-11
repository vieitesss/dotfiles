#!/usr/bin/env bash
# Time to usable for a TUI or CLI: start the command in a private tmux server
# at a fixed size and time how long until the screen matches a ready pattern.
# Prints JSON; with -o also writes the last run's final screen.
set -euo pipefail

usage() {
  echo "Usage: startup.sh -r <ready-regex> [-n runs] [-s COLSxROWS] [-t timeout-s] [-o dir] -- <command> [args...]" >&2
  exit 2
}

ready='' runs=10 size=80x24 timeout=10 out=''
while getopts 'r:n:s:t:o:h' opt; do
  case $opt in
    r) ready=$OPTARG ;;
    n) runs=$OPTARG ;;
    s) size=$OPTARG ;;
    t) timeout=$OPTARG ;;
    o) out=$OPTARG ;;
    *) usage ;;
  esac
done
shift $((OPTIND - 1))
[ "${1:-}" = -- ] && shift
[ -n "$ready" ] && [ $# -gt 0 ] || usage
cols=${size%x*} rows=${size#*x}

# A private server and config: never touches the user's tmux sessions. Inside
# tmux, $TMUX points at the user's server, so drop it before any tmux call.
unset TMUX
sock="usability-$$"
conf=$(mktemp)
printf 'set -g remain-on-exit on\nset -g status off\n' >"$conf"
cleanup() { tmux -L "$sock" kill-server 2>/dev/null || true; rm -f "$conf"; }
trap cleanup EXIT

cmd=$(printf '%q ' "$@")
times=()
failed=0
screen=''
for i in $(seq 1 "$runs"); do
  start=$(date +%s%N)
  tmux -L "$sock" -f "$conf" new-session -d -s "run$i" -x "$cols" -y "$rows" "$cmd"
  deadline=$((start + timeout * 1000000000))
  hit=''
  while [ "$(date +%s%N)" -lt "$deadline" ]; do
    # Match against scrollback too: a CLI may print past the first screen.
    seen=$(tmux -L "$sock" capture-pane -p -S - -t "run$i" 2>/dev/null || true)
    if grep -Eq -- "$ready" <<<"$seen"; then
      screen=$(tmux -L "$sock" capture-pane -p -t "run$i" 2>/dev/null || true)
      hit=$(( ($(date +%s%N) - start) / 1000000 ))
      break
    fi
    sleep 0.005
  done
  tmux -L "$sock" kill-session -t "run$i" 2>/dev/null || true
  if [ -n "$hit" ]; then times+=("$hit"); else failed=$((failed + 1)); fi
done

if [ -n "$out" ]; then
  mkdir -p "$out"
  printf '%s\n' "$screen" >"$out/screen.txt"
fi

# Lines that fill the full width are candidates for clipping or wrapping.
full_lines=$(awk -v c="$cols" 'length($0) >= c' <<<"$screen" | wc -l | tr -d ' ')

sorted=$(printf '%s\n' "${times[@]:-}" | grep -v '^$' | sort -n || true)
count=$(grep -c . <<<"$sorted" || true)
pick() { [ "$count" -gt 0 ] && sed -n "$1p" <<<"$sorted" || echo null; }
median=$(pick $(( (count + 1) / 2 )))
p95=$(pick $(( count > 0 ? (count * 95 + 99) / 100 : 1 )))
max=$(pick "$count")

json_str() { local s=${1//\\/\\\\}; printf '%s' "${s//\"/\\\"}"; }

printf '{\n'
printf '  "command": "%s",\n' "$(json_str "$*")"
printf '  "size": "%s",\n  "ready": "%s",\n' "$size" "$(json_str "$ready")"
printf '  "runs": %s,\n  "neverUsable": %s,\n' "$runs" "$failed"
printf '  "timeToUsableMs": {"median": %s, "p95": %s, "max": %s},\n' "$median" "$p95" "$max"
printf '  "fullWidthLines": %s' "$full_lines"
[ -n "$out" ] && printf ',\n  "screen": "%s"' "$out/screen.txt"
printf '\n}\n'
[ "$failed" -eq 0 ]
