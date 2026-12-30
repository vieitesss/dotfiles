#!/usr/bin/env bash
# Build, look at, render and check a Bloodshot film that lives outside the Bloodshot checkout.
#
#   film.sh new DIR NAME                    start DIR/film/NAME.blood from the starter
#   film.sh build DIR                       copy the film into the checkout and compile it
#   film.sh look DIR OUT.png t1,t2,...      labelled contact sheet of those seconds
#                                           (W=640 cell width, C=3 columns, SIZE=960x540 in points, HD=1 for delivery pixels)
#   film.sh render DIR OUT.mp4 [FROM TO]    render at delivery size in three parts, join, add audio/mix.wav
#                                           (FROM and TO in seconds render one stretch)
#   film.sh check DIR VIDEO                 probe, loudness, black frames, quiet stretches, words, contact sheet
#   film.sh clean DIR                       delete this film's scratch files from the checkout
#
# BLOODSHOT_REPO: the checkout (default ~/videos-src/bloodshot). JOBS: parallel parts (default 3).
set -euo pipefail
skill=$(cd "$(dirname "$0")/.." && pwd)
bs=${BLOODSHOT_REPO:-$HOME/videos-src/bloodshot}; jobs=${JOBS:-3}
usage() { sed -n '2,15p' "$0"; exit 2; }
die() { echo "$*" >&2; exit 1; }
[[ $# -ge 2 ]] || usage
cmd=$1; [[ $cmd != new ]] || mkdir -p "$2"; [[ -d $2 ]] || die "no folder $2"; dir=$(cd "$2" && pwd); shift 2
[[ -x $bs/scripts/bloodshot ]] || die "no Bloodshot checkout at $bs (set BLOODSHOT_REPO)"
frame() { awk -v s="$1" 'BEGIN{printf "%d", s*60+0.5}'; }
abs() { mkdir -p "$(dirname "$1")"; echo "$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"; }

if [[ $cmd == new ]]; then
  name=${1:-}; [[ $name =~ ^[a-z][a-z0-9_]*$ ]] || die "NAME: lowercase letters, digits and _"
  [[ ! -e $dir/film/$name.blood ]] || die "$dir/film/$name.blood exists"
  [[ ! -e $bs/src/examples/flagship/$name.blood ]] || die "the checkout already has a film called $name"
  mkdir -p "$dir/film" "$dir/audio/raw" "$dir/work"
  sed "s|__NAME__|$name|g" "$skill/assets/starter.blood" >"$dir/film/$name.blood"
  echo "$dir/film/$name.blood"; exit
fi

films=("$dir"/film/*.blood); [[ ${#films[@]} == 1 && -e ${films[0]} ]] || die "expected exactly one film in $dir/film"
name=$(basename "${films[0]}" .blood); bin=target/$name; data=target/${name}_data
cd "$bs"
# Counts shapes and letters that would be missing from the picture; a render succeeds without them.
lint() {
  local r; r=$("./$bin" --lint --json --no-audio 2>&1) || true
  grep -q '"peak_tris"' <<<"$r" || { tail -n 5 <<<"$r" >&2; die "the check of $name did not run"; }
  echo "$(grep -oE '"peak_tris": *[0-9]+' <<<"$r" | head -1 | grep -oE '[0-9]+') of 4096 triangles in the fullest frame"
  if grep -qE '"(dropped|gpu_cap|missing_scene_font)": *[1-9]' <<<"$r"; then
    grep -oE '"(dropped|gpu_cap|missing_scene_font)": *[1-9][0-9]*|"first_defect": *\{[^{]*' <<<"$r" | sort -u >&2; die "shapes or letters are missing from the picture"
  fi
}
case $cmd in
build)
  cp "${films[0]}" "src/examples/flagship/$name.blood"
  ./scripts/bloodshot build "$name" && lint ;;
look)
  [[ $# -ge 2 ]] || usage
  out=$(abs "$1"); IFS=, read -r -a at <<<"$2"; n=${#at[@]}; d=$data/look_$$; rm -rf "$d"; mkdir -p "$d"
  size=(--size "${SIZE:-960x540}" --scale 1); [[ -z ${HD:-} ]] || size=()
  f=(); for s in "${at[@]}"; do f+=("f$(frame "$s")"); done
  pids=()
  for ((j = 0; j < jobs && j < n; j++)); do
    pick=; for ((i = j; i < n; i += jobs)); do pick+=,${f[i]}; done
    nice -n 10 "./$bin" ${size[@]+"${size[@]}"} --stills "$d/j$j" --at "${pick#,}" --no-audio >"$d/j$j.log" 2>&1 & pids+=($!)
  done
  for p in "${pids[@]}"; do wait "$p" || { tail -n 5 "$d"/j*.log >&2; exit 1; }; done
  mkdir "$d/sheet"; for ((i = 0; i < n; i++)); do cp "$d/j$((i % jobs))/${f[i]}.png" "$d/sheet/$(printf 's%03d_%ss.png' "$i" "${at[i]}")"; done
  ./scripts/bloodshot sheet --in "$d/sheet" --cols "${C:-3}" --tile-w "${W:-640}" --labels --out "$out" >"$d/sheet.log" 2>&1 || { tail -n 5 "$d/sheet.log" >&2; exit 1; }
  rm -rf "$d"; echo "$out" ;;
render)
  [[ $# -ge 1 ]] || usage
  out=$(abs "$1"); stop=$(sed -n 's/.*T_STOP: f64 = \([0-9.]*\).*/\1/p' "${films[0]}")
  [[ -n $stop ]] || die "no T_STOP in ${films[0]}"
  lint
  from=${2:-0}; to=${3:-$stop}
  a=$(frame "$from"); b=$(frame "$to")
  mkdir -p "$data"; pids=(); : >"$data/parts.txt"
  for ((k = 0; k < jobs; k++)); do
    nice -n 10 "./$bin" --render "$data/part$k.mp4" --from "f$((a + (b - a) * k / jobs))" --to "f$((a + (b - a) * (k + 1) / jobs))" --no-verify --no-audio >"$data/part$k.log" 2>&1 & pids+=($!)
    echo "file 'part$k.mp4'" >>"$data/parts.txt"
  done
  for p in "${pids[@]}"; do wait "$p" || { tail -n 5 "$data"/part*.log >&2; exit 1; }; done
  sound=(); [[ ! -f $dir/audio/mix.wav ]] || sound=(-ss "$from" -t "$(awk -v a="$a" -v b="$b" 'BEGIN{print (b-a)/60}')" -i "$dir/audio/mix.wav" -c:a aac -b:a 256k -ar 48000)
  ffmpeg -v error -y -f concat -safe 0 -i "$data/parts.txt" ${sound[@]+"${sound[@]}"} -c:v copy -movflags +faststart "$out"
  rm -f "$data"/part*; echo "$out" ;;
check)
  [[ $# -ge 1 ]] || usage
  v=$1; [[ $v == /* ]] || v=$OLDPWD/$v; [[ -f $v ]] || die "no video at $v"; mkdir -p "$dir/work"
  ffprobe -v error -show_entries stream=codec_name,width,height,r_frame_rate,nb_frames,duration -of compact "$v"
  ffmpeg -hide_banner -nostats -i "$v" -vf "scale=480:-1,blackdetect=d=0.05:pix_th=0.02" -an -f null - 2>&1 | grep -o 'black_start.*' || echo "no black frames"
  if [[ -n $(ffprobe -v error -select_streams a -show_entries stream=index -of csv=p=0 "$v") ]]; then
    ffmpeg -hide_banner -nostats -i "$v" -vn -af ebur128=peak=true -f null - 2>&1 | grep -E '^ +(I|LRA|Peak):'
    ffmpeg -hide_banner -nostats -i "$v" -vn -af silencedetect=n=-38dB:d=0.5 -f null - 2>&1 | grep -oE 'silence_(start|end).*' || echo "no silence over 0.5 s"
    if command -v hex >/dev/null; then echo "heard: $(hex transcribe --language "${LANG_SPOKEN:-en}" "$v" 2>&1 | tail -n 1)"; fi
  fi
  secs=$(ffprobe -v error -show_entries format=duration -of csv=p=0 "$v"); rows=$(awk -v s="$secs" 'BEGIN{n=int(s)+1; print int((n+7)/8)}')
  ffmpeg -v error -y -i "$v" -vf "fps=1,scale=400:-1,tile=8x$rows:padding=4" -frames:v 1 "$dir/work/every-second.png"
  echo "$dir/work/every-second.png" ;;
clean) rm -rf "$data" "$bin"; rm -f "src/examples/flagship/$name.blood"; echo "removed $name from $bs" ;;
*) usage ;;
esac
