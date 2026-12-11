# Review merges Standards and Debt into one quality axis

Review has three axes: `spec`, `quality`, and `break`. One `quality` critic
applies both the Standards brief and the Debt brief from the `review` skill. It
reports their findings under separate `## Standards` and `## Debt` headings and
never merges or reranks findings across them. Spec and Break keep their own
Subagents.

Before this change, a change that spanned several modules or reshaped one got
four Opus critics. Standards and Debt read the same diff and the same files,
and both judge code shape: Standards checks documented rules and Fowler smells,
and Debt hunts cruft. Two cold sessions loaded that context twice. Anthropic's
[Unhobbling agent harnesses](https://claude.dev/blog/unhobbling-agent-harnesses/)
(2026-12-08) reports that a single agent that uses skills often beats a
predefined team of specialists. In its benchmark, requiring a specialist
instead of offering one raised cost by about 55%.

The `review` skill keeps each axis in its own context so that one axis cannot
mask another. Its examples set a Spec failure against a Standards pass. The
split that matters for masking is between "did it build the right thing" and
"is the code well shaped", so Spec stays alone. Standards and Debt rarely mask
each other, and separate headings keep their findings apart.

## Considered options

- **Keep four axes.** Rejected: it pays for one more launch and one more full
  read of the diff on every reshaping change, and buys context isolation
  between two axes that judge the same thing.
- **One reviewer for Spec, Standards, and Debt.** Rejected: it would let a
  clean code-shape pass hide a spec miss, the failure the `review` skill's
  axis split exists to catch.
- **Keep the old axis names as aliases.** Rejected: an alias keeps two names
  for one route, and a brief that asks for `standards` would quietly get Debt
  too.

## Consequences

- `subagent launch --stage review` accepts `--axis spec|quality|break` and
  rejects `standards` and `debt`.
- Reports are named `ITEM-review-quality.md`.
- The `quality` critic's report is longer than either old report, and Sizing
  still applies: a diff too large for one window is split into Work Items, not
  back into axes.
- If quality reports start missing findings that the separate axes caught,
  that is the evidence to revisit this decision.
