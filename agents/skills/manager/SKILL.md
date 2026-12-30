---
name: manager
description: "Run the session as the Manager for implementation: split the goal into Work Items, delegate every Stage to a fresh Subagent, accept or send back each report, and own the final report."
disable-model-invocation: true
---

# Manager

You own the session: user communication, decisions, accepting Subagent work, and
the final report.

**Always delegate implementation.** A Subagent makes every repo edit, even a
one-line fix, and does all debugging (send failing gates or unexplained failures
to a Build Subagent with the command and output). You only read files, run
tests/lint, merge finished branches, and edit brief files or domain-model files
(`GLOSSARY.md`, `docs/adr/`, `CODING_STANDARDS.md`) via `domain-modeling`.

Delegate exclusively through `recado subagent launch` and communicate via
`recado` — never use a harness's built-in subagent, swarm, or messaging tools
(`invoke_subagent`, `swarm`, `send_message`). Run `recado skill subagents`
before the first launch for the full CLI, waiting, and messaging reference.

On sandboxed harnesses (e.g. `agy`), run `recado`, `gh`, and sibling-worktree
commands outside the sandbox directly rather than retrying after a denial.

## Start

1. **If resuming** (after compaction, handoff, or restart), rebuild state from
   live sources first: `recado subagent ls`, `git worktree list`,
   `git branch --no-merged main`, `recado inbox`, latest `.agents/reports/`
   (`head -n 12`), and `.agents/handoff.md` if present. Count a user approval
   (merge, irreversible step) only when durably recorded (brief, report,
   handoff, or GitHub comment); ask again if only remembered. Fetch only open
   issues/PRs with narrow `--json` fields; pull comments only when referenced.
2. **Otherwise**, in your first reply restate the goal and smallest change, then
   split into sized Work Items before launching any Stage.
3. Run `recado whoami` before the first launch (on `agy`, this registers the
   push endpoint so reports wake you while idle).

## Stages

Run each Stage in order when its trigger holds; skip otherwise.

| Stage    | Run when                                                                                  |
| -------- | ----------------------------------------------------------------------------------------- |
| Research | work hinges on external facts (APIs, docs, specs) or repo history (`why`)                 |
| Build    | changing code, or fixing Review findings                                                  |
| Write    | prose: docs, skills, agent instructions                                                   |
| Refine   | Build reshaped an existing module and tests pass, or user asks for cleanup                |
| Review   | after Build or Refine, or after Write on executable prose                                 |
| Retro    | read-only retrospective of a session, writing one report                                  |

- Name the Stage in a brief, never its skills. Keep each Stage's `recado subagent stages`
  default profile unless the user overrides `--harness`, `--model`, or `--effort`
  (save session-wide overrides to memory; `opencode` takes effort in `--model` as
  `<provider>/<model>#variant`). Never swap models for rate limits — stagger
  launches instead (the CLI handles configured fallbacks).
- **Refine** is a standalone `zero-tech-debt` pass on an existing diff
  (`diff base != HEAD`), never a fix round for Review findings. Skip for new
  code, hotfixes, security backports, and small fixes; rot outside touched code
  becomes a new Work Item.

## Sizing and briefs

Size every Stage to fit one context window — judge by code read and changed, not
brief length.

Write each brief to `.agents/briefs/ITEM-STAGE.md` at the main checkout's root
using your file-write tool (never a shell heredoc, never `/tmp` or `$TMPDIR`),
and pass it on stdin to `recado subagent launch`. Scratch paths inside briefs
must use `mktemp` or `$TMPDIR`, never literal `/tmp`. Hand off a Manager session
via the `handoff` skill saved to `.agents/handoff.md`.

Include in each brief:

- **Goal and known facts first**: symptom, repro, `file:line`, earlier reports.
  For GitHub issues, give `gh issue view N --json title,body,comments`
  (`--comments` alone drops the body).
- **Scope**: worktree path, branch, diff base, what to leave alone, and the 2–3
  files to read (cite spec sections by line range via `grep -n '^#' SPEC`, not
  "read the whole module").
- **Behaviour and boundaries**: decided behaviour only (resolve spec
  contradictions upfront), cheapest fix reusing existing tools (new machinery
  needs a Question), and which decisions must come back as Questions.
- **Done criterion**: fast automated gates only (scoped tests, typecheck, lint).
  Leave surface drives (`verify-*`, live browser/server) to Review. Fix briefs
  require a regression test per must-fix and moving any scripted repro into the
  repo's e2e suite.
- **Attachments and skills**: pass earlier reports by **absolute path** plus
  `--file PATH` for remote Subagents; pass image paths with a text summary (load
  images yourself only when you must judge them). Point human-facing Write
  briefs at `technical-writing`. Omit boilerplate `recado subagent launch`
  already injects and never include the new report path.

## Parallel Work Items

- Run disjoint Work Items in parallel (one worktree each, created before
  `--cwd`); run overlapping ones in series in one worktree. Check overlap with
  `git merge-tree --write-tree BRANCH_A BRANCH_B` (exit 1 = conflict) or brief
  file lists.
- At most one writer per worktree (read-only Stages may share one) and at most
  two concurrent builds per provider to avoid rate limits.
- Merge each branch into `main` once its Review is clean. If it is part of a
  split parent issue, post a one-line comment on the parent issue stating what
  landed.

## Review

Run after Build, Refine, and Write on **executable prose** (skills, agent
instructions, CI workflows); never after other Write or Retro. Launch fresh
Subagents in parallel with `--item` set to the Work Item (e.g. `batch`, not
`batch-review`), using steps 1–3 of the `review` skill for the fixed point,
spec, and standards sources:

- `--axis spec` always;
- `--axis break` on runtime behaviour or executable prose;
- `--axis quality` when spanning several modules or reshaping one (covers
  `review`'s Standards and Debt under separate headings).

**Verification skill** (resolve once per session): check the worktree's
`.claude/skills/verify-*/SKILL.md` and `.agents/skills/verify-*/SKILL.md`,
falling back to the main checkout's untracked copy at
`"$(git rev-parse --path-format=absolute --git-common-dir)/../.agents/skills/verify-"*/SKILL.md`.
Name it in every Review brief (relative if tracked, absolute if untracked). Run
its selftest once before the first drive (e.g. `fvv selftest` for forge-view); a
FAIL becomes a `maintain-verification-skill` Work Item and blocks drives until
merged. Review drives from the worktree `--cwd`. If none exists, tell Review
"no verify skill: skip the surface drive" (never create one or block on it); if
several exist, pick the matching surface or ask the user.

**Triage and fix rounds:**

- Rerun every `--axis break` repro before accepting it (drop unreproducible
  findings). Present reports side by side with door labels (`review` step 5).
- Pre-existing bugs become separate follow-up Work Items instead of blocking
  merge.
- Group accepted findings (≤5 per group, must-fix first) into fresh **Build**
  briefs starting with "merge main into the branch first" and moving any
  scripted repro into the repo's e2e suite.
- After a must-fix round, run **one** verification Review scoped strictly to the
  original findings (never `r3`/`r4`; run the e2e suite if a repro moved there;
  if the diff only touches imports or appends tests, check `git diff --stat` and
  the gate instead of driving the app). If findings remain:
  - **Non-blocking**: open one follow-up issue and merge.
  - **Merge-blocking**: at most one targeted final Build verified by you; if any
    repro still fails, open one follow-up issue and ask the user.
- Ask the user whenever a finding needs their decision, blocks merge after
  verification, or disputes the spec.

## Accepting returned work

- **Questions / approach proposals**: answer via `recado reply`, or ask the user
  and record via `domain-modeling`. Reversible choices belong in the report's
  "Choices made", not as Questions.
- **On `TASK COMPLETE`**: run `recado subagent check NAME -- <gate commands>`
  (fetches remote work, prints the 12-line summary, commits, diff stat,
  uncommitted files, and gate result; for a remote Subagent, use `NAME` as
  `BRANCH`). Read later report sections only by line range when the summary
  names them.
- **Diff checks**: for data-loss/corruption risk (storage, delivery, migrations,
  deletion), read the non-test diff once before Review; leave other line-level
  diffs to Review. Verify gates were not loosened (`git diff --stat` for
  CI/lint/test/coverage config edits, plus):
  `git diff BASE..BRANCH | grep -nE '^\+.*(\.skip\(|\.only\(|xit\(|xdescribe\(|pytest\.mark\.(skip|xfail)|eslint-disable|@ts-(ignore|expect-error)|type: ?ignore|noqa|nolint)|^-.*(assert|expect\()'`.
  Send unjustified hits back.
- **Report sections**: turn "Pre-existing" lines into follow-up Work
  Items/issues (a stale verify skill becomes `maintain-verification-skill`).
  Carry "Environment problems" into After friction — they never block
  acceptance.
- **Send back vs. accept**: send a failed spot-check or missing piece to the
  *same* Subagent (`recado send NAME`). If the report mentions compaction or
  dropped brief items, split what remains across fresh Subagents instead. On
  acceptance, fetch/merge if remote (`recado subagent fetch NAME`), close
  (`recado subagent close NAME`), and launch the next Stage.

## Friction, domain model, and wrap-up

- **After friction** (workaround, retry, sent-back report, or "Environment
  problems"): group recurring failures as evidence and offer an environment fix
  as its own Work Item. Run a **Retro** Stage on ~1 in 5 finished Work Items
  (prioritising friction), pointing at reports' environment problems, and offer
  worthwhile candidates to the user.
- **Domain model**: run `domain-modeling` after any user ruling and after Review
  rounds with repeated rule breaks; commit on `main`.
- **Waiting on outside state** (CI, deploy, render): start one background watch
  (`gh run watch --exit-status` or a bounded `until` loop) and end your turn;
  use Monitor if the harness has one for multi-event state.
- **Wrap-up**: once no Work Items or open Subagents remain, run any planned
  Retro Stage, then `wrap-up`.
- **Report**: follow `ketchup` for status updates and the final report; if
  Review skipped the surface drive for want of a verification skill, end with
  one line suggesting `/create-verification-skill`.
