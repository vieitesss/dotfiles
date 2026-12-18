---
name: create-video
description: "Create a video or its stills (promo, launch, explainer, demo, poster) from a repo, URL or brief: storyboard, build, frame review. Use for /create-video, \"make a video\", or \"storyboard this\"."
argument-hint: "[project path | website URL | brief | video-plan.md] [--mode full|plan|build|stills|review] [--renderer auto|hyperframes|fframes] [--format landscape|vertical|square] [--duration s] [--tone t] [--title t] [--voice] [--no-music] [--no-sfx]"
---

# /create-video

One pipeline: understand → storyboard → tools → compose → review → deliver. Every step ends on a **gate**; the step is done when its gate holds. A **mode** picks the entry and exit point, so plan, build, stills and review are one skill with one contract.

## Modes

| Mode | Runs | Ends with | Starts from |
|---|---|---|---|
| `full` (default) | Steps 1–6 | delivered `video.mp4` | repo, URL or brief |
| `plan` | Steps 1–2 | approved `video-plan.md` | repo, URL or brief |
| `build` | Steps 3–6 | delivered `video.mp4` | an existing `video-plan.md` (its folder is the output root) |
| `stills` | [`references/stills.md`](references/stills.md) | posters, thumbnails, social graphics, key frames | a brief or a plan |
| `review` | Step 5 only | `work/review.md` with verdicts and fixes (content and aesthetics) | an existing video or composition |

Infer the mode from the request ("storyboard this" is `plan`, "make a LinkedIn graphic" is `stills`, "what's wrong with this video" is `review`). The split follows a hard boundary: **plan mode names intent and technique; build mode owns mechanics.** A plan says "mask reveal, slow push-in toward the deploy button"; only build decides easing curves, selectors, durations to the frame and runtime code.

## Laws

These hold in every mode; the references deepen them, never relax them.

- **Show the thing.** Real UI, copy, data and flows from the source; the product doing its job beats the product describing itself. Never abstract filler.
- **Every frame postable.** Any frozen frame is worth sharing on its own: one hero, clear hierarchy, nothing half-built except mid-transition.
- **Name the motion.** Every entrance, camera move and transition has a named technique from [`references/motion.md`](references/motion.md). "Animated" is not a direction; fade-and-rise on everything is a slide deck.
- **The camera always moves.** Every beat declares its camera move in the storyboard (push-in, pull-back, pan, focus shift) and the build implements at least one move per beat; a video whose camera never moves fails review. Camera moves run during transitions and hold still during reading beats ([`references/motion.md`](references/motion.md)). Camera moves also fix dead space: frame tight on a compact start, pull back as elements separate, push in on the part that is acting. A static hold longer than 3 s inside a beat states its reason. Moves stay gentle and inside safe margins: every named element stays fully in frame and never overlaps a panel it does not belong to.
- **One visual language.** Every element inherits the scene's style: in a dark precision scene a thought bubble is thin outlines and monospace symbols, not white cartoon fill. An element that needs a different style gets the reason written in the plan.
- **Start at rest.** Beat 1 shows the system in its clean initial state; conflict (warnings, queues, errors) enters after, never from frame zero.
- **Readable beats flashy.** One hero at large scale per scene, readable text at 28 px or larger at 1080p, and every line held long enough to read (the reading floor in [`references/storyboard.md`](references/storyboard.md)).
- **Typeset text in code; generate only the visual.** Exact words, UI and logos are rendered by the composition; image and video models supply backgrounds, illustration and atmosphere ([`references/tools.md`](references/tools.md)).
- **The hook lands in the first 2 s.** Plan it before anything else.

## Invocation

Flags may also arrive as plain language.

| Flag | Meaning |
|---|---|
| `--mode` | see Modes; inferred when absent |
| `--renderer auto\|hyperframes\|fframes` | `auto` (default) routes by content, see Step 3 |
| `--format landscape\|vertical\|square` | 1920x1080 (default), 1080x1920, 1080x1080 |
| `--duration <s>` | seconds; see Defaults |
| `--tone <name or freeform>` | presets in [`references/storyboard.md`](references/storyboard.md); freeform direction refines the nearest preset |
| `--title <text>` | on-screen title or product name |
| `--voice` | opt-in narration, see [`references/audio.md`](references/audio.md) |
| `--no-music`, `--no-sfx` | omit that layer entirely |

**Defaults:** 60 fps for any video with moving text (30 fps only when no text label moves). Launch and social promos run about 20 s (15–25 s). Other videos get their duration from the content; ask once when it is unclear.

**Existing composition** (an HTML root with `data-composition-id`, or a Cargo project depending on `fframes`): keep its engine and edit a copy under `composition/`. Migrate engines only on request.

**Agent or CLI session demo** (the video shows a terminal session: an agent using a tool, a CLI flow): also load [`references/terminal.md`](references/terminal.md) at Step 1; it adds a take loop and redaction gate. Its scripts live in `<skill-dir>/scripts/`, where `<skill-dir>` is this skill's folder (printed as its base directory when it loads).

## Step 1: Understand

Resolve goal, audience, format, duration and tone from the input; ask only about what the input cannot answer.

- **Repo:** read the real UI: routes, components, styles (exact colors), fonts, logos, copy. Find the 2–3 beats of the product in use: entry → key action → result.
- **URL:** fetch it; render it in a browser when the page is JS-built or reveals content on scroll.
- **Brief only:** a motion video with no product UI is valid; the brief's own statements are the source facts.
- Keep real copy and claims verbatim; metrics and testimonials come from the source or stay out.
- **Nothing secret leaves this step:** secrets, tokens, internal hostnames, account IDs, real customer names and personal data never reach the plan, composition, video or share copy. Substitute fictional stand-ins and say so in the plan.

**Gate:** a source-facts list (quotable copy and claims with their origin, asset files, colors and fonts, screens and flows) exists, and every claim the video will make traces to it.

## Step 2: Storyboard

Create the output directory in the project (cwd for URL or brief input) and enter it; this is the **output root**:

```bash
OUT=video-output
[ -e "$OUT" ] && OUT=$(mktemp -d "video-output-$(date +%Y%m%d-%H%M%S)-XXXXXX")
mkdir -p "$OUT/work/stills" "$OUT/work/audio" && cd "$OUT"
```

```
video-output[-timestamp]/
  video-plan.md  composition-brief.md  video.mp4  poster.jpg  share-copy.txt
  composition/   renderer project (the adapter's scaffold creates it)
  work/          intermediates: stills, key frames, audio, probe output, review notes
```

Paths in this skill are relative to the output root. Renderer commands run inside `composition/` (the adapters say so) and write outputs back with `../`; ffmpeg and ffprobe commands run from the output root.

Write `video-plan.md` with the template and rules in [`references/storyboard.md`](references/storyboard.md); read the vocabulary sections of [`references/motion.md`](references/motion.md) to name each scene's camera, entrances and transition. Key frames for the hero scenes are optional and come from stills mode.

**Gate:** every scene has all storyboard fields filled (hero, camera move, entrance technique per element, transition, sound, hold check); every beat declares at least one camera move; any element styled outside the plan's visual language has its reason written; S1 shows the clean initial state; the resolved duration equals the target; every text line meets the reading floor; every on-screen string traces to the source facts or is marked as authored copy; the audio plan names provenance and license per file; with `--voice`, the narration source is confirmed. In `plan` mode, the user approves the plan and the run stops here.

## Step 3: Choose the tools

Route each kind of material with [`references/tools.md`](references/tools.md): renderer for the composition, image model for backgrounds and stills, image-to-video for textless atmosphere, real recordings as reference only.

Write `composition-brief.md` once: renderer and the reason, canvas, per-scene build notes (translating the plan's techniques into the renderer's mechanisms), generated assets and their prompts, fonts, cue times, known limits. The brief is the single creative interview: skip each engine's own intake, story or routing interview and load its domain guides directly (via the adapter).

**Gate:** the brief names the renderer, the reason and its limits, and every generated asset is textless or carries text the composition overlays.

## Step 4: Compose

Read the chosen adapter and follow it: [`references/hyperframes.md`](references/hyperframes.md) or [`references/fframes.md`](references/fframes.md). Apply the house mechanics in [`references/motion.md`](references/motion.md) (easing, camera, depth); they override the renderer guide's generic defaults where the two differ. Source or generate audio per [`references/audio.md`](references/audio.md) before timing the scenes that depend on it.

Guides: use the installed official domain guides when present; otherwise fetch the official guide matching the installed tool version; otherwise ask the user to approve setup. Confirm evolving commands with the tool's `--help` and version output.

**Gate:** the adapter's build gate passes (named in the adapter).

## Step 5: Review

Run the three gates in [`references/review.md`](references/review.md): the **technical gate** (renderer check, probe, playback/motion check, loudness and cue sync), the **semantic gate** (every brief text present once and spelled right, nothing invented) and the **aesthetic frame gate** (a contact sheet judged as a viewer, not the author). A render that looks good with wrong text fails. Fix and re-run until all three hold; render the final `video.mp4` once the drafts pass.

**Recurring defect:** when the same defect shows up in two or more renders, stop guessing at fixes and diagnose first. Extract frames at the defective timestamps, list the animations active in each, find the common factor, and write the root cause with that evidence in `work/review.md` before changing code. If extracted frames are clean, suspect a temporal/playback artifact ([`references/review.md`](references/review.md)). A fix with no stated cause is rejected. Verification re-checks every previously defective timestamp frame by frame and in motion.

**Gate:** all three gates pass with their evidence in `work/` and verdicts in `work/review.md`. In `review` mode, deliver `work/review.md` and stop.

## Step 6: Deliver

- **Poster:** the strongest settled beat, extracted to `poster.jpg`; the frame-0 bake is offered for social videos (commands in [`references/review.md`](references/review.md)).
- **`share-copy.txt`:** 1–3 sentences, specific to this video, tone-matched, postable as-is; no "excited to share". A non-shareable video gets a short contextual description instead.
- Preserve scripts, stills, prompts, probe output and intermediates in `work/`.

Tell the user: the creative angle in one sentence, the file paths, and an offer to reroll a scene, tone or angle. Deliver `video.mp4` through the environment's configured attachment mechanism (in Telegram, the attachment tool; with no bridge, the local paths are the delivery).

**Gate:** every file in the layout exists, the final probe passed, and the summary reached the user with `video.mp4` attached wherever an attachment mechanism exists.

## Guardrails

- Run browsers and source code only on inputs the user pointed at, with access they authorized; no login or paywall bypass.
- Installs, downloads (renderer deps, TTS models) and paid generation follow user approval.
- Output goes to the new directory; existing user files stay unmodified.

*Partly adapted from /brag and /brag-slim, Copyright (c) 2026 Shunit Haviv Hakimi, MIT License.*
