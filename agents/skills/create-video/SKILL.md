---
name: create-video
description: "Create, change or review a video or its stills (launch, promo, explainer, demo, poster) with Bloodshot. Use for /create-video, \"make a video\", or \"storyboard this\"."
argument-hint: "[project path | URL | brief | film folder] [--mode full|plan|stills|review] [--format landscape|vertical|square] [--duration s] [--no-voice] [--no-music] [--no-sfx]"
---

# /create-video

A film is made in **rounds**. Each round shows the user the cheapest thing that can be wrong (a sheet of stills, then a short preview, then the film) and the next round starts from their answer. A finished render of an unapproved look is the most expensive mistake here.

`<skill-dir>` is this skill's folder. The engine is **Bloodshot**: read [`references/bloodshot.md`](references/bloodshot.md) before writing any film code.

## Taste

What this user has chosen, round after round. Start here; the user's words in the current request win.

- **2D that reads as 3D.** Flat shapes with an extruded side, one light, a contact shadow, squash on impact. It renders in about a minute. Path-traced 3D takes an hour and is used only when asked for.
- **Few things, very alive.** Characters and words on an empty background; no set, props, limbs or bubbles. The dynamism comes from squash, eyes that follow the action, words that fly and land, and one scene becoming the next.
- **The subject is the character.** Things are recognisable at a glance as what they are: a tool's own logo given eyes and a mouth, in its own colours.
- **The audience's own world.** The film takes place where its viewers work (for terminal people: panes, a prompt, monospace type), dark and near-neutral.
- **One accent colour with one meaning**, usually the product, absent until the product arrives.
- **A story with a joke in it.** Characters want something, fail, and get it through the product. Dialogue is short, spoken by real voices, and funny because of the situation.

## Modes

| Mode | Runs | Starts from |
|---|---|---|
| `full` (default) | every step | repo, URL or brief |
| `plan` | Understand and Story, then stop | repo, URL or brief |
| `stills` | [`references/stills.md`](references/stills.md) | a brief or a film |
| `review` | [`references/review.md`](references/review.md); ends with ranked fixes | any video |

A change to an existing film enters at the round it affects: new look → Look round; new line or timing → Preview; a fix → edit, re-render that stretch, Deliver.

**When the user says to go ahead without asking**, keep the rounds as your own checks, choose for them, and say what you chose at delivery.

## 1. Understand

Read the product: README, real commands, real UI, exact copy, logos, colours. For a URL, open it in a browser when the page is built by JavaScript. Resolve who watches, where they work, and what they should do afterwards. Ask only what the input cannot answer.

Secrets, internal hostnames, account ids and real people's data stay out of the plan, the film and anything sent to a voice service; use fictional stand-ins and say so.

For a video of a real terminal or agent session, also follow [`references/terminal.md`](references/terminal.md).

**Done when** `plan.md` in the output folder lists the source facts, each with its origin, and every claim the film will make is among them.

The output folder is `~/Videos/<project>-<year>/` (a new name if it exists), so the project's repository stays clean. A user-given folder wins.

## 2. Story

Write the story into `plan.md` with [`references/story.md`](references/story.md): one situation, one thread, each scene causing the next, the lines people say.

**Done when** the story passes the retell test in that file. In `plan` mode, show it and stop.

## 3. Look round

Follow [`references/look.md`](references/look.md). Draw **three looks of the same six story moments** as stills and put them on one sheet, one look per row, numbered. Show the sheet with the story in six lines, and recommend one.

**Done when** the user picked a look. A request for changes means another sheet, not a preview.

## 4. Preview round

Animate the first 20–30 seconds, which include the product's arrival, in the chosen look **with sound** ([`references/sound.md`](references/sound.md)). When voices are needed and none are chosen, include two or three casts performing the same scene.

**Done when** the user accepted the preview's story, pace and sound. Apply each remark to the whole plan, not only to the seconds shown.

## 5. Full film

Animate the rest in the same film file, then run every gate in [`references/review.md`](references/review.md).

**Done when** all gates pass on the final file.

## 6. Deliver

In the output folder: `video.mp4`, `poster.jpg` (the strongest settled moment), `share-copy.txt` (1–3 postable sentences in the film's tone), `README.txt` (how to rebuild), `film/`, `audio/`. Earlier finished versions move to `old/`. Run `film.sh clean`, which removes this film's scratch files from the Bloodshot checkout; path-traced scratch can reach gigabytes.

Tell the user, in this order:

1. The path, the length, and the story in a few lines.
2. **What you could not judge.** You see stills and measurements; you do not hear the film or watch it play. Ask them to watch once with sound, and name the moments worth their attention.
3. What to check before publishing: licences of sounds and voices, and other companies' logos.

Invite changes by time ("around 0:23").

## Guardrails

- Paid generation, installs and account setup follow the user's approval. The user saves API keys to a file from another terminal; keys never enter the chat or a command's output.
- Source code and pages run only when the user pointed at them; no login or paywall bypass.

*Partly adapted from /brag and /brag-slim, Copyright (c) 2026 Shunit Haviv Hakimi, MIT License.*
