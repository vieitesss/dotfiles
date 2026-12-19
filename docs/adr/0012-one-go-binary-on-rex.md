# One Go binary runs Subagents in Rex windows

`subagent` is one Go program, using only the standard library, that places,
launches, lists, waits for, fetches and closes Subagents. Go gives it typed
state, JSON, signals and locks without any dependency. Rex is the only session
host, on every Host, and recado carries every message. `install.sh` builds the
binary on each machine, every time it installs `subagent`.

## Considered options

- **Publish prebuilt binaries.** Rejected: two machines do not justify a release
  process.
- **Support other terminals through extensions.** Rejected: each one needs its
  own rules for ids, trust and closing, and none is in use.

## Consequences

- Each machine needs Go. Without it, `install.sh` warns and installs the rest.
- Tests drive the built program through its commands, with stubs for Rex,
  recado, ssh and the Harnesses. No test calls Go internals.
- A stub can be kinder than the real tool, so a change to how `subagent` works
  with a remote Host also needs one run against a real Host.
