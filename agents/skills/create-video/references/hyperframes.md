# Hyperframes adapter

Real HTML/CSS/JS composed on a timeline: HTML with `data-*` timing and one paused GSAP timeline, captured frame by frame in headless Chrome, encoded by FFmpeg. Needs Node ≥22 and FFmpeg. Commands below are checked against Hyperframes 0.8.140; confirm with `npx hyperframes --version` and `<command> --help`, and follow the installed version where they differ.

## Availability

1. `npx --no-install hyperframes --version`. A "missing packages" failure means the CLI is not installed; `npx hyperframes ...` would download it on first use, so ask for approval and name that command.
2. `npx hyperframes doctor --json` reports missing Node, FFmpeg or browser pieces; `npx hyperframes browser ensure` fetches the headless browser. Hand every missing piece to the user as an approval request.

## Guides

The official `hyperframes` skill carries the evolving API; layouts change between versions, so locate guides by role, not by file name:

| Role | Where it lived at the time of writing |
|---|---|
| render contract, project layout, work loop | `hyperframes` `SKILL.md` (Contract section). Read before writing HTML |
| canvas, fonts, tracks, safe areas | `hyperframes/references/format.md` |
| motion craft, transitions, keyframe diagnostics | `hyperframes/references/motion.md` |
| look, palettes, media treatment | `hyperframes/references/look.md` |
| placing and mixing audio | `hyperframes/references/sound.md` |
| command contracts: `init`, `check`, `snapshot`, `preview`, `render` | `hyperframes-cli` |
| ready-made effects, transitions, cards | `hyperframes-registry` (search before hand-writing a named effect) |

Resolution order: installed guides → official guides at the tag matching the installed version → a user-approved setup. Official sources: repository <https://github.com/heygen-com/hyperframes>, guides in its `skills/` directory. The entry skill's story, spec and storyboard interviews are skipped: `video-plan.md` and `composition-brief.md` already answer them. Where its motion defaults differ from [`motion.md`](motion.md) (for example camera easing), the house mechanics win. Run the CLI the way the installed skill says (it may route `npx hyperframes` through a bundled launcher).

## Compose

Working directories: scaffold from the output root, then `cd composition` for every other `npx hyperframes` command below (`lint`, `check`, `snapshot`, `preview`, `render`, `timeline`); outputs go back to the output root with `../`. A command given an explicit project path may run from anywhere.

1. Scaffold into `composition/`: `npx hyperframes init composition --non-interactive` (`--help` lists templates, `--video`, `--audio`). A website source can be captured with `npx hyperframes capture <url>` when `--help` confirms it; `catalog --query` and `add` pull ready-made blocks.
2. Build to the brief with the guides' rules. The ones that break renders:
   - Root `data-duration`, `data-width`, `data-height` and `data-fps` set from the plan (`data-fps="60"` by default whenever any text label moves; `30` only when no label moves — Hyperframes defaults to 30 if omitted); length comes from the root.
   - One paused timeline registered at `window.__timelines["<root data-composition-id>"]`, registered after the build finishes; build inside `document.fonts.ready` when measuring text.
   - Seek-safe motion only: every value derives from timeline time, seeded random and local files; `repeat: -1` only under a finite root duration; animate a child of a `.clip`, because the framework owns `.clip` visibility (`display`, `visibility` and `autoAlpha` tweens fail lint).
   - Named fonts get `@font-face` to local files; media, fonts and images live as files under `composition/` and load by relative path, so the render has no network dependency.
   - Every `<audio>` has an `id` (otherwise silent), no `crossorigin` on media, unique element ids, unique `data-track-index` per overlapping audio.
3. Placed audio follows [`audio.md`](audio.md); copy each file from `../work/audio/` into project-local `assets/audio/` (inside the current `composition/` directory) so it loads by relative path. Its sound guide covers mixing placed tracks. With voice, set the root duration to the narration length plus about 0.5 s.

## Gates

1. `npx hyperframes lint` while iterating (fast). An error here makes `check` report "0 samples", which means nothing ran; fix lint first.
2. `npx hyperframes check --json > ../work/check.json` is the build gate: runtime errors, failed requests, layout, WCAG contrast, motion assertions, with fix hints. Useful switches: `--snapshots`, `--samples N`, `--at t1,t2`, `--at-transitions`, `--strict`. Confirm with `check --help`.
3. Stills for review: `npx hyperframes snapshot --at t1,t2,...` (scenes) and `check --at-transitions` or `snapshot` at mid-transition times. `snapshot --zoom` inspects small text. These commands print where they wrote each PNG (or take an output option when `--help` lists one); copy every PNG into `../work/stills/` and read the copies.
4. `npx hyperframes preview --background` is optional and non-blocking; `render` does not wait for it.

**Build gate:** `check` exits successfully with zero errors and the stills sit in `../work/stills/`. Any remaining warnings are explained in `../work/` with stills showing why they are harmless.

## Render and sync

From `composition/`:

```bash
npx hyperframes render --quality draft --output ../work/draft.mp4   # iterate
npx hyperframes render --quality delivery --output ../video.mp4     # final
```

Quality names differ across versions (`draft|looks|delivery` in 0.8.140; older text says `draft|standard|high`); `render --help` is authoritative.

Return to the output root for the probe and cue check in [`review.md`](review.md). Resolved timeline for the duration gate: `npx hyperframes timeline --json` (from `composition/`). Placement check: the placed audio `data-start` values equal the plan's cue times; this shows placement only; the cue check covers sync. Beat claims follow the measured-beats rule in [`audio.md`](audio.md).

## Scene-by-scene rendering

For long videos (over about a minute) or many revisions, make each scene a self-contained sub-composition `compositions/NN-<name>.html` (own `data-duration`, styles and script; a transition lives inside one of its two scenes; shared files in `assets/`). Then, from the output root:

```bash
<skill-dir>/scripts/render-scenes.sh composition work/draft.mp4 --quality draft
<skill-dir>/scripts/render-scenes.sh composition video.mp4
```

It re-renders only scenes whose file or used assets changed, two at a time (`JOBS=1` for one), caches clips in `composition/renders/scenes/`, and joins them with ffmpeg without re-encoding. Keep audio out of the scenes and mix it once over the joined file with `-c:v copy`; test the mix filter on the draft first. The duration gate is the sum of scene durations. Confirm the script's `render -c` flag against `render --help` on the installed version.
