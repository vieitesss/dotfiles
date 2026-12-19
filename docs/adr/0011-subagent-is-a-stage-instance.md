# A Subagent is one Stage of one Work Item

The Manager launches every Subagent with a Stage. The Stage table in `subagent`
fixes its skills and its Model profile: one Harness, model and effort per role.
Every Stage and every fix round runs in a fresh Subagent; follow-ups before the
Manager accepts a report go to the same one. Stages hand over through report
files and the worktree diff. A reviewer therefore starts without the builder's
context, which costs some reading and buys fresh eyes.

## Considered options

- **Pick skills or effort at each launch.** Rejected: it loads unrelated skills,
  hides which Stage a Subagent is in, and adds a second source of truth beside
  the Stage table.

## Consequences

- A Stage must fit in one context window, so the Manager splits larger Work Items
  before launch.
- Outside the Manager, `--stage` can be left out: the Subagent then gets no Stage
  skills.
