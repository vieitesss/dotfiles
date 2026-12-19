---
name: update-subagents
description: Swap the harness, model, or thinking effort behind a Subagent model role (builder, writer, critic).
disable-model-invocation: true
---

1. Check the new profile

You receive a message such as "use <model> [on <harness>] [instead of <model>]",
where bracketed parts are optional.

- Confirm the harness (`pi`, `agy`, `claude`, or `opencode`). For `pi` and
  `opencode`, `<model>` must be `<provider>/<actual_model>`. Ask the user if
  either part is missing.
- Ask the user for the thinking effort (`off`, `minimal`, `low`, `medium`,
  `high`, `xhigh`, or `max`) when the message omits it.

2. Show current profiles

Run `subagent stages` to show each Stage's current harness, model, effort,
fallback, and skills. The user picks which role (`builder`, `writer`, or
`critic`) to replace with the new harness, model, and effort.

3. Update the catalog and rebuild

Edit the `profiles` map in `subagent/internal/catalog/catalog.go`, replacing
that role's `Harness`, `Model`, and `Effort` fields. Stages pin roles rather
than model ids, so `profiles` is the only place to change.

Run `go test ./...` in `subagent/` and confirm every test passes.

Editing the Go source does not update the installed binary. Run
`./install.sh subagent` in the dotfiles repository on each machine to rebuild
and install `subagent`.
