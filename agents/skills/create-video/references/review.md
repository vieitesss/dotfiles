# Review

Run on the preview and on the final file. Write what failed, its cause and the fix into `work/review.md`. `film.sh check DIR VIDEO` prints the measurements and makes the one-frame-per-second sheet.

## Technical

- 1920x1080 (or the asked format) at 60 fps; length equal to `T_STOP`; no black frames.
- About -14 LUFS, peak below -1 dBFS. No silence over 0.5 s except the one chosen.
- `film.sh build` reports no missing shapes or letters.
- Transitions: extract each at 10 frames a second or denser and read the frames. Settled frames are usually clean; doubled, clipped or trailing text lives in the moves.
- Text being read moves less than 7 px a frame. A flaw the user sees but the frames do not show is temporal: frame rate, displacement or fractional scaling.

## Words

- Every line of the plan is on screen once, spelled and cased as planned; nothing else is.
- Commands, UI rows and numbers match the product's source.
- The transcript of the final file contains every spoken line.

## Story

Look at the one-frame-per-second sheet as a stranger, muted, without the plan.

- The retell test in [`story.md`](story.md) passes from pictures alone.
- Each place, character and machine is recognisable in its first second.
- Nothing asks to be read while something else moves.

## Picture

- The frame rules in [`look.md`](look.md) hold on every settled frame, also at phone size.
- Each scene has a purposeful camera move and comes to rest for reading.
- Characters look at the action; what is hit reacts.

**A defect that comes back** after a fix gets diagnosed before the next change: frames at that time, what moves in each, the shared cause written down.

**Pass** means every line above was checked on this file. Report anything unchecked as unchecked.
