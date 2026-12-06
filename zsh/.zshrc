#!/usr/bin/env zsh

# Detailed Benchmarking (opt-in via ZSH_BENCHMARK=1)
if [[ -n "${ZSH_BENCHMARK:-}" ]]; then
    zmodload zsh/datetime
    _ZSH_START_TIME=$EPOCHREALTIME
    typeset -ga _ZSH_PHASE_LABELS=()
    typeset -ga _ZSH_PHASE_TIMES=()

    _profile_phase() {
        _ZSH_PHASE_LABELS+=("$1")
        _ZSH_PHASE_TIMES+=("$EPOCHREALTIME")
    }
else
    _profile_phase() { :; }
fi

exists_command () {
    command -v "$1" &>/dev/null
}

defer_run() {
    if (( $+functions[zsh-defer] )); then
        zsh-defer -t 0.1 "$@"
    else
        "$@"
    fi
}

_profile_phase "Early init"

typeset -g IS_DARWIN=0
typeset -g IS_ARM_MAC=0
[[ "$OSTYPE" == darwin* ]] && IS_DARWIN=1
[[ $IS_DARWIN -eq 1 && "$(uname -m)" == "arm64" ]] && IS_ARM_MAC=1

# Keep inherited PATH and dedupe entries while preserving order.
typeset -U path PATH

# Locale settings
export LANG=en_US.UTF-8
export LC_ALL=en_US.UTF-8
export LANGUAGE=en_US.UTF-8

export EDITOR="nvim"
DOTFILES="$HOME/dotfiles"
OBSIDIAN="$HOME/personal/obsidian"
HOSTNAME="${HOST:-${HOSTNAME:-unknown}}"

# Only compute DISPLAY when it is actually missing and mostly on Linux/X11 setups
if [[ -z "$DISPLAY" ]]; then
    if [[ $IS_DARWIN -eq 1 ]]; then
        DISPLAY=":0.0"
    elif exists_command "ip"; then
        DISPLAY="$(ip -4 addr show 2>/dev/null | awk '/inet 192\.168\./ {sub(/\/.*/, "", $2); print $2; exit}')":0.0
    else
        DISPLAY=":0.0"
    fi
fi

export BAT_THEME="OneHalfDark"

_profile_phase "Environment setup"

#########
# ZINIT #
#########

# zinit install
ZINIT_HOME="${XDG_DATA_HOME:-${HOME}/.local/share}/zinit/zinit.git"

if [ ! -d "$ZINIT_HOME" ]; then
  mkdir -p "$(dirname "$ZINIT_HOME")"
  git clone https://github.com/zdharma-continuum/zinit.git "$ZINIT_HOME"
fi

source "${ZINIT_HOME}/zinit.zsh"

_profile_phase "zinit core"

zinit ice lucid light-mode
zinit light romkatv/zsh-defer

_profile_phase "zsh-defer ready"

# zsh plugins
_profile_phase "Core plugins"

zinit ice compile'(pure|async).zsh' pick'async.zsh' src'pure.zsh'
zinit light sindresorhus/pure

_profile_phase "pure prompt"

# ZVM config — use ZLE engine so standard bindkey multi-key sequences work
# (NEX engine's prefix computation breaks on back-to-back escape sequences like \e\e)
zvm_config() {
  ZVM_READKEY_ENGINE=zle
  ZVM_KEYTIMEOUT=0.15
}

zinit light jeffreytse/zsh-vi-mode

_profile_phase "vi mode"

# Docker CLI completions - must be BEFORE compinit
if [[ -d "$HOME/.docker/completions" ]]; then
    fpath=($HOME/.docker/completions $fpath)
fi

zinit ice lucid light-mode blockf atpull'zinit creinstall -q .'
zinit light zsh-users/zsh-completions

autoload -Uz compinit
compinit -C -d "$HOME/.zcompdump"

_defer_fzf_tab_plugin() {
    zinit ice lucid light-mode
    zinit light Aloxaf/fzf-tab
}
defer_run _defer_fzf_tab_plugin

_defer_autosuggestions_plugin() {
    zinit ice lucid light-mode atload"_zsh_autosuggest_start"
    zinit light zsh-users/zsh-autosuggestions
}
defer_run _defer_autosuggestions_plugin

_defer_sudo_plugin() {
    zinit ice lucid
    zinit snippet OMZP::sudo
}
defer_run _defer_sudo_plugin

_defer_command_not_found_plugin() {
    zinit ice lucid
    zinit snippet OMZP::command-not-found
}
defer_run _defer_command_not_found_plugin

if [[ -s "$HOME/.bun/_bun" ]]; then
    defer_run source "$HOME/.bun/_bun"
fi

_profile_phase "completion stack ready"

# Override print to avoid pure precmd print calls during init
print() {
  [ 0 -eq $# -a "prompt_pure_precmd" = "${funcstack[-1]}" ] || builtin print "$@";
}

zstyle ':completion:*:directory-stack' list-colors '=(#b) #([0-9]#)*( *)==95=38;5;12'
zstyle ':completion:*' matcher-list 'm:{a-z}={A-Za-z}'
zstyle ':completion:*' list-colors "${(s.:.)LS_COLORS}"
zstyle ':completion:*' menu no
zstyle ':completion:*:descriptions' format '[%d]'
zstyle ':fzf-tab:complete:cd:*' fzf-preview 'eza -1 --color=always $realpath'
zstyle ':fzf-tab:complete:__zoxide_z:*' fzf-preview 'eza -1 --color=always $realpath'

_bind_fzf_history_widget() {
    (( $+widgets[fzf-history-widget] )) || return 0
    bindkey '^R' fzf-history-widget
    bindkey -M emacs '^R' fzf-history-widget
    bindkey -M viins '^R' fzf-history-widget
    bindkey -M vicmd '^R' fzf-history-widget
}

# to rewrite keybindings
zvm_after_init () {
  # Edit line in vim with ctrl-e
  autoload -Uz edit-command-line
  zle -N edit-command-line

  bindkey "^x^e" edit-command-line
  bindkey -M viins "^u" end-of-line
  _bind_fzf_history_widget

}

# Load fzf shell integration once keybindings, completion, and widgets are ready.
_load_fzf_shell_integration() {
    (( ${+_FZF_SHELL_INTEGRATION_LOADED} )) && return 0

    if (( $+commands[fzf] )) && fzf --zsh >/dev/null 2>&1; then
        source <(fzf --zsh)
    elif [[ -f "$HOME/.fzf.zsh" ]]; then
        source "$HOME/.fzf.zsh"
    else
        return 0
    fi

    typeset -g _FZF_SHELL_INTEGRATION_LOADED=1
    _bind_fzf_history_widget
}

bindkey -v

_profile_phase "Plugins loaded"

###########
# OPTIONS #
###########

HISTFILE="$HOME/.histfile"
HISTSIZE=1000
SAVEHIST=$HISTSIZE
HIISTDUP=erase
setopt append_history
setopt extended_glob
setopt share_history
setopt inc_append_history
unsetopt hist_ignore_space
setopt hist_ignore_all_dups
setopt hist_save_no_dups
setopt hist_ignore_dups
setopt hist_find_no_dups
setopt hist_verify
setopt hist_reduce_blanks
unsetopt beep extendedglob nomatch

_profile_phase "Shell options"

# Load functions early (needed by add-to-path, source_folder)
source "$HOME/.zsh_functions"

[ -f "$HOME/.profile" ] && source "$HOME/.profile"

add-to-path "MY_SCRIPTS" "$HOME/.local/bin"
add-to-path "DOTFILES_SCRIPTS" "$DOTFILES/scripts"

# macOS-specific: LaTeX
if [[ $IS_DARWIN -eq 1 ]] && [[ -d "/Library/TeX/texbin" ]]; then
    add-to-path "LTX_HOME" "/Library/TeX" "/texbin"
fi

# Optional: Obsidian scripts
if [[ -d "$OBSIDIAN/terminal/scripts" ]]; then
    add-to-path "OBSIDIAN_SCRIPTS" "$OBSIDIAN/terminal/scripts"
fi

if [[ -d "$HOME/.openclaw" ]]; then
    add-to-path "OPENCLAW_HOME" "$HOME/.openclaw" "/bin"
fi

if [[ ! -f "$HOME/.local/bin/fd" ]] && (( $+commands[fdfind] )); then
    ln -s "${commands[fdfind]}" "$HOME/.local/bin/fd" 2>/dev/null || true
fi

if [[ ! -f "$HOME/.local/bin/bat" ]] && (( $+commands[batcat] )); then
    ln -s "${commands[batcat]}" "$HOME/.local/bin/bat" 2>/dev/null || true
fi

# Platform-specific homebrew paths
if [[ $IS_DARWIN -eq 1 ]]; then
    if [[ $IS_ARM_MAC -eq 1 ]]; then
        add-to-path "LOCAL_BIN" "$HOME/.local/bin"
        add-to-path "HOMEBREW" "/opt/homebrew" "/bin"
    else
        add-to-path "HOMEBREW" "/usr/local/Homebrew" "/bin"
    fi
else
    # Linux: add local bin if exists
    if [[ -d "$HOME/.local/bin" ]]; then
        add-to-path "LOCAL_BIN" "$HOME/.local/bin"
    fi
fi

# Zerobrew: expose linked packages and versioned/keg-only formulae (e.g. zig@0.15)
if [[ -z "${ZEROBREW_ROOT:-}" ]]; then
    if [[ -d "/opt/zerobrew" || $IS_DARWIN -eq 1 ]]; then
        export ZEROBREW_ROOT="/opt/zerobrew"
    else
        export ZEROBREW_ROOT="${XDG_DATA_HOME:-$HOME/.local/share}/zerobrew"
    fi
fi

if [[ -z "${ZEROBREW_PREFIX:-}" ]]; then
    if [[ $IS_DARWIN -eq 1 ]]; then
        export ZEROBREW_PREFIX="$ZEROBREW_ROOT"
    else
        export ZEROBREW_PREFIX="$ZEROBREW_ROOT/prefix"
    fi
fi

if [[ -d "$ZEROBREW_PREFIX" ]]; then
    path=("$ZEROBREW_PREFIX/bin" "$ZEROBREW_PREFIX"/opt/*/bin(N-/) $path)
fi

# go path depending on machine
if [[ $IS_DARWIN -eq 1 ]]; then
    add-to-path "GOPATH" "$HOME/go/bin"
else
    add-to-path "GOPATH" "/usr/local/go/bin"
    path=("$GOPATH/bin" $path)
fi

# Ladybird ships its `ladybird` CLI inside the app bundle.
[[ $IS_DARWIN -eq 1 && -d /Applications/Ladybird.app/Contents/MacOS ]] &&
    path+=(/Applications/Ladybird.app/Contents/MacOS)

# Dagger completion (cross-platform) - defer regeneration work
if exists_command "dagger"; then
    if [[ $IS_DARWIN -eq 1 ]]; then
        DAGGER_COMP_FILE="/opt/homebrew/share/zsh/site-functions/_dagger"
        [[ ! -f "$DAGGER_COMP_FILE" ]] && DAGGER_COMP_FILE="/usr/local/share/zsh/site-functions/_dagger"
    else
        mkdir -p "$HOME/.local/share/zsh/site-functions"
        DAGGER_COMP_FILE="$HOME/.local/share/zsh/site-functions/_dagger"
        fpath=($HOME/.local/share/zsh/site-functions $fpath)
    fi

    _refresh_dagger_completion() {
        local dagger_bin="${commands[dagger]}"
        [[ -z "$dagger_bin" || -z "$DAGGER_COMP_FILE" ]] && return
        if [[ ! -f "$DAGGER_COMP_FILE" ]] || [[ "$dagger_bin" -nt "$DAGGER_COMP_FILE" ]]; then
            dagger completion zsh --quiet > "$DAGGER_COMP_FILE" 2>/dev/null
        fi
    }

    defer_run _refresh_dagger_completion
fi

export PATH

_profile_phase "Path setup"

source_folder "$HOME/.aliases"

_defer_obsidian_terminal() {
    [[ -d "$OBSIDIAN/terminal" ]] && source_folder "$OBSIDIAN/terminal"
}
defer_run _defer_obsidian_terminal

# PURE prompt settings - optimized for speed
export PURE_CMD_MAX_EXEC_TIME=2
export PURE_PROMPT_SYMBOL=""
export PURE_PROMPT_VICMD_SYMBOL=""
export PURE_GIT_UNTRACKED_DIRTY=0
export PURE_PROMPT_EOL_MARK=""
zstyle :prompt:pure:git:fetch only_upstream yes
zstyle :prompt:pure:prompt:success color green
zstyle :prompt:pure:git:dirty color yellow
zstyle :prompt:pure:git:show-status false

# fzf settings
export FZF_DEFAULT_OPTS='--preview "bat --theme="Nord" --style=numbers --color=always --line-range :500 {}"'
export FZF_DEFAULT_COMMAND='fd --hidden --exclude .git'
export FZF_CTRL_T_COMMAND='fd --hidden'
export FZF_ALT_C_COMMAND='fd --hidden'

_load_fzf_shell_integration

# pad CLI completion (lazy-load)
_load_pad_completion() {
    (( ${+_PAD_COMPLETION_LOADED} )) && return 0
    if (( $+commands[pad] )); then
        source <(pad completion zsh)
        typeset -g _PAD_COMPLETION_LOADED=1
    fi
}
defer_run _load_pad_completion

# zoxide lazy-load (use 'c' instead of 'z' to avoid conflict with zinit)
_zoxide_init() {
    unset -f c zz zzi
    eval "$(zoxide init zsh --cmd c)"
}
c() { _zoxide_init && c "$@"; }
zz() { _zoxide_init && zz "$@"; }
zzi() { _zoxide_init && zzi "$@"; }

# luarocks lazy-load
_luarocks_init() {
    unset -f luarocks
    eval "$(luarocks path)"
}
luarocks() { _luarocks_init && luarocks "$@"; }

export KUBECONFIG="$HOME/.kube/config"

export LUA_PATH="$LUA_PATH;/usr/local/lib/lua/5.4/?.so"

# NVM lazy loading for faster startup
export NVM_DIR="$HOME/.nvm"
if [ -s "$NVM_DIR/nvm.sh" ]; then
    # Add a real Node binary to PATH without loading nvm. This lets scripts with
    # shebangs like `#!/usr/bin/env node` work before the lazy wrapper runs.
    _nvm_lazy_version="$(cat "$NVM_DIR/alias/default" 2>/dev/null)"
    if [[ -n "$_nvm_lazy_version" && ! -d "$NVM_DIR/versions/node/$_nvm_lazy_version" ]]; then
        _nvm_lazy_version=""
    fi
    if [[ -z "$_nvm_lazy_version" ]]; then
        _nvm_lazy_version="$(command ls -1dt "$NVM_DIR"/versions/node/v* 2>/dev/null | head -n 1)"
        _nvm_lazy_version="${_nvm_lazy_version:t}"
    fi
    if [[ -n "$_nvm_lazy_version" ]]; then
        export PATH="$NVM_DIR/versions/node/$_nvm_lazy_version/bin:$PATH"
    fi
    unset _nvm_lazy_version

    # Lazy load nvm itself; node/npm/npx resolve through PATH above.
    nvm() {
        unset -f nvm
        \. "$NVM_DIR/nvm.sh"
        [ -r "$NVM_DIR/bash_completion" ] && \. "$NVM_DIR/bash_completion"
        nvm "$@"
    }
fi

# Ruby version manager (macOS with Homebrew) - lazy loaded
if [[ -f "/opt/homebrew/opt/chruby/share/chruby/chruby.sh" ]]; then
    # Add ruby to PATH without loading chruby (faster)
    if [[ -d "/opt/homebrew/opt/ruby/bin" ]]; then
        export PATH="/opt/homebrew/opt/ruby/bin:$PATH"
    fi

    # Helper function to load chruby once
    _load_chruby() {
        unset -f chruby ruby gem bundle _load_chruby
        source /opt/homebrew/opt/chruby/share/chruby/chruby.sh
        source /opt/homebrew/opt/chruby/share/chruby/auto.sh
    }

    # Lazy load wrappers
    chruby() { _load_chruby && chruby "$@"; }
    ruby() { _load_chruby && ruby "$@"; }
    gem() { _load_chruby && gem "$@"; }
    bundle() { _load_chruby && bundle "$@"; }
fi

# opencode (if installed)
[ -d "$HOME/.opencode/bin" ] && export PATH=$HOME/.opencode/bin:$PATH

# npm
export PATH="$HOME/.npm-global/bin:$PATH"

# bun
export BUN_INSTALL="$HOME/.bun"
export PATH="$BUN_INSTALL/bin:$PATH"

# Pi
export PATH="$HOME/.local/share/pi-node/node-v22.22.3-linux-arm64/bin:$PATH"

# Local bin
export PATH="/usr/local/bin:$PATH"

_profile_phase "Lazy loaders configured"

# Benchmarking - report startup time
if [[ -n "${ZSH_BENCHMARK:-}" && -n "$_ZSH_START_TIME" ]]; then
    typeset -F duration_ms prev_time current_time phase_ms
    typeset -i i

    duration_ms=$(( ($EPOCHREALTIME - $_ZSH_START_TIME) * 1000 ))
    prev_time=$_ZSH_START_TIME

    print -P "%F{cyan}Zsh startup profile%f"
    for (( i = 1; i <= ${#_ZSH_PHASE_LABELS[@]}; i++ )); do
        current_time=${_ZSH_PHASE_TIMES[i]}
        phase_ms=$(( (current_time - prev_time) * 1000 ))
        print -P "%F{cyan}  -> ${_ZSH_PHASE_LABELS[i]}:%f %F{yellow}${phase_ms}ms%f"
        prev_time=$current_time
    done
    phase_ms=$(( ($EPOCHREALTIME - prev_time) * 1000 ))
    print -P "%F{cyan}  -> Finalization:%f %F{yellow}${phase_ms}ms%f"
    print -P "%F{cyan}Total shell startup:%f %F{green}${duration_ms}ms%f"

    unset _ZSH_START_TIME
    unset _ZSH_PHASE_LABELS
    unset _ZSH_PHASE_TIMES
fi

# pnpm
export PNPM_HOME="/Users/vieitesprefapp/Library/pnpm"
case ":$PATH:" in
  *":$PNPM_HOME/bin:"*) ;;
  *) export PATH="$PNPM_HOME/bin:$PATH" ;;
esac
# pnpm end

# >>> grok installer >>>
export PATH="$HOME/.grok/bin:$PATH"
fpath=(~/.grok/completions/zsh $fpath)
autoload -Uz compinit && compinit -C
# <<< grok installer <<<

# OpenClaw Completion
if [[ -f "$HOME/.openclaw/.openclaw/completions/openclaw.zsh" ]]; then
  source "$HOME/.openclaw/.openclaw/completions/openclaw.zsh"
fi

# Added by the Hunk installer (https://hunk.dev)
export PATH='/home/vieitesrpi/.hunk/bin':"$PATH"

# opencode
export PATH=/home/vieitesrpi/.opencode/bin:$PATH

# Android development (JDK 21, SDK command-line tools, adb, emulator)
if [[ -d /opt/homebrew/share/android-commandlinetools ]]; then
  export JAVA_HOME=/Library/Java/JavaVirtualMachines/temurin-21.jdk/Contents/Home
  export ANDROID_HOME=/opt/homebrew/share/android-commandlinetools
  export PATH="$PATH:$ANDROID_HOME/platform-tools:$ANDROID_HOME/emulator"
fi


# Added by Antigravity CLI installer
export PATH="/home/vieitesrpi/.local/bin:$PATH"
