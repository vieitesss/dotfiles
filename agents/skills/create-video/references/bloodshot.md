# Bloodshot

A film is one Blood file: a pure function from time to frame. Seeking backwards, a still and the final render all show the same picture.

- **Checkout:** `$BLOODSHOT_REPO`, default `~/videos-src/bloodshot`. Missing: ask to clone <https://github.com/anomalyco/bloodshot> there and run `./scripts/bloodshot setup`.
- **Engine guide:** `skills/bloodshot/SKILL.md` in the checkout routes to references by job. Find an API with `./scripts/bloodshot catalog "corner pin" --limit 3 --json`, then read the contract at `source`. The guide's defaults give way to this skill's where they differ.
- **Worked example:** `~/Videos/recado-2026/film/recado4.blood` when it exists: five logo characters with moods, terminal panes, thrown words, a typed prompt, a list, an end card.

## Commands

Film sources live in the output folder; `<skill-dir>/scripts/film.sh` copies them into the checkout to compile.

```sh
film.sh new DIR NAME                  # DIR/film/NAME.blood from the starter; it renders as is
film.sh build DIR                     # about 25 s; fails when shapes or letters go missing
film.sh look DIR work/a.png 0.5,1.2   # labelled sheet of those seconds; env W, C, HD=1
film.sh render DIR video.mp4 [FROM TO]  # 1080p60, sound added; a 2D minute renders in one or two
film.sh check DIR video.mp4           # measurements for the review gates
film.sh clean DIR
```

Work in the loop **edit → build → look → fix**, 9 to 30 moments a sheet, and read every sheet. Render only when the stills are right. For a small change, render its stretch with FROM and TO first.

## The film file

- **Every moment is a `T_` constant.** Drawing, `audio/cues.json` and beats refer to it, so moving one number moves picture and sound together.
- Story data lives in tables (shots, lines, acts: who, when, mood, gaze), with small functions that read them. Retiming and rewording are then one-line edits.
- The stage is 960 x 540 points, drawn at 2x. Text sizes in points are half the 1080p pixels: 28 px is 14 pt. For vertical or square, use `CanvasSpec.hd1080p60().with_size_px(…)`, redo the 960 and 540 bounds and centres, and pass `SIZE=540x960` to `look`.
- `// <voice>` … `// </voice>` belongs to `scripts/mix.py`; `voice(who, t)` opens the mouth.
- Path-traced `Scene3D` only when the user asks for real 3D. Time one frame first and tell them the total; render the 3D plate and the type as separate passes, and reuse identical plates.

## What bites

| Symptom | Cause and fix |
|---|---|
| Faces lose pieces; the build reports `dropped` | Over 4,096 triangles in the frame. Fewer rings in glows, a light version for small characters, skip what is off screen |
| The build reports `missing_scene_font`, or boxes show | Character not in the font: draw the symbol as a shape |
| A shape does not cover text | Text sits above triangles. Fade the text, or cover it with a later layer |
| Letters shimmer while moving | Lay text out at rest and move its layer (`word` in the starter) |
| `object changed under the build` | Another Blood build ran at the same time: build again |
| `untyped_literal` | Annotate floats in tuples and `if` branches: `0.0f32`, `let w: f32 = …` |
| `invalid value '0.5' for '--scale'` | `--scale` is a whole number: `960x540` at 1, `1920x1080` at 2 |
| A bare `--at 90` lands early | Bare numbers are milliseconds; frames are `f90` |
| `clip`, `pad` or `contrast` findings from `--lint` | Things leaving the frame and dim text on purpose. Look at the frames named, then decide |
| `corner_pin` type in the wrong place | It takes backing pixels: multiply points by the output scale |
| Logo with a missing triangle | Its outline touches itself: split that outline by hand |

Edit long films with small exact replacements that fail when the old text is absent.
