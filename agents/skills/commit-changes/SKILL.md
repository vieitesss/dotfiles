---
name: commit-changes
description: Create conventional, one-line commits from current git changes, splitting work into the smallest sensible atomic commits. Use when the user asks to commit changes.
---

# Commit changes

- Conventional Commits: `feat:`, `fix:`, `docs:`, `refactor:`, `test:`, `chore:`
  — scope optional.
- One logical change per commit. Split independent fixes, features, docs, tests,
  and refactors; combine only when tightly coupled. You own grouping from the
  diffs.
- A human reviews each commit alone. Keep each one readable in one sitting:
  aim under about 200 changed lines of hand-written code. Snapshots,
  fixtures, and lockfiles do not count. Split larger work into steps that
  each build and pass the repo's checks.
- A behaviour-preserving refactor goes in its own commit, before the change
  that needs it. A move or rename goes in its own commit, with no edits
  inside the moved code. A test goes in the commit of the code it proves.
- A mechanical change across many files (a rename, a codemod) may be larger
  if it is the only thing in the commit and the message names it.
- When the repo's AGENTS.md or CLAUDE.md sets commit rules, follow those.
- One-line messages only (no body).
- Do not add yourself as co-author.
- Leave secrets and sensitive files unstaged (`.env`, keys, credentials). The
  guard's local pattern screen is a backstop, not exhaustive detection.
- Before each commit, stage the group, draft the message, then run the Jev
  guardrail: `node ~/.agents/skills/commit-changes/scripts/verify.mjs "<message>"`
  (first run: `npm install` in `scripts/`). Exit 0 commits. Exit 1 means
  `revise` (fix the message or regroup) or `secrets` (unstage the file, never
  commit). Exit 2 is a usage or git error. Exit 3 or 4 means Jev is
  unavailable: skip the check and say so.
