---
name: subagents
description: Launch one or more Subagents in their own Rex windows — either for a Manager Stage or ad-hoc on any supported harness, model, and thinking effort — exchange messages over recado, and close them.
---

Launch each Subagent in its own Rex window. Message it over recado until you
accept its report, then fetch and close it.

Use `subagent` and `recado` instead of any built-in subagent, swarm, or
messaging tool such as `agy`'s `invoke_subagent`, `swarm`, or `send_message`.
Use `rex` only to inspect a window (`rex capture -b BLOCK`) or to close a window
`recado subagent ls` marks `untracked` (`rex window close WINDOW`). Add `-S HOST`
before the subcommand when the window is on a remote Host.

`subagent` lives in `~/.local/bin`. If it is missing, run `./install.sh subagent`
in the dotfiles repository, which requires Go. There is no script to call
instead. Run `recado subagent --help` for commands and flags, and `recado subagent stages` for
each Stage's skills, profile, and fallback.

## Harnesses

| Harness    | `--model` format                                         |
| ---------- | -------------------------------------------------------- |
| `pi`       | `<provider>/<model>`                                     |
| `agy`      | `<model>`, for example `gemini-4-neon-high`              |
| `claude`   | alias such as `opus` or `sonnet`, or full id             |
| `opencode` | `<provider>/<model>`, or `<provider>/<model>#variant`; ignores `--effort`, set it with `#variant` |

`subagent`, `recado`, `gh`, and commands targeting sibling worktrees reach state
outside the workspace. On a sandboxed harness such as `agy`, run those commands
outside the sandbox directly rather than retrying after a sandbox denial.

## Launch

- Create the worktree before calling `recado subagent launch`, commit any files the
  Subagent needs, and pass the worktree path with `--cwd`. A remote Subagent
  runs in its own worktree on the Host, on a new branch named `NAME` starting
  from the last commit of `--cwd`.
- Pass `--file PATH` for each file outside the repo's commits that the brief
  cites, such as an earlier report. A remote Subagent can't open it otherwise.
- An ad-hoc launch without `--stage` uses the `builder` profile.
- Leave the Stage name out of `--item`. Use `batch`, not `batch-review`.
- Keep each returned `name`, `window`, and `block`. To run multiple Subagents in
  parallel, call `recado subagent launch` once per Subagent with a distinct `--item`.
- A launch that fails after opening its window leaves the window open. Close it
  with `recado subagent close WINDOW`, or `rex [-S HOST] window close WINDOW` when
  `recado subagent ls` marks it `untracked`, before you relaunch.

## Messages

Every message from a Subagent starts with its tag, either
`[subagent-<stage>-<pid> · <item> · <stage>[ <axis>]]` for Stage launches or
`[subagent-adhoc-<pid> · <item>]` for ad-hoc launches. Use the tag to match each
message to its Subagent and task.

- `TASK COMPLETE: <summary>`. The task is done. Read the report file for detail.
- `QUESTION: <question>`. The Subagent waits for your answer. Reply with
  `recado reply ID "ANSWER"`, using the ID from the question.

Send a follow-up with `recado send NAME "MESSAGE"` for a local Subagent, or
`recado send recado://HOST/NAME "MESSAGE"` for a remote Subagent. Run
`recado subagent ls` to see each Subagent's Host. Each follow-up earns a fresh
`TASK COMPLETE`.

## Waiting

After a launch or a message, end your turn. The Subagent's next message resumes
you and is the only signal to act on. Check `recado inbox` only on session
start, after compaction, or on a user-initiated turn. Never poll in a loop, and
never read another Subagent's session status.

Run `recado subagent wait WINDOW|NAME` as a background command to guard against a
Subagent writing its report and going idle without waking you. Its JSON `reason`
values ask for different actions:

- `inbox`, `idle`, or `exited`. The report file exists. Check `env_problems` in
  the JSON, then read the report and accept it or send a follow-up. No follow-up
  is possible after `exited`. After a follow-up, only a fresh `TASK COMPLETE`
  means done; on `idle` without one, inspect the window with
  `rex [-S HOST] capture -b BLOCK`.
- `harness-error`, only before the first report. The harness hit a quota, rate,
  provider, or network error, or Claude's folder-trust prompt. Read `"line"` in
  the JSON. For a folder-trust prompt, ask the user to approve it in the window
  and run `wait` again. Otherwise close the window and relaunch or report the
  block.
- `stalled`, only before the first report and only for a local Subagent. No
  worktree file changed in the stall window. Inspect the window with
  `rex capture -b BLOCK` before closing it, because a long read ends the same
  way.

When `wait` exits 1 without JSON, read its error. "exited without writing
report" means close and relaunch. "unreachable" means the Subagent may still be
working, so check the Host or window before relaunching. A Subagent waiting on a
user approval also sits in its window; tell the user to answer it there.

## Accept, fetch, and close

Finish a Subagent in this order: accept its report, have it commit any remaining
work, run `recado subagent fetch NAME` and merge branch `NAME` for a remote Subagent,
and then run `recado subagent close`.

`recado subagent fetch NAME` creates or fast-forwards local branch `NAME` and copies
the report to the local report path. It does not merge, so merge `NAME` into
your worktree before the next Stage. If the Subagent left its branch, its other
commits come back as local branch `NAME-head`.

On a remote Subagent, `recado subagent close` closes the remote Rex window and removes
the remote worktree and branch. It refuses removal when commits are not yet
fetched, files are uncommitted or untracked, or the branch moved. The window
still closes on refusal, and the error prints how to keep the work and how to
delete it. Read the listed files before you run a command that deletes them,
then run `recado subagent close` again.

## Open Subagents and placement

Run `recado subagent ls` to see open Subagents across every Manager and Host. Never
count `recado agents` output, because it lists agents from other projects too.

When no Host can take another Subagent, `recado subagent launch` prints the `wait`
reason from `recado subagent place`, exits non-zero, and opens no window. Treat that
refusal like a Subagent still running. End your turn and launch again once a
place frees. When none of the open Subagents is yours, nothing of yours will
wake you, so start one background command that exits when a place frees, then
end your turn:

```sh
until recado subagent place >/dev/null; do sleep 30; done
```
