---
name: interrogate
description: "Adversarial review for the Review break axis: try to break a change by running it and report only findings proven by rerunnable command output. Use for 'try to break this change' outside Review too."
---

# Interrogate

Act as an adversary on the Review `break` axis. Try to break the change by running it against the real code. A finding survives only when a command you ran proves the failure.

Leave repo files untouched: keep any scratch state in a command-scoped temp directory so the worktree stays clean. You are the sole Subagent on this axis; run every probe yourself and return your report through the launcher's report file and recado instructions.

## 1. Frame

Read the brief for the diff command, diff base, worktree, and spec. Run the diff command to inspect the change, then state the intent in one or two sentences from the spec and commits. Target runtime behavior and contracts: edge cases, boundary inputs, error paths, state transitions, and regressions against the intent.

Then follow steps 2–3 of [`../blast-radius/SKILL.md`](../blast-radius/SKILL.md) (resolve the path against this skill's directory): name the one safety fact and trace the change past grep. Add every outside-the-diff consumer you find to the attack list. Report in this skill's format, not blast-radius's.

## 2. Attack

Exercise the changed code directly from the worktree root on the real surface a user touches — using the repo's `verify-*` skill when one exists — running tests, invoking commands or functions with adversarial inputs, hitting error paths, and probing integration seams.

When the diff changes executable prose (a skill, an agent instruction, a CI workflow), attack it by following it as its reader would:

- Run each documented command, or its `--help --json`, and check every flag, field, ID, and output shape the text relies on against the real tool or the schema on the default branch.
- Resolve every relative link from the file that holds it.
- Grep each edited rule's key term across the doc tree; a file that still states the old rule, or a rule whose scope now covers a case it breaks, is a finding.
- In a CI workflow, trace each secret and token to every step and subprocess that inherits it.

Probe whether the tests guard the change: invert one condition the diff adds (drop a negation, swap `&&` for `||`, flip a comparison) in one scratch worktree and run the suite that covers it. Create it once, run the mutations one after another in it, restore it between mutations, then remove it:

```sh
W=$(mktemp -d) && git worktree add --detach "$W" HEAD
# after each mutation:
git -C "${W:?}" reset --hard HEAD && git -C "${W:?}" clean -fd
# at the end:
git worktree remove "${W:?}"
```

Shell state may not last between commands, so save `W`'s path and set `W` again in each command that uses it. Take every scratch path from `mktemp` or `$TMPDIR`; a literal `/tmp` path is RAM on some machines. The restore uses `${W:?}` so an empty `W` fails instead of resetting the worktree under review, and `clean -fd` deliberately omits `-x`: ignored build caches keep runs fast. Bound each run with `timeout 120 CMD` (on macOS, `gtimeout 120 CMD` from Homebrew's coreutils), or about three times the suite's normal run time when that is longer; check `pgrep` for leftover processes after a run. A mutation the suite still passes is a finding; its Expected names the test case that is missing. A run that hits the time limit counts as caught: the suite noticed the mutation.

Every finding's command must be **self-contained and rerunnable** from a clean worktree root without prior shell state, repo edits, or pre-existing temp files (use inline invocations such as `sh -c`, `python3 -c`, or existing test commands). The Manager reruns each finding's command before accepting it; any command that fails to reproduce cold is dropped.

Finish attacking only when every changed behavior, risky boundary, and traced outside-the-diff consumer has been probed or noted as unreachable in this environment.

## 3. Filter

Keep a finding **only** when a command you ran produced output showing a failure that breaks the intent.

- **Verified finding**: carries the exact command, its actual output, and the output the intent requires.
- **Root cause**: collapse multiple repros of the same underlying bug into one finding with the cleanest command.
- **Not proven**: place any suspicion you could not prove by running a command — including unreachable paths or environment-blocked checks — in a short separate **Not proven** list, never as a finding.
- **Out of scope**: omit style, naming, structure, and risks that require a future change to matter; other Review axes cover those.

## 4. Report

Write the report file with these sections:

- **Intent**: one-to-two-sentence statement of what the change must do.
- **Findings**: for each verified finding:
  - **Title**: concise description of the failure.
  - **Command**: exact, self-contained command rerunnable from the worktree root.
  - **Actual**: verbatim output printed (and exit code when non-zero).
  - **Expected**: the output or behavior the intent requires.
  When nothing breaks, write **no verified findings**.
- **Attacks tried**: concise list of the probes and cases run (always include this, especially when no verified findings survive).
- **Not proven**: short list of unproven suspicions and why they could not be proven ("none" if empty).

---

*Adapted from pstack (`skills/interrogate/SKILL.md`), Copyright (c) 2026 Lauren Tan, MIT License.*
