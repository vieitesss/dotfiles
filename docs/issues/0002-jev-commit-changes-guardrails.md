# Issue 0002: Jev guardrails in commit-changes

**Skill:** `~/.agents/skills/mine/commit-changes/SKILL.md`
**Pattern:** select-instead-of-generate + verification. Jev never writes commit messages; it groups, classifies, and verifies.

## Problem

Splitting changes into atomic groups by intent and picking a Conventional Commit type are repeated semantic judgments the big LLM does ad hoc. There is no check that the final one-line message actually matches the staged diff.

## Proposed Jev judgments

| ID | Type | Question | State |
|---|---|---|---|
| `commit_type` | Choice | feat / fix / docs / refactor / test / chore — which type is this diff? | diff per candidate group |
| `same_intent` | Noul (pairwise) | Do these two hunks serve the same logical change? | pair of hunks |
| `message_matches` | Noul | Does this one-line message accurately describe this diff? | message + staged diff |
| `has_secrets` | Noul | Does this diff contain a likely secret or sensitive value? | diff (reinforces the skip-secrets rule) |

`message_matches` is the highest-value one: a cheap pre-commit guardrail run on every group, flagging mismatches for regeneration.

## Integration shape

The skill's workflow step 2–3 gains a verification pass: after staging each group and drafting the message, run `message_matches`; below threshold → revise the message. `same_intent` assists the grouping step when the file set is large.

## Open questions

- Hunk granularity: pair hunks, files, or file-level groups as the `same_intent` unit?
- Threshold for `message_matches` — a false positive forces a regeneration loop; needs calibration.
- Is `has_secrets` better left to deterministic scanners (gitleaks-style)?

## Status: built (2026-12-01)

`agents/skills/commit-changes/scripts/verify.mjs`, wired into SKILL.md. One parallel
request per staged group asks `message_matches`, `has_secrets`, and `commit_type`.
Verdicts: `secrets` (has_secrets >= 0.5) outranks `revise` (message_matches < 0.6, or
a prefix that disagrees with a Jev type at confidence >= 0.8) and `ok`. Exit 3/4
(no key, call failed) tells the agent to skip the check.

Not built: `same_intent` (grouping stays with the agent; pairwise cost grows
quadratically with file count). `has_secrets` reinforces, never replaces, the existing
guard.

Calibration so far (3 probes): a 0.96 / 0.01 split on a realistic diff, but a
one-line message on a 1-line diff scored 0.15-0.24 for a correct message, so very small
diffs over-flag (safe direction: a revision loop, not a missed mismatch). Watch the 0.6
gate on real commits before changing it.
