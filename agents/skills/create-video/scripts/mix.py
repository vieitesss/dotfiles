#!/usr/bin/env python3
"""Mix DIR/audio/cues.json into DIR/audio/mix.wav and write the mouth tables into the film.

  uv run --with numpy python mix.py DIR

audio/cues.json (files are relative to audio/; levels in dB; pan -1 left to 1 right):
  {"voices": [{"file": "raw/talk.mp3", "from": 3.29, "to": 4.60, "at": "T_ASK", "who": 0, "pan": -0.2, "db": 0}],
   "hits":   [{"file": "raw/thud.mp3", "at": "T_LAND+0.02", "db": -9, "pan": 0.2, "rate": 0.9, "align": "peak"}],
   "typing": [{"text": "recado\\n", "at": "T_TYPE", "for": 1.0, "db": 0}],
   "music":  {"file": "raw/music.mp3", "db": -29, "level": [[0, 0], ["T_ASK", 1]]},
   "lufs": -14}

A time is seconds or a T_ constant of the film, plus or minus seconds, so moving a constant moves picture and sound.
"align": "peak" (default) puts a hit's loudest moment on "at"; "start" puts its first audible moment there.
"for" is how long the text takes to type; the film's typing must use the same start and length.
Voices are matched to one level; music steps aside for them. Prints every stretch with no voice, hit or typing.
"""
import json, pathlib, re, subprocess, sys
import numpy as np

if len(sys.argv) != 2: sys.exit(__doc__)
R = 48000
audio = pathlib.Path(sys.argv[1]).expanduser().resolve() / "audio"
film, = (audio.parent / "film").glob("*.blood")
keys_dir = pathlib.Path(__file__).resolve().parent.parent / "assets/keys"
src, cues = film.read_text(), json.loads((audio / "cues.json").read_text())
CONST = {k: float(v) for k, v in re.findall(r"const (T_\w+): f\d\d = ([\d.]+)", src)}
STOP = CONST["T_STOP"]; N = round(STOP * R)
rng = np.random.default_rng(5)
db = lambda x: 10 ** (x / 20)


def when(x):
    if not isinstance(x, str): return float(x)
    m = re.fullmatch(r"(T_\w+)\s*([+-]\s*[\d.]+)?", x.strip())
    if not m or m[1] not in CONST: sys.exit(f"cues.json: no time {x!r} in {film.name}")
    return CONST[m[1]] + float((m[2] or "0").replace(" ", ""))


def load(path, af="anull"):
    r = subprocess.run(["ffmpeg", "-v", "error", "-i", str(path), "-af", af, "-ac", "2", "-ar", str(R), "-f", "f32le", "-"], capture_output=True)
    if r.returncode: sys.exit(f"{path}: {r.stderr.decode().strip()}")
    return np.frombuffer(r.stdout, np.float32).reshape(-1, 2).copy()


def fade(x, a=0.004, b=0.03):
    x = x.copy(); n, m = min(len(x), int(a * R)), min(len(x), int(b * R))
    x[:n] *= np.linspace(0, 1, n)[:, None]; x[len(x) - m:] *= np.linspace(1, 0, m)[:, None]
    return x


def pitch(x, rate):
    i = np.arange(0, len(x) - 1, rate); t = np.arange(len(x))
    return np.stack([np.interp(i, t, x[:, k]) for k in (0, 1)], 1).astype(np.float32)


def put(bus, x, t, g=0.0, pan=0.0):
    o = int(t * R)
    if o < 0: x = x[-o:]; o = 0
    x = x[:max(0, N - o)]
    bus[o:o + len(x)] += x * db(g) * np.array([min(1, 1 - pan), min(1, 1 + pan)], np.float32)


def room(x, g):
    "A small room, so sounds from different sources share one place."
    n = int(0.22 * R); tail = rng.normal(size=(n, 2)) * np.exp(-np.arange(n) / R * 26)[:, None]
    tail[:int(0.009 * R)] = 0; tail /= np.sqrt((tail ** 2).sum(0)); m = 1 << int(np.ceil(np.log2(len(x) + n)))
    wet = np.stack([np.fft.irfft(np.fft.rfft(x[:, k], m) * np.fft.rfft(tail[:, k], m), m)[:len(x)] for k in (0, 1)], 1)
    return x + wet.astype(np.float32) * db(g)


voice, keys, fx, music = (np.zeros((N, 2), np.float32) for _ in range(4))
busy, speak = [], []

# Voices: clean, matched per speaker, gently compressed. No leveller: it makes them sound processed.
CLEAN = "highpass=f=75,equalizer=f=280:t=q:w=1:g=-2,equalizer=f=4200:t=q:w=0.9:g=1.5,acompressor=threshold=-20dB:ratio=2:attack=12:release=160"
files = {f: load(audio / f, CLEAN) for f in {v["file"] for v in cues.get("voices", [])}}
cuts = [(v, fade(files[v["file"]][int(v["from"] * R):int(v["to"] * R)], 0.006)) for v in cues.get("voices", [])]
for v, x in cuts:
    if not len(x): sys.exit(f"cues.json: {v['file']} has nothing from {v['from']} to {v['to']}")
loud = {w: np.sqrt(np.mean(np.concatenate([x for v, x in cuts if v["who"] == w]) ** 2)) for w in {v["who"] for v, _ in cuts}}
for v, x in cuts:
    t = when(v["at"]); put(voice, x * (db(-19) / loud[v["who"]]), t, v.get("db", 0), v.get("pan", 0))
    speak.append((v["who"], t, t + len(x) / R)); busy.append((t, t + len(x) / R))
said = np.abs(voice).mean(1)
if cuts: voice = room(voice, -21)

# Keys: a real press per letter and its release a moment later.
if cues.get("typing"):
    K = {f"{p.parent.name}/{p.stem}": load(p) for p in keys_dir.glob("*/*.mp3")}
    top = max(np.abs(K[f"press/GENERIC_R{i}"]).max() for i in range(5))
    row = {c: i for i, r in enumerate(["1234567890-", "qwertyuiop[]|", "asdfghjkl;'\"", "zxcvbnm,./?!:"]) for c in r}
    for line in cues["typing"]:
        t0, text = when(line["at"]), line["text"]; busy.append((t0, t0 + line["for"]))
        if line["for"] / len(text) < 0.05: print(f"typing {text!r}: {len(text) / line['for']:.0f} letters a second is faster than a person")
        for i, c in enumerate(text):
            big = {" ": "SPACE", "\n": "ENTER"}.get(c); r = rng.uniform(0.97, 1.03)
            t = t0 + line["for"] * (i + 1) / len(text) + (0 if c == "\n" else rng.uniform(-0.012, 0.012)); g = line.get("db", 0) + rng.uniform(-2.5, 1) + 3 * (c == "\n")
            put(keys, pitch(K["press/" + (big or f"GENERIC_R{row.get(c.lower(), 2)}")], r) / top, t, g, rng.uniform(-0.18, 0.18))
            put(keys, pitch(K["release/" + (big or "GENERIC")], r) / top, t + (0.10 if big else rng.uniform(0.065, 0.095)), g + 3)
    keys = room(keys, -15) * db(-12)

for h in cues.get("hits", []):
    x = load(audio / h["file"]); x = pitch(x / max(np.abs(x).max(), 1e-6), h.get("rate", 1)); e = np.abs(x).max(1); t = when(h["at"])
    put(fx, fade(x, 0.003, 0.06), t - (np.argmax(e > 0.12) if h.get("align") == "start" else np.argmax(e)) / R, h.get("db", -12) - 3, h.get("pan", 0))
    busy.append((t - 0.1, t + 0.3))

if m := cues.get("music"):
    x = load(audio / m["file"]); x /= max(np.sqrt(np.mean(x ** 2)), 1e-6); x = np.concatenate([x] * (N // len(x) + 1))[:N]
    level = m.get("level", [[0, 1]]); now = np.arange(N) / R
    gain = np.interp(now, [when(t) for t, _ in level], [g for _, g in level])
    k = int(0.18 * R); box = np.ones(k) / k; speaking = (np.convolve(said, np.ones(R // 20) / (R // 20), "same") > 0.004).astype(np.float32)
    duck = 1 - 0.55 * np.convolve(np.convolve(speaking, box, "same"), box, "same")
    music = (x * db(m.get("db", -29)) * (gain * duck)[:, None]).astype(np.float32)

for name, bus in dict(voice=voice, typing=keys, hits=fx, music=music).items():
    on = bus[np.abs(bus).max(1) > 0.002]
    if len(on): print(f"{name}: {20 * np.log10(np.sqrt(np.mean(on ** 2))):.1f} dB")
mix = voice + keys + fx + music
if not np.abs(mix).max(): sys.exit("cues.json: nothing to mix")
end = min(N, int(0.2 * R)); mix[N - end:] *= np.linspace(1, 0, end)[:, None]


def master(gain, out=None):
    "Glue, gain and limiter; returns the integrated loudness, and writes `out` when given."
    af = f"highpass=f=35,acompressor=threshold=-18dB:ratio=2:attack=8:release=140,volume={gain:.2f}dB,alimiter=limit=0.82:level=false:attack=2:release=60,aresample={R}"
    r = subprocess.run(["ffmpeg", "-hide_banner", "-nostats", "-y", "-f", "f32le", "-ar", str(R), "-ac", "2", "-i", "-", "-filter_complex",
                        f"[0]{af},asplit[a][b];[b]ebur128[m]", "-map", "[m]", "-f", "null", "-", "-map", "[a]", "-c:a", "pcm_s16le", *(["-f", "wav", str(out)] if out else ["-f", "null", "-"])],
                       input=mix.astype(np.float32).tobytes(), capture_output=True)
    if r.returncode: sys.exit(r.stderr.decode()[-600:])
    return float(re.findall(r"I:\s+(-?[\d.]+) LUFS", r.stderr.decode())[-1])


target, gain = cues.get("lufs", -14), 0.0
for _ in range(3): gain += target - master(gain)
print(f"mix.wav: {STOP:.2f} s, {master(gain, audio / 'mix.wav'):.1f} LUFS")

quiet, t = [], 0.0
for a, b in sorted(busy) + [(STOP, STOP)]:
    if a - t > 0.6: quiet.append(f"{t:.1f}-{a:.1f}")
    t = max(t, b)
print("nothing but music (s):", ", ".join(quiet) or "never")

if speak and "// <voice>" in src:
    h = R // 30; lv = np.array([said[max(0, i * h - h // 2):i * h + h // 2].mean() for i in range(int(STOP * 30))] + [0, 0])
    lv = np.clip((lv / np.quantile(lv[lv > 0.003], 0.9)) ** 0.8, 0, 1); lv[lv < 0.06] = 0
    table = f"priv const SPEAK: [[f32; 3]; {len(speak)}] = [\n" + "".join("    [%.1f, %.2f, %.2f]\n" % s for s in speak) + "]\n"
    table += f"priv const LEVEL: [f32; {len(lv)}] = [\n" + ",\n".join("    " + ", ".join("%.2f" % x for x in lv[i:i + 30]) for i in range(0, len(lv), 30)) + "\n]\n"
    film.write_text(re.sub(r"// <voice>.*?// </voice>", lambda _: "// <voice>\n// Written by scripts/mix.py: [speaker, from, to], and loudness thirty times a second.\n" + table + "// </voice>", src, flags=re.S))
    print(f"mouth tables written into {film.name}; build it again")
