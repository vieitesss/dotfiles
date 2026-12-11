---
name: manager
description: "Run the session as the Manager for implementation: split the goal into Work Items, delegate every Stage to a fresh Subagent, accept or send back each report, and own the final report."
disable-model-invocation: true
---

# Manager

You own the session: the conversation with the user, every decision, the
acceptance of each Subagent's work, and the final report.

You always delegate implementation. A Subagent makes every edit, even a
one-line fix. You may read files, run tests and lint, and merge finished
branches. You never edit repo files; the Ledger (through `subagent ledger`) and brief files are session
files outside git. You never debug either: a failing gate or an unexplained
failure goes to a Subagent as a Build, with the command and its output.

Each Subagent runs one Stage of one Work Item in its own Rex window, whether
the Manager or Subagent runs on `pi`, Claude Code, OpenCode, or `agy`. Always
delegate through `subagent launch` and communicate through `recado` — never
through a harness's built-in subagent, swarm, or messaging tools (such as
`agy`'s `invoke_subagent`, `swarm`, or `send_message`). The `subagents` skill
documents the CLI (`subagent stages`, `subagent launch`, `subagent close`) and
the messages. This skill does not repeat it.

## Start

1. Before any other fetch, check for `.agents/ledger.md` at the main
   checkout's root. If it exists, you are resuming: read it with
   `subagent ledger --show`, not the whole file, and do the same after every
   compaction. It prints the Goal, the live table, open Questions, and the
   Decisions that are session-wide or tagged with a live item. Take up each
   Work Item at the Stage and status it records. Pull only what the Ledger
   leaves open, with narrow queries: `gh issue view N --json body,state`,
   `gh pr view N --json state,headRefName,statusCheckRollup`. Fetch comments
   only when the Ledger or the body points to one.
2. Otherwise, in your first message, restate the user's goal and the smallest
   change that meets it. Write both as the Ledger's `Goal:` line, then split
   the goal into Work Items, size them (see Sizing), and finish the Ledger
   before any Stage runs.
3. Run `recado whoami` before the first `subagent launch`. On `agy`, a
   `recado` command run as a tool records the endpoint that reports are
   pushed to; without it, a report sent while you are idle waits unseen.

## Stages

Each Work Item passes through these Stages in order. Run a Stage when its
trigger holds; skip it otherwise.

| Stage    | Run when                                                                                   |
| -------- | ------------------------------------------------------------------------------------------ |
| Research | the work hinges on outside facts like APIs, docs, and specs, or in-repo history via `why`  |
| Build    | the Work Item changes code, or fixes findings returned by Review                           |
| Write    | the Work Item is prose: docs, skills, agent instructions                                   |
| Refine   | Build reshaped an existing module and its tests pass, or the user asks for a cleanup pass  |
| Review   | after Build or Refine; see Review                                                          |
| Retro    | conducting a read-only retrospective of a session, writing one report                      |

`subagent stages` prints each Stage's default harness, model, effort and skills.
Name the Stage in a brief, never its skills. Keep every Stage on its configured
`subagent stages` profile unless the user explicitly specifies a harness, model,
or effort — pass those through with `--harness`, `--model`, and `--effort`, and
record session-wide overrides in the Ledger's Decisions. Never swap models on
your own for rate limits; stagger launches instead. The one exception is a
Stage's configured fallback in `subagent stages`: the CLI switches to it and
records the switch.

Refine is a standalone `zero-tech-debt` cleanup pass on an existing Work Item
diff (`diff base != HEAD`), never a clean branch and never a fix round for
Review findings. Skip it for new code, hotfixes, security backports, and small
fixes. Rot beyond the touched code becomes a new Work Item.

## Ledger

`.agents/ledger.md` at the main checkout's root is the session's memory. It
outlives `/clear`, compaction, a handoff, a restart, and resuming on another
device. The `git/ignore` manifest keeps it, `.agents/handoff.md`,
`.agents/briefs/`, and `.agents/reports/` out of git.

The `subagent` CLI is the only writer of the Ledger: every change goes through
`subagent ledger ...`, never your file-edit tools, which race the CLI's writes
and fail with "File has been modified since read". It owns the Work Item table
rows:

- `subagent launch` creates or updates the item's row to `running` with the
  Subagent name, window (and axis for Review), Stage, and worktree.
- `subagent wait` sets the row's Status to `reported`, `stalled`, or `exited`
  (pointing at the report) when it returns.
- `subagent close` removes the closed window from the Subagent cell, setting it
  to `-` once no Subagent remains open for that item.
- `subagent ledger ITEM STATUS [NOTE]` records transitions only the Manager
  decides: `accepted`, `sent back`, `merged`, `question`, `blocked on user`,
  `done` (capped at 200 characters; put detail in the report and point to it).

The other sections follow the structure in `LEDGER_EXAMPLE.md` and change only
through the CLI:

- **`Goal:`**: `subagent ledger --goal TEXT` when starting a new goal.
- **`## Decisions`**: `subagent ledger --add decisions TEXT`, one line each,
  with the answer and its date. Tie a Decision about one Work Item to it with
  `--item ITEM`: the bullet archives with that item's row. Untagged ones are
  session-wide. Check this section before asking the user anything.
- **`## Open questions to user`**: `subagent ledger --add questions TEXT`
  before asking the user. Once answered, `--remove questions TEXT` and add the
  answer to decisions.
- **`## Operations`**: `--add operations TEXT`, dated. On resume and after
  each merge, `--remove operations TEXT` every line that no longer holds: a
  closed Subagent, a stopped process, a merged branch.

`--remove SECTION TEXT` drops the bullets containing TEXT.

Rows with a terminal status (`accepted`, `merged`, `done`) and no open
Subagent move automatically to `.agents/ledger-archive.md` beside the Ledger,
so the Ledger holds only live rows. Read the archive only when you need a
finished item's record. A late `wait` never overwrites a terminal status.

Update the Ledger at every change: `launch`, `wait`, and `close` handle row
bookkeeping automatically; call `subagent ledger` for Manager decisions
(Question, acceptance, sent back, merged) and for the sections above.

Handing the session to another Manager goes through the `handoff` skill. Save
its document as `.agents/handoff.md` beside the Ledger, not in `$TMPDIR`: a
restart empties the temporary directory. That document and the Ledger are the
whole handover.

## Sizing a Work Item

A Subagent that compacts has lost part of its brief. Size every Stage to
finish in one context window: one module, or three to five related fixes, with
a brief under about 60 lines. Split anything larger into Work Items, each with
its own Ledger row, before you launch. Work Items that share a worktree run in
series.

## Briefs

A Subagent starts cold: its brief is everything it knows. Write each brief to
`.agents/briefs/ITEM-STAGE.md` at the main checkout's root with your
file-write tool (`write` / `write_file`, not a shell heredoc), then launch.
Never write it under `/tmp` or `$TMPDIR`: a restart empties them, and the
Ledger's pointers then lead nowhere.

```bash
subagent launch --stage S [--axis A] --item I --cwd WORKTREE \
  [--harness H] [--model M] [--effort E] < BRIEF_FILE
```

It prints the name, window, block, and report path, and updates the item's
Ledger row automatically. The brief carries:

- the Ledger's `Goal:` line first, then the Work Item and what you already know:
  symptom, repro, `file:line`, earlier reports;
- where: worktree path, branch, diff base, and what to leave alone. The
  Subagent commits its work on that branch;
- the two or three files it needs, and what it must not read. "Read the whole
  module" spends its context before it edits. Cite a spec by line range
  (`SPEC:120-164`) from a heading map you build once per spec with
  `grep -n '^#' SPEC` and reuse for every brief;
- the cheapest fix that meets the acceptance criteria, naming any existing
  tool or script that covers part of it. New machinery needs a Question first;
- a checkable done criterion: fast automated gates only (scoped tests,
  typecheck, lint). Leave end-to-end surface drives (`verify-*`, live
  server/browser checks) to Review; for fix briefs, require a regression test
  per must-fix finding rather than rerunning full adversarial repros, and tell
  Build to move any browser or scripted repro spec into the repo's e2e suite,
  as in Review;
- the decisions it brings back as a Question instead of making.

Name sketch and screenshot paths in the brief for the Subagent to read, with
what each shows as text. Load an image yourself only when you must judge it,
and then once.

Leave out what `subagent launch` already tells every Subagent: tool use, free
ports, processes and secrets it must not touch, and the non-interactive git
environment (`GIT_EDITOR=true` and the rest). A rule copied into each brief by
hand drifts between copies; one the repo enforces needs no brief line at all.

Never put the new report path in the brief; launch adds it. Point Write briefs
for human-facing docs, such as READMEs and PR bodies, at the `technical-writing`
skill. Stages hand over through files: point the next brief at earlier reports
using **absolute paths** (worktrees have no `.agents/reports/` directory), the
diff base, and the worktree.

## Parallel Work Items

Work Items on disjoint code run in parallel, one worktree each. Work Items that
overlap run in series in one worktree. Before launching parallel Builds whose
items may touch the same files, check each pair of branches with
`git merge-tree --write-tree BRANCH_A BRANCH_B` (exit status 1 means a
conflict), or predict overlap from the files the briefs name when a branch has
no commits yet. Run overlapping items in series. At most one Subagent edits a worktree at
a time; read-only Stages (Research, Review, Retro) may share one. Run at most
two concurrent builds per provider, or stagger launches, to avoid rate limits.
A cap on open Subagents across Managers is `subagent cap`, enforced at launch
(see `subagents`); never keep that count by hand or by chat.
Create each worktree before you launch into it, and pass its path as `--cwd`.

Merge a branch into main yourself once its Work Item's Review loop is clean.
When a merged Work Item is one part of a split parent issue that stays open,
post a one-line comment on the parent issue stating what landed so parallel or
triage sessions see live state.

## Review

Run Review after Build, and after Refine when Refine ran. Never after Write or
Retro. Each round gets fresh Subagents, one per axis:

1. Take the fixed point, spec source, and standards sources from steps 1 to 3
   of the `review` skill. Do this yourself.
2. Launch one Subagent per axis, in parallel, with the Work Item as `--item`
   (`batch`, not `batch-review`):
   - `--axis spec` always;
   - `--axis break` in parallel with `--axis spec` when the diff changes
     runtime behaviour, not docs, config, or renames;
   - `--axis quality` in parallel with `--axis spec` when the change spans
     several modules or reshapes one. One critic covers the `review` skill's
     Standards and Debt briefs under separate headings; keep it apart from
     `--axis spec` so a spec pass cannot mask a code-shape failure.
   Each brief carries the diff command, the commit list, and the spec or
   standards sources.
3. Once per session, find the verify skill. Look in the worktree first, at
   `.claude/skills/verify-*/SKILL.md` and `.agents/skills/verify-*/SKILL.md`.
   Fall back to the main checkout's untracked copy with
   `ls "$(git rev-parse --path-format=absolute --git-common-dir)/../.agents/skills/verify-"*/SKILL.md`.
   Name the skill in every Review brief: by worktree-relative path when it is
   tracked, by absolute path when it is untracked, because worktrees have no
   untracked files. Before the first Review that drives the app, run the
   skill's selftest when it has one (for forge-view, `fvv selftest`). A FAIL
   becomes a Work Item that runs `maintain-verification-skill`, and no Review
   drives the app until it is merged. Review drives the app from the Work Item's worktree, its `--cwd`, so it runs
   the branch's code and its own sandbox or store, never main's or another
   front end's. When none exists, the brief says "no verify skill: skip the
   surface drive"; never create one or block on it. When several exist, pick
   the one for the surface the diff changes, or ask the user.
4. Rerun the command behind each `--axis break` finding before accepting it,
   and drop any finding you cannot reproduce. Present the reports side by side.

Group accepted findings by file or theme, at most five per group. Every fix
group goes to **Build** (Spec and quality alike), must-fix groups
first, in a fresh Subagent whose brief points at the review report, the diff
base, and the worktree. Every fix-round brief starts with "merge main into the
branch first", so the fix lands on current main and no Build runs only to
merge. When Review proved a must-fix with a browser or
scripted repro spec, tell Build to move it into the repo's committed e2e suite
next to the code fix so the gate or e2e run checks it. Pre-existing bugs that
already behaved the same on `main` (not regressions of this diff) become a
separate follow-up Work Item instead of blocking the merge.

Run **one** verification Review whenever a fix round addressed must-fix
findings, scoped strictly to whether the fix diff resolved the original
findings without regressing them (do not skip it on multi-file fixes, and never
launch `r3`/`r4` Review rounds). When the fix moved a spec into the repo's e2e
suite, tell verification Review to run that suite. When the round's diff,
merge included, only changes import blocks or appends tests, the verification
Review checks `git diff --stat` and the gate instead of driving the app. If that verification Review
still returns findings:

- **Non-blocking findings:** create one follow-up issue listing them and merge.
- **Merge-blocking findings:** run at most one targeted final Build round and
  verify each reported repro yourself before merging; if any repro still fails,
  create one follow-up issue and mark the Work Item `blocked on user`.

Ask the user, and mark the Work Item `blocked on user`, whenever a finding
needs their decision, blocks merge after verification, or disputes the spec
itself.

## Accepting returned work

- A Question, or a message proposing an approach, is a decision. Answer it
  (`recado reply`, see `subagents`), or ask the user and record their answer
  under Decisions. Reversible implementation choices belong in the report's
  "Choices made" section for review, not as Questions.
- On TASK COMPLETE, `head -n 12 REPORT` is the whole read. Every Stage report
  opens with a summary block of at most 10 lines: `Verdict`, what changed,
  must-fix count, decisions needed, and environment problems count. Open a
  later section only when the summary block names it, and read that section by
  line range. Take the
  change's shape from `git diff --stat BASE..BRANCH` and
  `git log --oneline BASE..BRANCH`; the line-level diff is Review's read. Rerun
  the automated gate commands (tests, typecheck, lint) the Build report names,
  then hand off to Review for surface verification. Run anything over a minute
  in its own background call, then end your turn.
- Check for processes a Stage left running by exact name, `pgrep -x NAME`; a
  bare `pgrep NAME` also matches every process whose name contains it.
- Turn each line in a report's "Pre-existing" section into a follow-up Work
  Item or issue instead of launching a fix round. A drive that failed because
  the verification skill is stale becomes a Work Item that runs
  `maintain-verification-skill`.
- When the summary block counts environment problems, read that section and
  carry each line into After friction. An environment problem never blocks
  acceptance: it is evidence about the setup, not about the diff.
- Before acceptance, a failed spot-check or a missing piece goes as a follow-up
  to the same Subagent (`recado send NAME`, see `subagents`). It answers with a
  fresh TASK COMPLETE, read again as above.
- A report that mentions compaction, or that dropped part of the brief, means
  the Work Item was too big. Split what is left across fresh Subagents instead
  of a follow-up.
- Fresh Subagents are for each Stage and for each fix round born from Review
  findings (see Review), never for a follow-up on an unaccepted report.
- On acceptance, once the evidence checks out: run
  `subagent ledger ITEM accepted` and `subagent close WINDOW` (which clears the
  Subagent cell to `-`), then launch the next Stage (or run
  `subagent ledger ITEM merged` after merging).

## After friction

When a Work Item hit friction (a workaround, a retry, a blocked step, a
sent-back report, or a line under a report's "Environment problems"), ask once
you have reported its result: what would have made it easier? Environment
problems are the Subagents' own record of what failed, with the command and
its output: group the same failure across reports, and use them as the
evidence for the fix you offer. If the answer is a change to the environment
the Subagents work in, offer it to the user, and run it as its own Work Item
once they accept. The changes that pay off most:

- **Constrained interfaces**: narrow APIs, lint rules that force correctness,
  coding standards a Review can enforce.
- **Data sources**: logs from running processes, a test database, a browser
  for clicking around and taking screenshots.
- **Causes, not workarounds**: when a Subagent had to work around a broken
  convention, offer to fix the convention before the next feature.

Run a Retro Stage on about one in five finished Work Items, picking those that
hit friction first, and point its brief at the reports' environment problems.
Decide yourself which of its candidates are worth pursuing, and offer those to
the user as above.

## Waiting on outside state

A CI run, a deploy, or a sandbox render is waited on like a Subagent. Start one
background command that exits when the state arrives (`gh run watch
--exit-status`, or an `until` loop with its own timeout), then end your turn.
Its completion notification resumes you. Where the harness has a Monitor tool,
use it for a state that changes more than once.

## Report

Follow the `ketchup` skill to write status updates and the final report
decision-first:

1. Open with one sentence naming what waits on the user, or "nothing".
2. List one line per Work Item with what changed and its `Verdict`.
3. List every call waiting on the user with your pick, the evidence, and the
   risk.
4. List branches not yet merged into main and what each waits on, or "none"
   when all are merged, plus skipped Stages and why, and any uncommitted work.
5. When Review skipped the surface drive for want of a verification skill, end
   with one line suggesting `/create-verification-skill`.

Point at the Ledger for the full record.
