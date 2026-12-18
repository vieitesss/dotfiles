#!/usr/bin/env bash
# Render a HyperFrames project scene by scene and join the scenes into one MP4.
# Only scenes whose inputs changed since the last run are rendered again, JOBS at a time
# (default 2: each render already runs several Chrome workers, so more scenes at once
# only compete for the CPU).
#
#   render-scenes.sh PROJECT OUT.mp4 [hyperframes render flags...]
#   render-scenes.sh video out/draft.mp4 --quality draft
#   JOBS=1 render-scenes.sh video out/video.mp4
#
# Scenes are PROJECT/compositions/NN-*.html, joined in file-name order. Each scene
# renders on its own, so it must carry its own duration, styles and script.
# A scene's cache key is its file, the assets it uses, hyperframes.json and the flags.
# A scene uses an asset when the asset's file name appears in the scene, or in a .css,
# .js or .html asset the scene uses (so a stylesheet pulls in its fonts). Editing an asset
# re-renders only the scenes that use it. index.html is not part of the key: it only
# mounts the scenes. HYPERFRAMES_CLI overrides the CLI command (default
# "npx --no-install hyperframes"; nothing is downloaded).
set -euo pipefail

if [[ $# -lt 2 ]]; then sed -n '2,18p' "$0"; exit 2; fi
proj=$(cd "$1" && pwd)
mkdir -p "$(dirname "$2")"
out="$(cd "$(dirname "$2")" && pwd)/$(basename "$2")"
shift 2
flags=("$@")

cd "$proj"
cache=renders/scenes
mkdir -p "$cache"
scenes=(compositions/[0-9][0-9]-*.html)
[[ -e ${scenes[0]} ]] || { echo "no compositions/NN-*.html scenes in $proj" >&2; exit 1; }

assets=()
if [[ -d assets ]]; then
  while IFS= read -r -d '' f; do assets+=("$f"); done < <(find assets -type f ! -name .DS_Store -print0 | sort -z)
fi
common=$( { [[ -f hyperframes.json ]] && shasum hyperframes.json
            printf '%s\n' "${flags[@]+"${flags[@]}"}"; } | shasum | cut -c1-16)

# Print the assets a scene uses, one per line, sorted.
uses() {
  local todo=("$1") used=$'\n' f a
  while ((${#todo[@]})); do
    f=${todo[0]}; todo=("${todo[@]:1}")
    case $f in *.html | *.css | *.js) ;; *) continue ;; esac
    for a in "${assets[@]+"${assets[@]}"}"; do
      [[ $used == *$'\n'"$a"$'\n'* ]] && continue
      if grep -qF "$(basename "$a")" "$f"; then used+="$a"$'\n'; todo+=("$a"); fi
    done
  done
  printf '%s' "${used#$'\n'}" | sort
}

list=$cache/list.txt
: >"$list"
todo=()  # scene, clip pairs to render
for scene in "${scenes[@]}"; do
  name=$(basename "$scene" .html)
  key=$( { echo "$common"; shasum <"$scene"
           uses "$scene" | while IFS= read -r a; do shasum "$a"; done; } | shasum | cut -c1-16)
  clip=$cache/$name.$key.mp4
  if [[ -s $clip ]]; then echo "reuse  $name"; else echo "render $name"; todo+=("$scene" "$clip"); fi
  echo "file '$proj/$clip'" >>"$list"
done
rendered=$((${#todo[@]} / 2))

# xargs appends each scene and clip after the cache dir and the flags. A failed scene
# exits 1, so xargs finishes the others (they stay cached) and then fails.
if ((rendered)); then
  # shellcheck disable=SC2016 # the script expands in the child bash
  printf '%s\0' "${todo[@]}" | xargs -0 -n 2 -P "${JOBS:-2}" bash -c '
    a=("$@"); n=${#a[@]}; cache=$1 scene=${a[n-2]} clip=${a[n-1]}
    name=$(basename "$scene" .html)
    if ${HYPERFRAMES_CLI:-npx --no-install hyperframes} render -c "$scene" -o "$clip.tmp.mp4" "${a[@]:1:n-3}" >"$cache/$name.log" 2>&1; then
      mv "$clip.tmp.mp4" "$clip"
      for old in "$cache/$name".*.mp4; do [[ $old == "$clip" ]] || rm -f "$old"; done
      echo "done   $name"
    else
      echo "render of $name failed, see $PWD/$cache/$name.log" >&2; exit 1
    fi' _ "$cache" "${flags[@]+"${flags[@]}"}" \
    || { echo "some scenes failed to render; the rest are cached" >&2; exit 1; }
fi

ffmpeg -hide_banner -loglevel error -y -f concat -safe 0 -i "$list" -c copy -movflags +faststart "$out"
echo "$rendered of ${#scenes[@]} scenes rendered; $(ffprobe -v error -show_entries format=duration -of csv=p=0 "$out") s -> $out"
