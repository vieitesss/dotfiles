
[ -f "$HOME/.cargo/env" ] && . "$HOME/.cargo/env"

# Non-interactive shells (e.g. `ssh host tmux new-session`) read only this file,
# so anything a tmux server started that way needs must be on PATH here.
[ -d "$HOME/.fzf/bin" ] && export PATH="$PATH:$HOME/.fzf/bin"
# Where `go install` puts binaries.
[ -d "$HOME/go/bin" ] && export PATH="$HOME/go/bin:$PATH"
[ -d "$HOME/.local/bin" ] && export PATH="$HOME/.local/bin:$PATH"
# mise shims run the tool version the current project pins; interactive shells use `mise activate`.
[ -d "$HOME/.local/share/mise/shims" ] && export PATH="$HOME/.local/share/mise/shims:$PATH"

# SSH commands get no locale, and tmux without UTF-8 mangles tabs in its -F
# output (nexo's remote listing parses it).
[ -z "$LANG$LC_ALL" ] && export LANG=en_US.UTF-8
