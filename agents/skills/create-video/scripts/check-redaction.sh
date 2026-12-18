#!/usr/bin/env bash
# Fail when a composition's sources show something the video must hide.
#
#   check-redaction.sh COMPOSITION [REDACT_FILE] [PATTERN...]
#
# Checks the text files under COMPOSITION (index.html, compositions/, assets/;
# minified libraries skipped). Built-in patterns: cloud ARNs, 12-digit numbers
# (account IDs), CI run URLs and 40-character commit shas. REDACT_FILE adds one
# extended regex per line (blank and # lines skipped), for names such as a real
# username. Extra PATTERN arguments are added the same way.
set -euo pipefail
if [[ $# -lt 1 ]]; then sed -n '2,10p' "$0"; exit 2; fi
src=$1; shift
[[ -d $src ]] || { echo "no composition at $src" >&2; exit 1; }
patterns=(
  'arn:aws'
  '(^|[^0-9])[0-9]{12}([^0-9]|$)'
  'actions/runs/'
  '(^|[^0-9a-f])[0-9a-f]{40}([^0-9a-f]|$)'
)
if [[ $# -gt 0 && -f $1 ]]; then
  while IFS= read -r p || [[ -n $p ]]; do
    [[ -z $p || $p == \#* ]] || patterns+=("$p")
  done <"$1"
  shift
fi
patterns+=("$@")
cd "$src"
files=()
while IFS= read -r -d '' f; do files+=("$f"); done < <(
  find index.html compositions assets -type f ! -name '*.min.js' -print0 2>/dev/null | sort -z)
((${#files[@]})) || { echo "no source files under $src" >&2; exit 1; }
hits=0
for p in "${patterns[@]}"; do
  rc=0; out=$(grep -InE -e "$p" "${files[@]}") || rc=$?
  ((rc < 2)) || { echo "grep failed on pattern: $p" >&2; exit 2; }
  ((rc == 1)) && continue
  while IFS= read -r line; do
    printf '[%s] %s\n' "$p" "$line"
    hits=$((hits + 1))
  done <<<"$out"
done
if ((hits)); then echo "$hits line(s) show something to hide" >&2; exit 1; fi
echo "clean: ${#files[@]} files, ${#patterns[@]} patterns"
