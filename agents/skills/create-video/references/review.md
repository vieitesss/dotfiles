# Review

Three gates, all required: the **technical gate** proves the file is correct; the **semantic gate** proves it says the right thing; the **aesthetic frame gate** proves it is worth watching. A render with wrong button text fails even if it looks good. Run them on drafts, fix, and run them again on the final. Verdicts and fixes go to `work/review.md`. Commands run from the output root unless stated.

## Technical gate

1. **Renderer check:** the adapter's build gate (Hyperframes `check`: runtime, layout, WCAG contrast; fframes `inspect`: canvas cutoff, missing glyphs, but not text overflow or contrast, so the stills carry that).
2. **Stills:** one at every scene's settled moment, plus frames inside every transition (camera moves, panel entrances, morphs, crossfades): every 0.25 s across the whole video or start, middle and end of each transition, whichever is denser. Settled frames are always clean; defects live mid-transition. Save them into `work/stills/` named so they sort in time order (`010.0-s1-settled.png`, `012.4-s1-s2-mid.png`); the adapter names the capture commands. Read each at full size. Any sampled frame with duplicated, offset or ghost text, a clipped or occluded element, or an element leaving frame without a story reason fails the render. `work/review.md` lists the timestamps actually checked.
3. **Render** the final to `video.mp4` and probe it:
   ```bash
   ffprobe -v error -show_entries stream=codec_type,width,height,r_frame_rate,nb_frames,duration -of default=nw=1 video.mp4
   ```
4. **Playback and motion check:** review includes playback, not only extracted stills. Watch the rendered video in motion — or measure per-frame label displacement across text-bearing segments against the ~7 px/frame budget in [`motion.md`](motion.md) — because temporal defects (judder, double-image ghosting, subpixel shimmer) exist between frames even when every extracted frame is clean. If a reported defect does not appear in extracted frames, suspect a temporal/playback artifact (frame rate, displacement, fractional scale) before changing DOM structure.
5. **With audio planned:** the loudness gate in [`audio.md`](audio.md), then sync. For each of 1–3 key cues (hook hit, reveal, payoff) at time `T`, extract the waveform around it and the frame at it:
   ```bash
   ffmpeg -v error -y -ss <T-0.5> -t 1 -i video.mp4 -filter_complex "[0:a]showwavespic=s=1200x240[w]" -map "[w]" -frames:v 1 work/cue-<T>-wave.png
   ffmpeg -v error -y -ss <T> -i video.mp4 -frames:v 1 work/cue-<T>-frame.png
   ```
   The frame shows the visible event landing and the waveform onset sits near the image centre (within 10% of the width, 0.1 s). A missed cue is fixed and re-rendered; a cue that cannot be observed is reported as unobserved, and "verified" is reserved for observed cues.

**Gate:** width x height and fps match the format; duration matches the renderer's resolved timeline and the plan within 0.1 s; an audio stream exists exactly when audio was planned; all stills were read; playback/motion check passed; with audio, loudness holds and each key cue is observed or honestly reported.

## Semantic gate

Verify content, not only looks. List every text string in the brief and plan (`On screen` lines, labels, buttons, formulas), then read every still at full size and tick, in `work/review.md`:

- [ ] Every brief text appears on screen.
- [ ] Each appears exactly once where the plan puts it (no duplicated labels).
- [ ] No duplicated, offset, trailing or ghost text anywhere, including mid-transition and mid-move stills: each label and its panel move as one layer. Correct text in the wrong place, or doubled, still fails.
- [ ] Each is spelled and cased exactly as in the brief, letter by letter.
- [ ] No on-screen text is missing from the brief or plan (no invented labels, placeholder copy or model-made words).
- [ ] Button, menu and UI text matches the source verbatim.
- [ ] Numbers, units and formulas match the source.
- [ ] Beat 1 shows the clean initial state: no warnings, errors or queues before the conflict beat.
- [ ] Every element reads as what it is (a queue is a stack or pyramid that grows and wobbles inside the scene, not decoration).
- [ ] No element exits frame unless the plan says it leaves; waiting elements stay inside the scene (stacked, piled or queued within frame).

**Gate:** every box is ticked; any miss is fixed and the affected stills re-captured.

## Aesthetic frame gate

Build a contact sheet from the stills, cells at one third of the canvas width (a phone-size proxy):

```bash
ffmpeg -v error -y -pattern_type glob -i 'work/stills/*.png' \
  -vf "scale=iw/3:-1,tile=4x3:padding=12:color=0x222222" work/contact-sheet-%02d.png
```

Judge it as a stranger scrolling a feed, not as the author. For every cell, answer in `work/review.md`:

- **One hero?** The eye lands on one thing first, and it is the scene's planned hero.
- **Legible at phone size?** Every line meant to be read is readable in the cell; anything smaller is clearly texture.
- **Motion with intent?** Comparing a scene's settled still with its neighbours, the camera moved and elements arrived by different named techniques; everything floating up the same way fails.
- **Camera moved?** Framing changes within every beat (scale, position or focus). A video whose camera never moves fails, however clean each frame looks. Large dead space in a settled cell is a framing failure.
- **Nothing clipped or occluded?** Every named element is fully inside the frame, and nothing covers or overlaps a panel it does not belong to (a bubble over the gate, a panel cut by the edge). Any clipped or occluded element fails the render.
- **One visual language?** Every element matches the scene's line weight, fills and type, or the plan justifies the exception.
- **Clean text entry?** Diagram text arrives row by row; no scrambled or glitching formulas or labels in any mid-transition cell.
- **Postable?** Any settled cell could be posted alone. Mid-transition cells show a choreographed handoff (a morph, wipe or whip), never a muddy double exposure.
- **Depth and color?** Layers separate; semantic colors keep their meaning across scenes.
- **Silence decided?** Every silent stretch is in the audio plan; a silent cut feels twice as long.

**Gate:** every cell passes, or its failure is fixed and the sheet rebuilt. Review mode on someone else's video produces the same verdicts plus a ranked fix list.

## Poster and frame-0 bake

Pick the strongest settled beat (text fully in, before its exit), usually the planned poster beat:

```bash
ffmpeg -ss 3.2 -i video.mp4 -frames:v 1 -q:v 2 poster.jpg
```

A frame on a fade or mid-transition gets nudged a few tenths and re-extracted. For social videos, offer the frame-0 bake and apply it only on a yes: it swaps frame 0 for the poster, same duration, audio untouched, so feed thumbnails show the poster.

```bash
ffmpeg -y -i video.mp4 -i poster.jpg \
  -filter_complex "[0:v][1:v]overlay=0:0:enable='eq(n,0)'[v]" \
  -map "[v]" -map 0:a? -c:v libx264 -crf 18 -preset slow -pix_fmt yuv420p \
  -c:a copy -movflags +faststart video.baked.mp4 && mv video.baked.mp4 video.mp4
```

Re-run the probe after the bake.
