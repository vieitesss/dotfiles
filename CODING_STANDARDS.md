# Coding standards

Rules a reviewer can check in a diff.

## Waiting

- Wait on an event (process exit, pipe, lock, output line), never on a fixed sleep. Poll only when the other side can only be asked, through one shared helper that has a limit and stops on cancel.

## Tests

- Assert only the parts of another program's output that hold across its versions: names, paths and exit codes, not its wording.
