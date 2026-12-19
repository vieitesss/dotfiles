---
name: subagents
description: Launch one or more Subagents in their own Rex windows — either for a Manager Stage or ad-hoc on any supported harness, model, and thinking effort — exchange messages over recado, and close them.
---

Launch each Subagent in its own Rex window. Message it over recado until you
accept its report, then fetch and close it.

Use only `subagent` and `recado`, even when your harness provides built-in
subagent, swarm, or messaging tools such as `agy`'s `invoke_subagent`, `swarm`,
or `send_message`.

`subagent` lives in `~/.local/bin`. If it is missing, run `./install.sh subagent`
in the dotfiles repository, which requires Go. There is no script to call
instead. Run `subagent --help` for commands and flags, and `subagent stages` for
each Stage's skills, profile, and fallback.

## Harnesses

| Harness    | `--model` format                                         |
| ---------- | -------------------------------------------------------- |
| `pi`       | `<provider>/<model>`                                     |
| `agy`      | `<model>`, for example `gemini-4-neon-high`              |
| `claude`   | alias such as `opus` or `sonnet`, or full id             |
| `opencode` | `<provider>/<model>`, or `<provider>/<model>#variant`    |

`subagent`, `recado`, `gh`, and commands targeting sibling worktrees reach state
outside the workspace. On a sandboxed harness such as `agy`, run those commands
outside the sandbox directly rather than retrying after a sandbox denial.

## Launch

- Create the worktree before calling `subagent launch` and pass its path with
  `--cwd`.
- Leave the Stage name out of `--item`. Use `batch`, not `batch-review`.
- To run multiple Subagents in parallel, call `subagent launch` once per
  Subagent with a distinct `--item`, and keep each returned `name` and `window`.
- A launch that fails after opening its window leaves the window open. Run
  `subagent close WINDOW` before you relaunch.

## Messages

Every message from a Subagent starts with its tag, either
`[subagent-<stage>-<pid> · <item> · <stage>[ <axis>]]` for Stage launches or
`[subagent-adhoc-<pid> · <item>]` for ad-hoc launches. Use the tag to match each
message to its Subagent and task.

- `TASK COMPLETE: <summary>`. The task is done. Read the report file for detail.
- `QUESTION: <question>`. The Subagent waits for your answer. Reply with
  `recado reply ID "ANSWER"`, using the ID from the question.

Send a follow-up with `recado send NAME "MESSAGE"`, using the `name` from
launch. Each follow-up earns a fresh `TASK COMPLETE`.

## Waiting

After a launch or a message, end your turn. The Subagent's next message resumes
you and is the only signal to act on. Check `recado inbox` only on session
start, after compaction, or on a user-initiated turn. Never poll in a loop, and
never read another Subagent's session status.

To guard against a Subagent writing its report and going idle without waking
you, run `subagent wait WINDOW|NAME` as a background command. Each `wait` reason
asks for a different action:

- Completion after the report is written. Read the report, then accept it or
  send a follow-up. Check `env_problems` in the JSON output to spot recurring
  friction before opening the report.
- `harness-error`. The harness hit a quota limit, rate limit, provider error,
  network error, or Claude's folder-trust prompt. Read `"line"` in the JSON
  output to see which happened. For a folder-trust prompt, tell the user to
  approve it in the Subagent's window. Otherwise close the window and relaunch
  or report the block.
- `stalled`. No worktree file changed within the stall window. Inspect the
  Subagent's window before closing it, because a long read with no edits ends
  the same way.

A Subagent can also stall on an approval that only the user can give. It waits
in its window, so tell the user to answer it there.

## Accept, fetch, and close

Finish a Subagent in this order: accept its report, run `subagent fetch NAME`
for a remote Subagent, and then run `subagent close`.

`subagent fetch NAME` pulls the Subagent's branch into the local main checkout,
brings back commits the Subagent made outside its branch, and copies the report
to the local report path.

On a remote Subagent, `subagent close` closes the remote Rex window and removes
the remote worktree and branch. It refuses removal in three cases and prints the
way out of each:

- commits not yet fetched, on the branch or outside it
- uncommitted or untracked files in the remote worktree
- a branch that moved

The remote window still closes on refusal. Resolve the printed condition, then
run `subagent close` again.

## Open Subagents and placement

Run `subagent ls` to see open Subagents across every Manager and Host. Never
count `recado agents` output, because it lists agents from other projects too.

When no Host can take another Subagent, `subagent launch` prints the `wait`
reason from `subagent place`, exits non-zero, and opens no window. Treat that
refusal like a Subagent still running. End your turn and launch again once a
place frees. When none of the open Subagents is yours, nothing of yours will
wake you, so start one background command that exits when a place frees, then
end your turn:

```sh
until subagent place >/dev/null; do sleep 30; done
```
