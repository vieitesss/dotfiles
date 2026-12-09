---
name: usability
description: "Audit how easy a running app is to use: cold-walk its user journeys, count steps, measure layout and time to usable, and report friction with evidence. Use for /usability, 'usability audit', 'UX audit', 'how easy is this to use', or 'find friction'."
---

# Usability

Find the **friction** a real user hits: steps beyond what the goal needs, actions they cannot find, layout that looks slightly off, text whose rank is unclear, a wait before the app accepts input. Every finding carries evidence a reviewer can open: a screenshot, an ARIA snapshot, script output, or a walk transcript.

The audit is read-only for the repo. Write evidence under `.agents/usability/RUN/` at the checkout root (`RUN` = `date +%Y%m%d-%H%M`), uncommitted.

## 1. Frame

Drive the app through the repo's `verify-*` skill: its Launch, Doctor, Drive, and Cleanup sections are how you start, check, operate, and stop it. With no `verify-*` skill, stop and point the user at `/create-verification-skill`.

Pick the journeys: the ones the user named, or the most frequent user goals from the verify skill's feature map. For each journey write down:

- **Persona:** who the user is and what they already know.
- **Goal:** in the user's own words.
- **Start state:** where the user begins (fresh launch, a seeded screen).
- **Essential steps:** the actions the goal itself demands (each input the user must supply, plus one commit).
- **Optimal path:** the shortest path you find by driving it yourself with the feature map, counted in actions (click, key, command, field).

**Complete when:** every journey has all five, and the optimal path was driven, not read.

## 2. Walk cold

Run each journey as a **cognitive walkthrough** by a **cold walker**: a fresh Subagent (`subagents` skill, ad-hoc, `--cwd` a scratch directory outside the repo) that knows only its brief. The brief carries the persona, goal, start state, the verify skill's Drive commands for raw input (click by role and name, type, key, screenshot, snapshot), and the evidence directory.

The walker pursues the goal from what the screen shows. At every step it records:

1. what it looked for, in its own words;
2. what it saw (ARIA snapshot or screen text, plus a screenshot);
3. what it chose and why;
4. whether the result matched what it expected.

It stops at the goal or at twice the optimal path, then reports `reached` or `gave up` with the step count.

When no Subagent can be launched, walk it yourself before rereading the map, and mark that journey's discoverability findings `judged`.

**Complete when:** every journey has a transcript with a step count and evidence per step.

## 3. Measure

On every screen a walk visited:

- **Web:** `node scripts/layout.mjs <url> --ready <selector-of-primary-action> --out <dir>`, once on desktop and once with `--mobile` (the `web-perf` 4× phone). It prints time to usable and layout candidates as JSON, and saves `screen.png` and `aria.txt`. For jank during an interaction, run [`../web-perf/VERIFY.md`](../web-perf/VERIFY.md) on that interaction.
- **TUI or CLI:** `scripts/startup.sh -r '<regex-only-on-the-usable-screen>' -o <dir> -- <launch-command>`, at the default 80x24 and again at the size the app targets. It prints time to usable over 10 runs (including ~15 ms of tmux startup) and saves the final screen. It runs a private tmux server, so the user's sessions stay untouched.

Script paths are relative to this skill's directory.

**Complete when:** every visited screen has a measurement, or a note naming why it could not run.

## 4. Inspect

Read [`RULES.md`](RULES.md) and [`CALIBRATION.md`](CALIBRATION.md). Apply every rule to every visited screen and journey, using the transcripts, measurements, screenshots, and snapshots. Each calibration entry is a pattern to hunt for on every screen.

**Complete when:** every rule has a verdict per screen or journey: `pass`, `friction`, or `n/a` with a reason.

## 5. Filter

- **Proven:** a measurement past a RULES.md budget, or a cold walk that hesitated, backtracked, or went past the optimal path, quoting the step.
- **Judged:** a rule broken in a screenshot with no number or walker evidence behind it. Keep it, labelled `judged`.
- **One cause, one finding:** collapse repeats of the same cause (one misplaced margin flagged on three text edges) into one finding listing every place.
- **Consistency across pages** belongs to `component-finder`; reference it when the friction is two screens styling one element kind differently.

**Complete when:** every `friction` verdict is a proven or judged finding, or folded into one.

## 6. Report

Start with the journey table:

| Journey | Essential | Optimal | Cold | Outcome |
| ------- | --------- | ------- | ---- | ------- |

Then each finding, worst first:

- **Severity:** 🔴 blocks or misleads the goal · 🟠 slows the user or makes them hesitate · 🟢 polish
- **Kind:** `proven` or `judged`
- **Where:** screen and journey step
- **Rule:** the RULES.md rule
- **Evidence:** paths under `.agents/usability/RUN/`
- **Fix:** a concrete change that keeps the screen as self-explanatory as before; when a fix removes a step, name what the user still sees to know where they are.

End by asking the user what they saw that the report missed. For each miss they name, append an entry to `CALIBRATION.md` in its format, and propose the rule change when the miss generalizes.
