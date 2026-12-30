#!/usr/bin/env python3
"""Voices, effects and a music loop from ElevenLabs, into DIR/audio/raw.

  voices.py DIR              make what audio/voices.json names and audio/raw lacks
  voices.py DIR NAME...      make these again (a new take)
  voices.py DIR --dry-run    print what would be sent

audio/voices.json:
  {"cast":    {"ana": "<voice id>", "ben": "<voice id>"},
   "scenes":  {"talk": [["ana", "[impatient] HEY!!"], ["ben", "[deadpan] Yes."]]},
   "effects": {"thud": ["Something soft bumps into thick glass, one short dull thud, dry", 0.7]},
   "music":   ["Instrumental loop, 112 bpm, playful minimal groove, lots of space for dialogue, no vocals", 30],
   "stability": 0.4, "seed": 21}

A scene is performed as one conversation, so the speakers react to each other. Next to each scene's mp3,
NAME.lines.json lists the lines with who speaks and from/to seconds: copy those into audio/cues.json.
The key is read from ~/.config/elevenlabs/key and never printed. Python standard library only.
"""
import base64, json, pathlib, sys, urllib.error, urllib.request
from concurrent.futures import ThreadPoolExecutor

args = [a for a in sys.argv[1:] if a != "--dry-run"]
if not args: sys.exit(__doc__)
audio = pathlib.Path(args[0]).expanduser() / "audio"
raw = audio / "raw"
spec = json.loads((audio / "voices.json").read_text())
cast, scenes, effects = spec.get("cast", {}), spec.get("scenes", {}), spec.get("effects", {})
want = args[1:]


def call(path, body):
    key = (pathlib.Path.home() / ".config/elevenlabs/key").read_text().strip()
    request = urllib.request.Request("https://api.elevenlabs.io" + path, json.dumps(body).encode(),
                                     {"xi-api-key": key, "Content-Type": "application/json"})
    return urllib.request.urlopen(request, timeout=170).read()


def scene(name):
    lines = scenes[name]
    got = json.loads(call("/v1/text-to-dialogue/with-timestamps", {
        "model_id": "eleven_v4", "inputs": [{"text": text, "voice_id": cast[who]} for who, text in lines],
        "settings": {"stability": spec.get("stability", 0.4)}, "seed": spec.get("seed", 21)}))
    (raw / f"{name}.mp3").write_bytes(base64.b64decode(got["audio_base64"]))
    rows = [{"who": lines[s["dialogue_input_index"]][0], "text": lines[s["dialogue_input_index"]][1],
             "from": round(s["start_time_seconds"], 2), "to": round(s["end_time_seconds"], 2)}
            for s in got["voice_segments"]]
    (raw / f"{name}.lines.json").write_text(json.dumps(rows, indent=1, ensure_ascii=False))


def sound(name, prompt, seconds, loop=False):
    (raw / f"{name}.mp3").write_bytes(call("/v1/sound-generation", {
        "text": prompt, "duration_seconds": seconds, "loop": loop, "prompt_influence": 0.6,
        "model_id": "eleven_text_to_sound_v3"}))


jobs = {n: (scene, n) for n in scenes} | {n: (sound, n, *v) for n, v in effects.items()}
if "music" in spec: jobs["music"] = (sound, "music", *spec["music"], True)
unknown = [n for n in want if n not in jobs]
if unknown: sys.exit(f"not in voices.json: {', '.join(unknown)}")
missing = sorted({who for lines in scenes.values() for who, _ in lines} - set(cast))
if missing: sys.exit(f"no voice id in cast for: {', '.join(missing)}")
todo = want or [n for n in jobs if not (raw / f"{n}.mp3").exists()]
if "--dry-run" in sys.argv:
    for n in todo: print(n, json.dumps(scenes.get(n) or jobs[n][2:], ensure_ascii=False))
    sys.exit()
raw.mkdir(parents=True, exist_ok=True)


def one(name):
    f, *rest = jobs[name]
    try: f(*rest)
    except urllib.error.HTTPError as e: return False, f"{name}: FAILED {e.code} {e.read().decode()[:300]}"
    return True, f"{name}: ok"


with ThreadPoolExecutor(3) as pool: done = list(pool.map(one, todo))
for _, line in done: print(line)
sys.exit(not all(ok for ok, _ in done))
