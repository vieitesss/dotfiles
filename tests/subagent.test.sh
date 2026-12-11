#!/usr/bin/env bash
# Fixture tests for agents/skills/subagents/scripts/subagent.
#
# Usage: ./tests/subagent.test.sh
#
# Every case runs the launcher in a throwaway git repo with a throwaway HOME,
# and stubs rex, recado, pi, agy, claude and opencode on PATH: no window opens
# and no Subagent starts.

set -eu

repo_root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd -P)
subagent_src="$repo_root/agents/skills/subagents/scripts/subagent"

# macOS's /bin/bash is 3.2, the oldest shell the launcher must run on.
if [ -x /bin/bash ]; then
    subagent_bash=/bin/bash
else
    subagent_bash=bash
fi

failures=0
checks=0

# --- helpers ----------------------------------------------------------------

new_fixture() {
    fixture_tmp=$(CDPATH='' cd "$(mktemp -d "${TMPDIR:-/tmp}/subagent-test.XXXXXX")" && pwd -P)
    fixture_repo="$fixture_tmp/repo"
    fixture_home="$fixture_tmp/home"
    fixture_bin="$fixture_tmp/bin"
    fixture_log="$fixture_tmp/rex.log"
    fixture_prompt="$fixture_tmp/prompt.md"
    fixture_pi_log="$fixture_tmp/pi.log"
    fixture_agy_log="$fixture_tmp/agy.log"
    fixture_agy_env="$fixture_tmp/agy-env"
    fixture_claude_log="$fixture_tmp/claude.log"
    fixture_claude_env="$fixture_tmp/claude-env"
    fixture_opencode_log="$fixture_tmp/opencode.log"
    fixture_capture=
    fixture_agy_usage=
    fixture_agy_usage_fail=
    fixture_stderr="$fixture_tmp/stderr"
    fixture_state="$fixture_tmp/state"
    fixture_process=
    fixture_exited=
    fixture_alive_polls=
    fixture_close_fail=
    fixture_close_error=
    fixture_close_refusal=
    fixture_rex_block=block:test
    fixture_whoami=
    fixture_whoami_fail=
    fixture_inbox=
    fixture_agents=
    SG_CWD=
    SG_WAIT_POLL=

    mkdir -p "$fixture_repo" "$fixture_home" "$fixture_bin" "$fixture_tmp/tmp"

    git -C "$fixture_repo" init -q
    git -C "$fixture_repo" -c user.email=subagent@test -c user.name=subagent \
        commit -q --allow-empty -m fixture

    # Every skill the Stage table names, installed in the throwaway HOME.
    for skill in research why tdd coding principles writing-for-agents unslop \
        zero-tech-debt retro review interrogate; do
        mkdir -p "$fixture_home/.agents/skills/$skill"
        printf -- '---\nname: %s\n---\n' "$skill" > "$fixture_home/.agents/skills/$skill/SKILL.md"
    done

    # rex stub: records arguments independently of their order, executes the
    # window's child command, hands back ids, and reports the block's process.
    cat > "$fixture_bin/rex" <<'STUB'
#!/usr/bin/env bash
set -eu
printf '%s\n' "$@" >> "$REX_STUB_LOG"
[ "${1:-}" != --autostart=false ] || shift
case "$1 ${2:-}" in
    'whoami --json')
        if [ "${REX_STUB_WHOAMI_FAIL:-}" = 1 ]; then
            printf 'Error: rex daemon unreachable\n' >&2
            exit 1
        fi
        if [ -n "${REX_STUB_WHOAMI:-}" ]; then
            printf '%s\n' "$REX_STUB_WHOAMI"
        else
            printf '{"session_id":"session:test","block_id":"block:test"}\n'
        fi
        ;;
    'window new')
        shift 2
        while [ "$#" -gt 0 ] && [ "$1" != -- ]; do shift; done
        [ "$#" -gt 0 ] || exit 1
        shift
        "$@" >"$REX_STUB_LOG.child" 2>&1 || {
            cat "$REX_STUB_LOG.child" >&2
            exit 1
        }
        # Each window gets the next id, as in Rex, so a fixture's first
        # launch is win-1 and its second win-2.
        n=$(($(cat "$REX_STUB_LOG.windows" 2>/dev/null || echo 0) + 1))
        printf '%s\n' "$n" >"$REX_STUB_LOG.windows"
        printf '{"window_id":"win-%s","block_ids":["blk-%s"]}\n' "$n" "$n"
        ;;
    'block call')
        # REX_STUB_ALIVE_POLLS keeps every block alive for N calls, then exits
        # them: a window that stays busy for a while and then dies.
        if [ -n "${REX_STUB_ALIVE_POLLS:-}" ]; then
            calls=$(($(cat "$REX_STUB_LOG.calls" 2>/dev/null || echo 0) + 1))
            printf '%s\n' "$calls" >"$REX_STUB_LOG.calls"
            if [ "$calls" -le "$REX_STUB_ALIVE_POLLS" ]; then
                printf '{"last_exit":null}\n'
            else
                printf '{"last_exit":0}\n'
            fi
            exit 0
        fi
        # REX_STUB_EXITED names the blocks whose agent has exited.
        case " ${REX_STUB_EXITED:-} " in
            *" ${4:-} "*)
                printf '{"last_exit":0}\n'
                exit 0
                ;;
        esac
        if [ -n "${REX_STUB_PROCESS:-}" ]; then
            printf '%s\n' "$REX_STUB_PROCESS"
        else
            printf '{"last_exit":null}\n'
        fi
        ;;
    'capture '*)
        # REX_STUB_CAPTURE stands in for what the window's final screen shows.
        if [ -n "${REX_STUB_CAPTURE:-}" ]; then
            printf '%s\n' "$REX_STUB_CAPTURE"
        else
            printf 'simulated agent crash on startup\n'
        fi
        ;;
    'window close')
        if [ "${REX_STUB_CLOSE_FAIL:-}" = 1 ]; then
            printf 'Error: window target "%s" not found\n' "$3" >&2
            exit 3
        fi
        # A refusal that talks about "not found" without the window-target
        # wording and exit 3 is still a failed close, not a gone window.
        if [ "${REX_STUB_CLOSE_REFUSAL:-}" = 1 ]; then
            printf 'Error: Rex session not found; window still open\n' >&2
            exit 1
        fi
        if [ -n "${REX_STUB_CLOSE_ERROR:-}" ]; then
            printf 'Rex connection reset; window still open\n' >&2
            exit 1
        fi
        ;;
    *) exit 1 ;;
esac
STUB

    # Run the received shell command without login profiles, which could
    # replace PATH and accidentally resolve a real harness instead of the stub.
    cat > "$fixture_bin/shell" <<'STUB'
#!/usr/bin/env bash
set -eu
[ "${PATH%%:*}" = "$STUB_BIN" ] || exit 99
case $1 in
    -c | -lc) shift ;;
    *) exit 99 ;;
esac
exec /bin/bash -c "$@"
STUB

    # pi stub: record what the child delivers, not how it transports it.
    cat > "$fixture_bin/pi" <<'STUB'
#!/usr/bin/env bash
set -eu
[ "${PATH%%:*}" = "$STUB_BIN" ] || exit 99
while [ "$#" -gt 0 ]; do
    case $1 in
        --model | --thinking | --append-system-prompt)
            printf '%s=%s\n' "$1" "$2" >> "$PI_STUB_LOG"
            shift 2
            ;;
        --)
            shift
            [ "$#" -eq 1 ] || exit 1
            printf '%s\n' "$1" > "$PI_STUB_PROMPT"
            exit 0
            ;;
        *) exit 1 ;;
    esac
done
exit 1
STUB

    # agy stub: record what the child delivers, its environment, and whether
    # the prompt arrives as the value of -i. `agy usage` answers the preflight's
    # quota question; the default sample is real, with quota left.
    cat > "$fixture_bin/agy" <<'STUB'
#!/usr/bin/env bash
set -eu
[ "${PATH%%:*}" = "$STUB_BIN" ] || exit 99
if [ "${1:-}" = usage ]; then
    if [ "${AGY_STUB_USAGE_FAIL:-}" = 1 ]; then
        printf 'Error: cannot reach the quota service\n' >&2
        exit 1
    fi
    if [ -n "${AGY_STUB_USAGE:-}" ]; then
        printf '%s\n' "$AGY_STUB_USAGE"
    else
        printf 'Gemini Models\tWeekly Limit Remaining\t100%%\t1970-01-01T00:00:00Z\n'
        printf 'Gemini Models\tFive Hour Limit Remaining\tdisabled\t\n'
        printf 'Claude and GPT models\tWeekly Limit Remaining\t100%%\t1970-01-01T00:00:00Z\n'
        printf 'Claude and GPT models\tFive Hour Limit Remaining\t100%%\t1970-01-01T00:00:00Z\n'
    fi
    exit 0
fi
prompt=
while [ "$#" -gt 0 ]; do
    case $1 in
        --model | --mode)
            printf '%s=%s\n' "$1" "$2" >> "$AGY_STUB_LOG"
            shift 2
            ;;
        -i)
            printf '%s\n' -i >> "$AGY_STUB_LOG"
            shift
            [ "$#" -eq 1 ] || exit 1
            prompt=$1
            shift
            ;;
        *) exit 1 ;;
    esac
done
[ -n "$prompt" ] || exit 1
printf '%s\n' "$prompt" > "$AGY_STUB_PROMPT"
for name in RECADO_MANAGER GIT_EDITOR GIT_SEQUENCE_EDITOR GIT_TERMINAL_PROMPT GIT_PAGER PAGER GH_PROMPT_DISABLED CI; do
    printf '%s=%s\n' "$name" "$(printenv "$name" || printf '<unset>')" >> "$AGY_STUB_ENV"
done
STUB

    # claude stub: record options, environment, and prompt after --.
    cat > "$fixture_bin/claude" <<'STUB'
#!/usr/bin/env bash
set -eu
[ "${PATH%%:*}" = "$STUB_BIN" ] || exit 99
while [ "$#" -gt 0 ]; do
    case $1 in
        --model | --effort | --permission-mode | --append-system-prompt)
            printf '%s=%s\n' "$1" "$2" >> "$CLAUDE_STUB_LOG"
            shift 2
            ;;
        --)
            shift
            [ "$#" -eq 1 ] || exit 1
            printf '%s\n' "$1" > "$CLAUDE_STUB_PROMPT"
            printf 'CLAUDECODE=%s\n' "$(printenv CLAUDECODE || printf '<unset>')" >> "$CLAUDE_STUB_ENV"
            exit 0
            ;;
        *) exit 1 ;;
    esac
done
exit 1
STUB

    # opencode stub: expect `opencode mini --model M --prompt P`.
    cat > "$fixture_bin/opencode" <<'STUB'
#!/usr/bin/env bash
set -eu
[ "${PATH%%:*}" = "$STUB_BIN" ] || exit 99
[ "${1:-}" = mini ] || exit 1
printf 'subcmd=%s\n' "$1" >> "$OPENCODE_STUB_LOG"
shift
prompt=
while [ "$#" -gt 0 ]; do
    case $1 in
        --model)
            printf '%s=%s\n' "$1" "$2" >> "$OPENCODE_STUB_LOG"
            shift 2
            ;;
        --prompt)
            shift
            [ "$#" -eq 1 ] || exit 1
            prompt=$1
            shift
            ;;
        *) exit 1 ;;
    esac
done
[ -n "$prompt" ] || exit 1
printf '%s\n' "$prompt" > "$OPENCODE_STUB_PROMPT"
STUB

    # recado stub: whoami names the caller; inbox and agents return fixture JSON.
    cat > "$fixture_bin/recado" <<'STUB'
#!/usr/bin/env bash
case $1 in
    whoami) printf 'recado://local/manager\n' ;;
    inbox)
        if [ -n "${RECADO_STUB_INBOX:-}" ]; then
            printf '%s\n' "$RECADO_STUB_INBOX"
        else
            printf '{"messages":null}\n'
        fi
        ;;
    agents)
        if [ -n "${RECADO_STUB_AGENTS:-}" ]; then
            printf '%s\n' "$RECADO_STUB_AGENTS"
        else
            printf '{"agents":[]}\n'
        fi
        ;;
esac
STUB

    chmod +x "$fixture_bin/rex" "$fixture_bin/recado" "$fixture_bin/pi" \
        "$fixture_bin/agy" "$fixture_bin/claude" "$fixture_bin/opencode" "$fixture_bin/shell"
}

run_subagent() { # run_subagent ARGS... < BRIEF
    set +e
    output=$(
        cd "${SG_CWD:-$fixture_repo}" || exit 1
        # Drop the variables the child must set itself, so a value inherited
        # from the caller cannot make the assertion pass.
        env -u CI -u RECADO_MANAGER -u GIT_EDITOR -u GIT_SEQUENCE_EDITOR -u GIT_TERMINAL_PROMPT \
            -u GIT_PAGER -u PAGER -u GH_PROMPT_DISABLED -u XDG_STATE_HOME -u REX_SESSION \
            CLAUDECODE=1 \
            HOME="$fixture_home" \
            XDG_STATE_HOME="${SG_XDG_STATE_HOME-$fixture_state}" \
            PATH="$fixture_bin:$PATH" \
            STUB_BIN="$fixture_bin" \
            SHELL="$fixture_bin/shell" BASH_ENV=/dev/null ENV=/dev/null \
            TMPDIR="$fixture_tmp/tmp" \
            REX_BLOCK="$fixture_rex_block" \
            REX_STUB_WHOAMI="$fixture_whoami" \
            REX_STUB_WHOAMI_FAIL="$fixture_whoami_fail" \
            SUBAGENT_WAIT_POLL="${SG_WAIT_POLL:-0.1}" \
            RECADO_STUB_INBOX="$fixture_inbox" \
            RECADO_STUB_AGENTS="$fixture_agents" \
            REX_STUB_LOG="$fixture_log" \
            PI_STUB_LOG="$fixture_pi_log" \
            PI_STUB_PROMPT="$fixture_prompt" \
            AGY_STUB_LOG="$fixture_agy_log" \
            AGY_STUB_PROMPT="$fixture_prompt" \
            AGY_STUB_ENV="$fixture_agy_env" \
            AGY_STUB_USAGE="$fixture_agy_usage" \
            AGY_STUB_USAGE_FAIL="$fixture_agy_usage_fail" \
            REX_STUB_CAPTURE="$fixture_capture" \
            CLAUDE_STUB_LOG="$fixture_claude_log" \
            CLAUDE_STUB_PROMPT="$fixture_prompt" \
            CLAUDE_STUB_ENV="$fixture_claude_env" \
            OPENCODE_STUB_LOG="$fixture_opencode_log" \
            OPENCODE_STUB_PROMPT="$fixture_prompt" \
            REX_STUB_PROCESS="$fixture_process" \
            REX_STUB_EXITED="$fixture_exited" \
            REX_STUB_ALIVE_POLLS="$fixture_alive_polls" \
            REX_STUB_CLOSE_FAIL="$fixture_close_fail" \
            REX_STUB_CLOSE_ERROR="$fixture_close_error" \
            REX_STUB_CLOSE_REFUSAL="$fixture_close_refusal" \
            "$subagent_bash" "$subagent_src" "$@" 2>"$fixture_stderr"
    )
    status=$?
    set -e
    error=$(cat "$fixture_stderr")
}

fail() {
    failures=$((failures + 1))
    printf 'FAIL: %s\n' "$1"
}

expect_status() {
    checks=$((checks + 1))
    [ "$status" -eq "$1" ] || fail "expected exit $1, got $status; output:
$output
$error"
}

expect_nonzero() {
    checks=$((checks + 1))
    [ "$status" -ne 0 ] || fail "expected a non-zero exit; output:
$output"
}

expect_contains() {
    checks=$((checks + 1))
    case "$output" in
        *"$1"*) ;;
        *) fail "expected stdout to contain '$1'; got:
$output" ;;
    esac
}

expect_not_contains() {
    checks=$((checks + 1))
    case "$output" in
        *"$1"*) fail "expected stdout not to contain '$1'; got:
$output" ;;
        *) ;;
    esac
}

expect_stderr_contains() {
    checks=$((checks + 1))
    case "$error" in
        *"$1"*) ;;
        *) fail "expected stderr to contain '$1'; got:
$error" ;;
    esac
}

expect_file_contains() { # expect_file_contains FILE LABEL NEEDLE
    checks=$((checks + 1))
    if [ ! -f "$1" ]; then
        fail "no $2; rex was called with:
$(cat "$fixture_log" 2>/dev/null)"
        return
    fi
    case "$(cat "$1")" in
        *"$3"*) ;;
        *) fail "expected $2 to contain '$3'; got:
$(cat "$1")" ;;
    esac
}

expect_file_not_contains() { # expect_file_not_contains FILE LABEL NEEDLE
    checks=$((checks + 1))
    if [ ! -f "$1" ]; then
        fail "no $2; rex was called with:
$(cat "$fixture_log" 2>/dev/null)"
        return
    fi
    case "$(cat "$1")" in
        *"$3"*) fail "expected $2 not to contain '$3'; got:
$(cat "$1")" ;;
        *) ;;
    esac
}

expect_prompt_contains() {
    expect_file_contains "$fixture_prompt" "prompt file" "$1"
}

expect_rex_arg() {
    checks=$((checks + 1))
    grep -Fxq -- "$1" "$fixture_log" 2>/dev/null ||
        fail "expected rex to receive argument '$1'; got:
$(cat "$fixture_log" 2>/dev/null)"
}

expect_log_line() { # expect_log_line FILE LABEL LINE
    checks=$((checks + 1))
    grep -Fxq -- "$3" "$1" 2>/dev/null ||
        fail "expected $2 to contain '$3'; got:
$(cat "$1" 2>/dev/null)"
}

expect_row_contains() { # expect_row_contains LABEL NEEDLE: a `stages` row carries NEEDLE
    checks=$((checks + 1))
    row=$(printf '%s\n' "$output" | grep "^$1 " || true)
    case "$row" in
        *"$2"*) ;;
        *) fail "expected the \`stages\` row '$1' to contain '$2'; got:
$row" ;;
    esac
}

expect_pi_option() { expect_log_line "$fixture_pi_log" "pi" "$1=$2"; }
expect_agy_option() { expect_log_line "$fixture_agy_log" "agy" "$1=$2"; }
expect_agy_flag() { expect_log_line "$fixture_agy_log" "agy" "$1"; }
expect_agy_env() { expect_log_line "$fixture_agy_env" "agy env" "$1=$2"; }
expect_claude_option() { expect_log_line "$fixture_claude_log" "claude" "$1=$2"; }
expect_claude_env() { expect_log_line "$fixture_claude_env" "claude env" "$1=$2"; }
expect_opencode_option() { expect_log_line "$fixture_opencode_log" "opencode" "$1=$2"; }

# Profile values live only in the script: read them from there, so changing a
# Stage's harness, model, or effort never needs a test change.
stage_profile() { # stage_profile LABEL: load a `subagent stages` row into profile_*
    row=$(printf '%s\n' "$stages_output" | grep "^$1 " || true)
    profile_harness=$(printf '%s\n' "$row" | sed -n 's/.* harness \([^ ]*\) .*/\1/p')
    profile_model=$(printf '%s\n' "$row" | sed -n 's/.* model \([^ ]*\) .*/\1/p')
    profile_effort=$(printf '%s\n' "$row" | sed -n 's/.* effort \([^ ]*\) .*/\1/p')
}

role_profile() { # role_profile ROLE: load a role's profile_* with the script's own load_profile
    eval "$(sed -n '/^load_profile() {/,/^}/p' "$subagent_src")"
    load_profile "$1"
}

expect_profile_launched() { # the harness in profile_harness got profile_model and profile_effort
    case $profile_harness in
        pi) expect_pi_option --model "$profile_model"; expect_pi_option --thinking "$profile_effort" ;;
        agy) expect_agy_option --model "$profile_model" ;;
        claude) expect_claude_option --model "$profile_model"; expect_claude_option --effort "$profile_effort" ;;
        opencode) expect_opencode_option --model "$profile_model" ;;
        *) checks=$((checks + 1)); fail "unknown profile harness '$profile_harness'" ;;
    esac
}

expect_no_rex_command() {
    checks=$((checks + 1))
    if [ -f "$fixture_log" ] && grep -Fxq window "$fixture_log"; then
        fail "expected no window to be opened; rex got:
$(cat "$fixture_log")"
    fi
}

# Start a process with cwd DIR and echo its pid.
leak_proc() { # leak_proc DIR PIDFILE [COMMAND...]
    # The wrapper subshell exits at once, so init reaps the process and
    # `kill -0` tells the truth. `cd` stays outside the backgrounded command:
    # backgrounding an `cd && sleep` list leaves a shell holding the caller's
    # pipe. The process's own stdio is redirected for the same reason.
    lp_dir=$1
    lp_pidfile=$2
    shift 2
    [ $# -gt 0 ] || set -- sleep 300
    (cd "$lp_dir" || exit 1
        "$@" </dev/null >/dev/null 2>&1 &
        printf '%s\n' $! >"$lp_pidfile")
    lp_tries=0
    while [ ! -s "$lp_pidfile" ] && [ "$lp_tries" -lt 50 ]; do
        sleep 0.1
        lp_tries=$((lp_tries + 1))
    done
    cat "$lp_pidfile"
}

use_window_pids() { # use_window_pids PID: the rex stub reports PID as the block's child
    fixture_process="{\"last_exit\":null,\"child\":{\"pid\":$1}}"
}

# --- stages lists harness, model, effort and skills -------------------------

new_fixture
run_subagent stages </dev/null
expect_status 0
stages_output=$output
for label in research build write refine 'review --axis spec' 'review --axis quality' \
    'review --axis break' retro; do
    stage_profile "$label"
    checks=$((checks + 1))
    case $profile_harness in
        pi | agy | claude | opencode) ;;
        *) fail "the \`stages\` row '$label' names no known harness" ;;
    esac
    checks=$((checks + 1))
    [ -n "$profile_model" ] && [ -n "$profile_effort" ] ||
        fail "the \`stages\` row '$label' lacks a model or effort"
done
# Each row owns its skills: a list missing from one row must not pass because
# another row still prints it.
expect_row_contains research 'skills research, why'
expect_row_contains build 'skills tdd, coding'
expect_row_contains write 'skills writing-for-agents, unslop'
expect_row_contains refine 'skills zero-tech-debt, principles'
expect_row_contains 'review --axis break' 'skills interrogate'
# A Stage's fallback profile is printed beside it, so a Manager can see what a
# preflight failure will launch instead. The writer role has one, so the Stages
# that run it do; the others have none.
for label in write retro; do
    expect_row_contains "$label" 'fallback claude/claude-opus-5-5/medium'
done
for label in research build refine 'review --axis spec' 'review --axis quality' \
    'review --axis break'; do
    expect_row_contains "$label" 'fallback -'
done

rm -rf "$fixture_tmp"

# --- the prompt names the tag, the report and the Manager -------------------

new_fixture
run_subagent launch --stage build --item widget <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
# The tag embeds the launcher's pid, so match around it.
checks=$((checks + 1))
case "$(cat "$fixture_prompt" 2>/dev/null)" in
    *"[subagent-build-"*" · widget · build]"*) ;;
    *) fail "the prompt does not carry [subagent-build-<pid> · widget · build]:
$(cat "$fixture_prompt" 2>/dev/null)" ;;
esac
stage_profile build
expect_profile_launched
expect_prompt_contains "$fixture_repo/.agents/reports/widget-build.md"
# shellcheck disable=SC2016 # literal $RECADO_MANAGER in the prompt text.
expect_prompt_contains 'Report through recado to recado://local/manager (`$RECADO_MANAGER` in your environment).'
# shellcheck disable=SC2016
expect_prompt_contains 'recado send "$RECADO_MANAGER" --kind complete'
# shellcheck disable=SC2016
expect_prompt_contains 'recado ask "$RECADO_MANAGER"'
expect_prompt_contains "Add the widget."
expect_prompt_contains 'Use the read and edit tools for files (not python heredocs or bash cat).'
expect_prompt_contains 'in codemode, summarize or filter in JS so each call returns under ~10 KB (matching lines or <=80-line slices, never raw multi-file dumps).'
expect_prompt_contains 'The brief is your approved plan.'
expect_prompt_contains 'commit your work on the branch'
checks=$((checks + 1))
[ -d "$fixture_repo/.agents/reports" ] || fail "the report directory was not created"

rm -rf "$fixture_tmp"

# --- a missing skill fails before anything launches -------------------------

new_fixture
rm -rf "$fixture_home/.agents/skills/tdd"
run_subagent launch --stage build --item widget <<'BRIEF'
Add the widget.
BRIEF
expect_nonzero
expect_stderr_contains 'skills not installed'
expect_stderr_contains 'tdd'
expect_no_rex_command

rm -rf "$fixture_tmp"

# --- the break axis loads interrogate; the other axes keep review ----------

new_fixture
run_subagent launch --stage review --axis break --item widget <<'BRIEF'
Find what this change breaks.
BRIEF
expect_status 0
expect_prompt_contains 'interrogate/SKILL.md'
expect_file_not_contains "$fixture_prompt" "prompt file" 'review/SKILL.md'
expect_prompt_contains 'break-axis adversary the interrogate skill describes'

for axis in spec quality; do
    rm -f "$fixture_prompt"
    run_subagent launch --stage review --axis "$axis" --item widget <<'BRIEF'
Check the change.
BRIEF
    expect_status 0
    expect_prompt_contains 'review/SKILL.md'
    expect_file_not_contains "$fixture_prompt" "prompt file" 'interrogate/SKILL.md'
    expect_prompt_contains "Review stage, $axis axis"
done

expect_prompt_contains 'apply both the Standards and the Debt briefs yourself'
# shellcheck disable=SC2016
expect_prompt_contains 'under separate `## Standards` and `## Debt` headings'

run_subagent launch --stage review --axis standards --item widget <<'BRIEF'
Check the change.
BRIEF
expect_nonzero
expect_stderr_contains '--stage review takes --axis spec|quality|break'

rm -rf "$fixture_tmp"

# --- each Stage names the skills its work needs ----------------------------

new_fixture
run_subagent launch --stage build --item widget <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
expect_prompt_contains 'tdd/SKILL.md'
expect_prompt_contains 'coding/SKILL.md'
expect_file_not_contains "$fixture_prompt" "prompt file" 'principles/SKILL.md'
expect_prompt_contains 'run lint, typecheck, and tests scoped to what you touched'
expect_prompt_contains 'commit a failing regression test before the fix'
expect_prompt_contains 'finish once the scoped automated gates are green and report the exact gate commands and outputs'

rm -f "$fixture_prompt"
run_subagent launch --stage refine --item widget <<'BRIEF'
Reshape the widget.
BRIEF
expect_status 0
expect_prompt_contains 'principles/SKILL.md'

rm -f "$fixture_prompt"
run_subagent launch --stage write --item widget <<'BRIEF'
Write the changelog.
BRIEF
expect_status 0
expect_prompt_contains 'unslop/SKILL.md'

rm -f "$fixture_prompt"
run_subagent launch --stage research --item widget <<'BRIEF'
Find out how the widget is built.
BRIEF
expect_status 0
expect_prompt_contains 'why/SKILL.md'

rm -rf "$fixture_tmp"

# --- every Stage prompt carries the shared Stage rules ---------------------

new_fixture
brief_text='Do the stage.'
for stage_pair in research: build: write: refine: review:spec review:quality review:break retro:; do
    stage=${stage_pair%%:*}
    axis=${stage_pair#*:}
    rm -f "$fixture_prompt"
    if [ -n "$axis" ]; then
        printf '%s\n' "$brief_text" |
            run_subagent launch --stage "$stage" --axis "$axis" --item rules --harness pi
    else
        printf '%s\n' "$brief_text" |
            run_subagent launch --stage "$stage" --item rules --harness pi
    fi
    expect_status 0
    expect_prompt_contains "The brief's done criterion is the whole bar"
    expect_prompt_contains 'add no gate, check, or scope above it'
    expect_prompt_contains 'Pre-existing'
    expect_prompt_contains 'one line each, never as a finding or a fix'
    # Environment trouble is the evidence the Manager's friction pass and Retro
    # work from, so every report carries a fixed heading for it and says "none"
    # when there is nothing to report; `wait` counts those lines.
    # shellcheck disable=SC2016 # the backticks are the rule's own text.
    expect_prompt_contains 'Every report carries a fixed `## Environment problems` heading'
    # shellcheck disable=SC2016 # the backticks are the rule's own text.
    expect_prompt_contains 'with `none` under it when there are none'
    expect_prompt_contains 'even one you worked around'
    expect_prompt_contains 'make it and list it under "Choices made" with its reason'
    expect_prompt_contains 'Product and irreversible choices stay questions: ask, end your turn, and wait for the answer'
    # The Manager reads only this block unless it points at the detail, so
    # every Stage report must open with it.
    expect_prompt_contains 'Open the report with a summary block of at most 10 lines'
    expect_prompt_contains 'verdict (or outcome), what changed, must-fix count, decisions needed, environment problems count'
    expect_prompt_contains "then \`## \` sections"
    expect_prompt_contains 'Start a server only on a port the OS picks (port 0)'
    expect_prompt_contains 'never stop a process you did not start'
    # shellcheck disable=SC2016 # the backticks are the rule's own text.
    expect_prompt_contains 'never print `.env` or another secrets file'
    # shellcheck disable=SC2016 # the backticks are the rule's own text.
    expect_prompt_contains 'Never use `git stash`: the stash is shared by every worktree of the repo'
done

rm -rf "$fixture_tmp"

# --- a missing break-axis skill or later Stage skill fails before launch ---

new_fixture
rm -rf "$fixture_home/.agents/skills/interrogate"
run_subagent launch --stage review --axis break --item widget <<'BRIEF'
Find what this change breaks.
BRIEF
expect_nonzero
expect_stderr_contains 'skills not installed'
expect_stderr_contains 'interrogate'
expect_no_rex_command

rm -rf "$fixture_tmp"

new_fixture
rm -rf "$fixture_home/.agents/skills/coding"
run_subagent launch --stage build --item widget <<'BRIEF'
Add the widget.
BRIEF
expect_nonzero
expect_stderr_contains 'skills not installed'
expect_stderr_contains 'coding'
expect_no_rex_command

rm -rf "$fixture_tmp"

# --- launch runs the Stage's profile in a Rex window -----------------------

new_fixture
run_subagent launch --stage refine --item widget <<'BRIEF'
Remove the legacy path.
BRIEF
expect_status 0
expect_rex_arg session:test
expect_rex_arg --focus=false
expect_rex_arg --keep-open
expect_rex_arg --shell=none
stage_profile refine
expect_profile_launched
expect_prompt_contains 'You run the Refine stage:'
expect_prompt_contains 'Remove the legacy path.'

rm -rf "$fixture_tmp"

# --- the child runs the agent non-interactively ---------------------------

new_fixture
run_subagent launch --stage write --item widget --harness agy <<'BRIEF'
Write the changelog.
BRIEF
expect_status 0
expect_agy_option --mode auto
expect_agy_flag -i
expect_agy_env RECADO_MANAGER 'recado://local/manager'
expect_agy_env GIT_EDITOR true
expect_agy_env GIT_SEQUENCE_EDITOR true
expect_agy_env GIT_TERMINAL_PROMPT 0
expect_agy_env GIT_PAGER cat
expect_agy_env PAGER cat
expect_agy_env GH_PROMPT_DISABLED 1
expect_agy_env CI '<unset>'

rm -rf "$fixture_tmp"

# --- explicit --harness, --model, and --effort override Stage defaults ------

new_fixture
run_subagent launch --stage retro --item retro-2 --harness agy --model gemini-4-neon-high --effort medium <<'BRIEF'
Retrospect the launcher session.
BRIEF
expect_status 0
expect_agy_option --model gemini-4-neon-high
expect_prompt_contains 'You run the Retro stage:'
expect_prompt_contains 'retro/SKILL.md'
expect_prompt_contains 'writing-for-agents/SKILL.md'
expect_prompt_contains 'Retrospect the launcher session.'

rm -rf "$fixture_tmp"

# --- --model ROLE swaps the full profile -----------------------------------

new_fixture
run_subagent launch --stage build --item widget --model writer --effort low <<'BRIEF'
Draft the guide.
BRIEF
expect_status 0
role_profile writer
profile_effort=low
expect_profile_launched

rm -rf "$fixture_tmp"

# --- ad-hoc launches work without --stage across claude and opencode --------

new_fixture
rm -rf "$fixture_home/.agents/skills"
run_subagent launch --item cmp-claude --harness claude --model opus --effort xhigh <<'BRIEF'
Compare approach A.
BRIEF
expect_status 0
expect_claude_option --model opus
expect_claude_option --effort xhigh
expect_claude_option --permission-mode auto
expect_claude_env CLAUDECODE '<unset>'
expect_prompt_contains '· cmp-claude]'
expect_prompt_contains 'Compare approach A.'
expect_prompt_contains 'Start a server only on a port the OS picks (port 0)'
expect_prompt_contains 'never stop a process you did not start'
expect_file_not_contains "$fixture_prompt" "prompt file" "Read and follow these skills:"
expect_file_not_contains "$fixture_prompt" "prompt file" 'summary block of at most 10 lines'
expect_contains '"name":"subagent-adhoc-'
expect_contains "\"report\":\"$fixture_repo/.agents/reports/cmp-claude.md\""

run_subagent launch --item cmp-oc --harness opencode --model anthropic/claude-sonnet-4-5 <<'BRIEF'
Compare approach B.
BRIEF
expect_status 0
expect_opencode_option subcmd mini
expect_opencode_option --model anthropic/claude-sonnet-4-5
expect_prompt_contains 'Compare approach B.'

rm -rf "$fixture_tmp"

# --- --axis is rejected without --stage review ------------------------------

new_fixture
run_subagent launch --item widget --axis spec <<'BRIEF'
Check spec.
BRIEF
expect_nonzero
expect_stderr_contains '--axis requires --stage review'
expect_no_rex_command

rm -f "$fixture_log"
run_subagent launch --axis '' --item widget <<'BRIEF'
Check spec.
BRIEF
expect_nonzero
expect_stderr_contains '--axis requires --stage review'
expect_no_rex_command

rm -rf "$fixture_tmp"

# --- --flag=VALUE form is accepted for launch value flags -------------------

new_fixture
run_subagent launch --stage review --axis=spec --item widget <<'BRIEF'
Check spec.
BRIEF
expect_status 0
expect_contains "\"report\":\"$fixture_repo/.agents/reports/widget-review-spec.md\""

rm -rf "$fixture_tmp"

new_fixture
run_subagent launch --item=widget --stage=build <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
expect_contains "\"report\":\"$fixture_repo/.agents/reports/widget-build.md\""

rm -rf "$fixture_tmp"

# --- invalid --harness, --model, and --effort fail before a window opens ----

new_fixture
for bad_harness in bogus '' 'pi agy'; do
    rm -f "$fixture_log"
    run_subagent launch --stage build --item widget --harness "$bad_harness" <<'BRIEF'
Add the widget.
BRIEF
    expect_nonzero
    expect_stderr_contains '--harness takes pi, agy, claude, or opencode'
    expect_no_rex_command
done

for bad_model in 'a b' ''; do
    rm -f "$fixture_log"
    run_subagent launch --stage build --item widget --model "$bad_model" <<'BRIEF'
Add the widget.
BRIEF
    expect_nonzero
    expect_stderr_contains '--model takes a role (builder, writer, critic)'
    expect_no_rex_command
done

for bad_effort in turbo '' 'high max'; do
    rm -f "$fixture_log"
    run_subagent launch --stage build --item widget --effort "$bad_effort" <<'BRIEF'
Add the widget.
BRIEF
    expect_nonzero
    expect_stderr_contains '--effort takes off, minimal, low, medium, high, xhigh, or max'
    expect_no_rex_command
done

rm -rf "$fixture_tmp"

# --- launch output stays valid JSON when the path needs escaping -------------

new_fixture
fixture_repo="$fixture_tmp/a\"b"
mv "$fixture_tmp/repo" "$fixture_repo"
run_subagent launch --stage build --item widget <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
checks=$((checks + 1))
printf '%s' "$output" | python3 -c 'import json, sys
launch = json.load(sys.stdin)
expected = {"window": "win-1", "block": "blk-1", "report": sys.argv[1]}
if not launch["name"].startswith("subagent-build-"):
    sys.exit(1)
if any(launch.get(key) != value for key, value in expected.items()):
    sys.exit(1)' "$fixture_repo/.agents/reports/widget-build.md" ||
    fail "launch output is not JSON a caller can parse for a path with a quote: $output"

rm -rf "$fixture_tmp"

# --- repeated launches on the same item do not overwrite prior reports ------

new_fixture
mkdir -p "$fixture_repo/.agents/reports"
: > "$fixture_repo/.agents/reports/widget-build.md"
run_subagent launch --stage build --item widget <<'BRIEF'
Second round.
BRIEF
expect_status 0
expect_contains "\"report\":\"$fixture_repo/.agents/reports/widget-build-r2.md\""
expect_prompt_contains "$fixture_repo/.agents/reports/widget-build-r2.md"

: > "$fixture_repo/.agents/reports/widget-build-r2.md"
run_subagent launch --stage build --item widget <<'BRIEF'
Third round.
BRIEF
expect_status 0
expect_contains "\"report\":\"$fixture_repo/.agents/reports/widget-build-r3.md\""

rm -rf "$fixture_tmp"

# --- an agent that dies at startup makes launch fail ------------------------

new_fixture
fixture_process='{"last_exit":1}'
run_subagent launch --stage research --item widget <<'BRIEF'
Find out how the widget is built.
BRIEF
expect_nonzero
expect_stderr_contains 'agent start failed'
expect_stderr_contains 'simulated agent crash on startup'

rm -rf "$fixture_tmp"

# --- close stops what the Subagent left running in its worktree ------------

new_fixture
worktree="$fixture_tmp/wt"
git -C "$fixture_repo" worktree add -q "$worktree" -b wt
run_subagent launch --stage build --item widget --cwd "$worktree" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
# The window's own tree: a shell that keeps a child asleep in the worktree.
# shellcheck disable=SC2016 # the inner bash expands $!, not this one.
tree=$(leak_proc "$worktree" "$fixture_tmp/tree" \
    bash -c 'sleep 300 & echo $! >"$1"; wait' _ "$fixture_tmp/tree-child")
child=
for _ in 1 2 3 4 5 6 7 8 9 10; do
    if [ -s "$fixture_tmp/tree-child" ]; then
        child=$(cat "$fixture_tmp/tree-child")
        break
    fi
    sleep 0.1
done
use_window_pids "$tree"
# Same worktree, not in this window's tree: another Subagent or a Manager check.
neighbour=$(leak_proc "$worktree" "$fixture_tmp/neighbour")
# Outside the worktree and not in the tree: never close's business.
bystander=$(leak_proc "$fixture_tmp" "$fixture_tmp/bystander")
for pid in "$tree" "$child" "$neighbour" "$bystander"; do
    checks=$((checks + 1))
    kill -0 "$pid" 2>/dev/null || fail "pid $pid did not start"
done

run_subagent close win-1 </dev/null
expect_status 0
expect_stderr_contains "stopped pid $tree"
expect_stderr_contains 'sleep 300'
checks=$((checks + 1))
if kill -0 "$tree" 2>/dev/null; then
    fail "close left pid $tree (the window's tree, in the worktree) running"
fi
checks=$((checks + 1))
if [ -n "$child" ] && kill -0 "$child" 2>/dev/null; then
    fail "close left pid $child, a child of the window's tree, running"
fi
checks=$((checks + 1))
if ! kill -0 "$neighbour" 2>/dev/null; then
    fail "close killed pid $neighbour, which shares the worktree but is not in the window's tree"
fi
checks=$((checks + 1))
if ! kill -0 "$bystander" 2>/dev/null; then
    fail "close killed pid $bystander, whose cwd is outside the worktree"
fi
kill -TERM "$neighbour" "$bystander" 2>/dev/null || true
expect_rex_arg win-1

rm -rf "$fixture_tmp"

# --- close reaps reparented processes in the window's process group ---------

new_fixture
worktree="$fixture_tmp/wt"
outside="$fixture_tmp/outside"
mkdir -p "$outside"
git -C "$fixture_repo" worktree add -q "$worktree" -b wt
run_subagent launch --stage build --item widget --cwd "$worktree" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
# Start the window's root in its own session/process group (as Rex does), then
# spawn two reparented processes (whose intermediate parent exits immediately)
# in that same group/session: one inside the worktree and one outside it.
root=$(leak_proc "$worktree" "$fixture_tmp/root" python3 -c 'import os, subprocess, sys, time

worktree, outside, pid_in, pid_out = sys.argv[1:5]
os.setsid()

def spawn_reparented(cwd, pidfile):
    mid = os.fork()
    if mid == 0:
        os.chdir(cwd)
        proc = subprocess.Popen(
            ["sleep", "300"],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        with open(pidfile, "w") as handle:
            handle.write("%d\n" % proc.pid)
        os._exit(0)
    os.waitpid(mid, 0)

spawn_reparented(worktree, pid_in)
spawn_reparented(outside, pid_out)
time.sleep(300)
' "$worktree" "$outside" "$fixture_tmp/reparented-in" "$fixture_tmp/reparented-out")
reparented_in=
reparented_out=
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
    if [ -s "$fixture_tmp/reparented-in" ] && [ -s "$fixture_tmp/reparented-out" ]; then
        reparented_in=$(cat "$fixture_tmp/reparented-in")
        reparented_out=$(cat "$fixture_tmp/reparented-out")
        break
    fi
    sleep 0.1
done
use_window_pids "$root"
unrelated=$(leak_proc "$worktree" "$fixture_tmp/unrelated")
for pid in "$root" "$reparented_in" "$reparented_out" "$unrelated"; do
    checks=$((checks + 1))
    if [ -z "$pid" ] || ! kill -0 "$pid" 2>/dev/null; then
        fail "pid $pid did not start"
    fi
done

run_subagent close win-1 </dev/null
expect_status 0
expect_stderr_contains "stopped pid $reparented_in"
checks=$((checks + 1))
if kill -0 "$reparented_in" 2>/dev/null; then
    fail "close left reparented pid $reparented_in (same group/session, in worktree) running"
fi
checks=$((checks + 1))
if ! kill -0 "$reparented_out" 2>/dev/null; then
    fail "close killed reparented pid $reparented_out (same group/session, outside worktree)"
fi
checks=$((checks + 1))
if ! kill -0 "$unrelated" 2>/dev/null; then
    fail "close killed unrelated pid $unrelated (other session, inside worktree)"
fi
kill -TERM "$root" "$reparented_in" "$reparented_out" "$unrelated" 2>/dev/null || true

rm -rf "$fixture_tmp"

# --- a process that ignores SIGINT is terminated after the grace period ----

new_fixture
worktree="$fixture_tmp/wt"
git -C "$fixture_repo" worktree add -q "$worktree" -b wt
run_subagent launch --stage build --item widget --cwd "$worktree" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
stubborn=$(leak_proc "$worktree" "$fixture_tmp/stubborn" \
    bash -c 'trap "" INT; exec sleep 300')
use_window_pids "$stubborn"

run_subagent close win-1 </dev/null
expect_status 0
expect_stderr_contains "stopped pid $stubborn"
checks=$((checks + 1))
if kill -0 "$stubborn" 2>/dev/null; then
    fail "close left pid $stubborn running; it ignored SIGINT and got no SIGTERM"
fi

rm -rf "$fixture_tmp"

# --- close finds the record from any repo ---------------------------------

new_fixture
worktree="$fixture_tmp/wt"
other_repo="$fixture_tmp/other"
git -C "$fixture_repo" worktree add -q "$worktree" -b wt
mkdir -p "$other_repo"
git -C "$other_repo" init -q
run_subagent launch --stage build --item widget --cwd "$worktree" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
leaked=$(leak_proc "$worktree" "$fixture_tmp/leaked")
use_window_pids "$leaked"

# The Manager closes from its own repo, not from the launching one.
SG_CWD=$other_repo
run_subagent close win-1 </dev/null
SG_CWD=
expect_status 0
expect_stderr_contains "stopped pid $leaked"
checks=$((checks + 1))
if kill -0 "$leaked" 2>/dev/null; then
    fail "close from another repo left pid $leaked running"
fi

rm -rf "$fixture_tmp"

# --- close leaves the main checkout's processes alone ----------------------

new_fixture
run_subagent launch --stage build --item widget --cwd "$fixture_repo" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
kept=$(leak_proc "$fixture_repo" "$fixture_tmp/kept")
use_window_pids "$kept"

run_subagent close win-1 </dev/null
expect_status 0
expect_stderr_contains 'not reaping'
checks=$((checks + 1))
if ! kill -0 "$kept" 2>/dev/null; then
    fail "close killed pid $kept, which shares the main checkout's cwd"
fi
kill -TERM "$kept" 2>/dev/null || true

rm -rf "$fixture_tmp"

# --- close reaps the whole worktree when the launch cwd is a subdirectory --

new_fixture
worktree="$fixture_tmp/wt"
git -C "$fixture_repo" worktree add -q "$worktree" -b wt
mkdir -p "$worktree/nested"
run_subagent launch --stage build --item widget --cwd "$worktree/nested" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
own=$(leak_proc "$worktree" "$fixture_tmp/own")
use_window_pids "$own"

run_subagent close win-1 </dev/null
expect_status 0
expect_stderr_contains "stopped pid $own"
checks=$((checks + 1))
if kill -0 "$own" 2>/dev/null; then
    fail "close left pid $own running: it sits at the worktree root and the launch cwd was a subdirectory"
fi
kill -TERM "$own" 2>/dev/null || true

rm -rf "$fixture_tmp"

# --- close reaps nothing under the main checkout ---------------------------

new_fixture
mkdir -p "$fixture_repo/subdir"
run_subagent launch --stage build --item widget --cwd "$fixture_repo/subdir" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
kept=$(leak_proc "$fixture_repo/subdir" "$fixture_tmp/kept")
use_window_pids "$kept"

run_subagent close win-1 </dev/null
expect_status 0
expect_stderr_contains 'not reaping'
checks=$((checks + 1))
if ! kill -0 "$kept" 2>/dev/null; then
    fail "close killed pid $kept, whose cwd is a subdirectory of the main checkout"
fi
kill -TERM "$kept" 2>/dev/null || true

rm -rf "$fixture_tmp"

# --- a failing rex close keeps the record and stops nothing ----------------

new_fixture
worktree="$fixture_tmp/wt"
git -C "$fixture_repo" worktree add -q "$worktree" -b wt
run_subagent launch --stage build --item widget --cwd "$worktree" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
leaked=$(leak_proc "$worktree" "$fixture_tmp/leaked")
use_window_pids "$leaked"
fixture_close_error=1

run_subagent close win-1 </dev/null
expect_nonzero
expect_stderr_contains 'could not close'
expect_stderr_contains 'Rex connection reset'
checks=$((checks + 1))
if [ ! -f "$fixture_state/subagent/windows/win-1" ]; then
    fail "close dropped the record of a window Rex failed to close"
fi
checks=$((checks + 1))
if ! kill -0 "$leaked" 2>/dev/null; then
    fail "close stopped pid $leaked although the window never closed"
fi

# The record it kept is what a retry uses.
fixture_close_error=
run_subagent close win-1 </dev/null
expect_status 0
expect_stderr_contains "stopped pid $leaked"
checks=$((checks + 1))
if kill -0 "$leaked" 2>/dev/null; then
    fail "the retried close left pid $leaked running"
fi

rm -rf "$fixture_tmp"

# --- a Rex refusal that says "not found" is not a gone window --------------

new_fixture
worktree="$fixture_tmp/wt"
git -C "$fixture_repo" worktree add -q "$worktree" -b wt
run_subagent launch --stage build --item widget --cwd "$worktree" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
leaked=$(leak_proc "$worktree" "$fixture_tmp/leaked")
use_window_pids "$leaked"
# Exit 1, and the message holds "not found" without naming the window target.
fixture_close_refusal=1

run_subagent close win-1 </dev/null
expect_nonzero
expect_stderr_contains 'could not close'
checks=$((checks + 1))
if [ ! -f "$fixture_state/subagent/windows/win-1" ]; then
    fail "close dropped the record of a window Rex refused to close"
fi
checks=$((checks + 1))
if ! kill -0 "$leaked" 2>/dev/null; then
    fail "close reaped pid $leaked because a Rex refusal mentioned 'not found'"
fi
kill -TERM "$leaked" 2>/dev/null || true

rm -rf "$fixture_tmp"

# --- close rejects a PID field that is not a process id --------------------

new_fixture
worktree="$fixture_tmp/wt"
git -C "$fixture_repo" worktree add -q "$worktree" -b wt
run_subagent launch --stage build --item widget --cwd "$worktree" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
other=$(leak_proc "$worktree" "$fixture_tmp/other")
# Word splitting would turn the pid inside this string into a signal target.
fixture_process="{\"child\":{\"pid\":\"garbage $other\"}}"

run_subagent close win-1 </dev/null
expect_status 0
expect_stderr_contains 'cannot read the process tree'
checks=$((checks + 1))
if ! kill -0 "$other" 2>/dev/null; then
    fail "close signalled pid $other because its pid appeared inside a malformed PID field"
fi
kill -TERM "$other" 2>/dev/null || true

rm -rf "$fixture_tmp"

# --- close rejects a PID string that differs only by a trailing newline ----

new_fixture
worktree="$fixture_tmp/wt"
git -C "$fixture_repo" worktree add -q "$worktree" -b wt
run_subagent launch --stage build --item widget --cwd "$worktree" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
other=$(leak_proc "$worktree" "$fixture_tmp/other")
# Command substitution strips the trailing newline, so the digits alone would
# reach the check as a usable pid.
fixture_process="{\"child\":{\"pid\":\"$other\n\"}}"

run_subagent close win-1 </dev/null
expect_status 0
expect_stderr_contains 'cannot read the process tree'
checks=$((checks + 1))
if ! kill -0 "$other" 2>/dev/null; then
    fail "close signalled pid $other from a PID string with a trailing newline"
fi
kill -TERM "$other" 2>/dev/null || true

rm -rf "$fixture_tmp"

# --- close treats a null PID field as an unknown tree ----------------------

new_fixture
worktree="$fixture_tmp/wt"
git -C "$fixture_repo" worktree add -q "$worktree" -b wt
run_subagent launch --stage build --item widget --cwd "$worktree" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
kept=$(leak_proc "$worktree" "$fixture_tmp/kept")
fixture_process='{"child":{"pid":null}}'

run_subagent close win-1 </dev/null
expect_status 0
expect_stderr_contains 'cannot read the process tree'
checks=$((checks + 1))
if ! kill -0 "$kept" 2>/dev/null; then
    fail "close reaped pid $kept from a null PID field"
fi
kill -TERM "$kept" 2>/dev/null || true

rm -rf "$fixture_tmp"

# --- close does not escalate to a process that left the worktree -----------

new_fixture
worktree="$fixture_tmp/wt"
git -C "$fixture_repo" worktree add -q "$worktree" -b wt
outside="$fixture_tmp/outside"
mkdir -p "$outside"
run_subagent launch --stage build --item widget --cwd "$worktree" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
# A process that leaves for OUTSIDE when it takes the SIGINT, and keeps running.
# Python, because a background job of this suite carries SIGINT ignored.
mover=$(leak_proc "$worktree" "$fixture_tmp/mover" \
    python3 -c 'import os, signal, sys, time

def move(*_):
    os.chdir(sys.argv[1])
    open(sys.argv[2], "w").close()

signal.signal(signal.SIGINT, move)
while True:
    time.sleep(0.05)' "$outside" "$fixture_tmp/moved")
use_window_pids "$mover"

run_subagent close win-1 </dev/null
expect_status 0
expect_stderr_contains "pid $mover left"
expect_stderr_contains 'not terminating'
checks=$((checks + 1))
[ -f "$fixture_tmp/moved" ] || fail "close did not deliver SIGINT to pid $mover before escalating"
checks=$((checks + 1))
if ! kill -0 "$mover" 2>/dev/null; then
    fail "close terminated pid $mover after it left the worktree for $outside"
fi
kill -TERM "$mover" 2>/dev/null || true

rm -rf "$fixture_tmp"

# --- close reaps a worktree whose path holds a backslash -------------------

new_fixture
worktree="$fixture_tmp/wt\\back"
git -C "$fixture_repo" worktree add -q "$worktree" -b wt
run_subagent launch --stage build --item widget --cwd "$worktree" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
own=$(leak_proc "$worktree" "$fixture_tmp/own")
use_window_pids "$own"

run_subagent close win-1 </dev/null
expect_status 0
expect_stderr_contains "stopped pid $own"
checks=$((checks + 1))
if kill -0 "$own" 2>/dev/null; then
    fail "close left pid $own running in a worktree whose path holds a backslash"
fi
kill -TERM "$own" 2>/dev/null || true

rm -rf "$fixture_tmp"

# --- a relative XDG_STATE_HOME falls back to HOME -------------------------

new_fixture
worktree="$fixture_tmp/wt"
other_repo="$fixture_tmp/other"
git -C "$fixture_repo" worktree add -q "$worktree" -b wt
mkdir -p "$other_repo"
git -C "$other_repo" init -q
SG_XDG_STATE_HOME=relative-state
run_subagent launch --stage build --item widget --cwd "$worktree" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
checks=$((checks + 1))
if [ ! -f "$fixture_home/.local/state/subagent/windows/win-1" ]; then
    fail "a relative XDG_STATE_HOME did not fall back to \$HOME/.local/state"
fi
checks=$((checks + 1))
if [ -e "$fixture_repo/relative-state" ]; then
    fail "a relative XDG_STATE_HOME created state under the launch directory"
fi
leaked=$(leak_proc "$worktree" "$fixture_tmp/leaked")
use_window_pids "$leaked"

SG_CWD=$other_repo
run_subagent close win-1 </dev/null
SG_CWD=
SG_XDG_STATE_HOME=
expect_status 0
expect_stderr_contains "stopped pid $leaked"
checks=$((checks + 1))
if kill -0 "$leaked" 2>/dev/null; then
    fail "close from another directory lost the record written with a relative XDG_STATE_HOME"
fi

rm -rf "$fixture_tmp"

# --- close says so when it cannot read the window's process tree ----------

new_fixture
worktree="$fixture_tmp/wt"
git -C "$fixture_repo" worktree add -q "$worktree" -b wt
run_subagent launch --stage build --item widget --cwd "$worktree" <<'BRIEF'
Add the widget.
BRIEF
expect_status 0
kept=$(leak_proc "$worktree" "$fixture_tmp/kept")
fixture_process='not json'

run_subagent close win-1 </dev/null
expect_status 0
expect_stderr_contains 'cannot read the process tree'
checks=$((checks + 1))
if ! kill -0 "$kept" 2>/dev/null; then
    fail "close guessed at a tree it could not read and killed pid $kept"
fi
kill -TERM "$kept" 2>/dev/null || true

rm -rf "$fixture_tmp"

# --- close succeeds when the window is already gone -----------------------

new_fixture
fixture_close_fail=1
run_subagent close win-1 </dev/null
expect_status 0
expect_stderr_contains 'already gone'

# --- ls names every open Subagent, its Stage, Work Item and caller ----------

new_fixture
run_subagent launch --stage build --item widget <<'BRIEF'
Build it.
BRIEF
expect_status 0
run_subagent launch --item mgr <<'BRIEF'
Manage it.
BRIEF
expect_status 0
run_subagent ls
expect_status 0
expect_contains 'build'
expect_contains 'widget'
expect_contains 'mgr'
expect_contains 'recado://local/manager'
expect_contains 'win-1'
expect_contains 'win-2'

# A Subagent whose agent has exited is no longer open, and drops off the list.
fixture_process='{"last_exit":0}'
run_subagent ls
expect_status 0
checks=$((checks + 1))
[ -z "$output" ] || fail "ls still lists exited Subagents:
$output"

rm -rf "$fixture_tmp"

# --- the cap refuses a Stage launch past it; Managers are not counted -------

new_fixture
run_subagent cap
expect_status 0
expect_contains 'off'
run_subagent cap 1
expect_status 0
run_subagent cap
expect_contains '1'

run_subagent launch --stage build --item first <<'BRIEF'
Build the first.
BRIEF
expect_status 0

: > "$fixture_log"
run_subagent launch --stage build --item second <<'BRIEF'
Build the second.
BRIEF
expect_nonzero
expect_stderr_contains '1 of 1'
expect_stderr_contains 'first'
expect_no_rex_command

# An ad-hoc launch is a Manager's, and the cap counts Stage Subagents only.
run_subagent launch --item manager <<'BRIEF'
Manage.
BRIEF
expect_status 0

# Closing the open Stage Subagent frees its place.
run_subagent close win-1
expect_status 0
run_subagent launch --stage build --item second <<'BRIEF'
Build the second.
BRIEF
expect_status 0

run_subagent cap off
expect_status 0
run_subagent cap
expect_contains 'off'

run_subagent cap many
expect_nonzero
expect_stderr_contains 'cap takes a positive number or off'

rm -rf "$fixture_tmp"

# --- an exited Stage Subagent leaves its place under the cap ----------------

new_fixture
run_subagent cap 1
run_subagent launch --stage build --item first <<'BRIEF'
Build the first.
BRIEF
expect_status 0
fixture_exited=blk-1
run_subagent launch --stage build --item second <<'BRIEF'
Build the second.
BRIEF
expect_status 0
# ls leaves the exited agent's record, which close still needs to reap.
run_subagent ls
run_subagent close win-1
expect_stderr_contains 'ran in the main checkout'

rm -rf "$fixture_tmp"

# --- launch does not preflight Claude's folder trust -----------------------

# Claude Code records folder trust per start directory in ~/.claude.json, but a
# folder with no record is one Claude already runs in and asks nothing about,
# so launch preflights nothing for claude. A trust prompt that does appear is
# caught by wait.
new_fixture
printf '{"projects":{}}\n' >"$fixture_home/.claude.json"
run_subagent launch --stage refine --item widget <<'BRIEF'
Remove the legacy path.
BRIEF
expect_status 0
expect_claude_option --model claude-opus-5-5
checks=$((checks + 1))
case $error in
    *preflight* | *trust*) fail "a claude launch preflighted folder trust:
$error" ;;
esac

# No record at all is the same: not a reason to refuse.
rm -f "$fixture_home/.claude.json"
rm -f "$fixture_claude_log"
run_subagent launch --stage refine --item widget <<'BRIEF'
Remove the legacy path.
BRIEF
expect_status 0
expect_claude_option --model claude-opus-5-5

rm -rf "$fixture_tmp"

# --- launch falls back when a Stage's own profile cannot run --------------

# The agy Gemini quota ran out on 2026-12-11 and blocked a whole Stage, so the
# writer profile falls back to Claude. The sample is the real `agy usage`
# output from that day.
new_fixture
fixture_agy_usage=$(printf 'Gemini Models\tWeekly Limit Remaining\t0%%\t2026-12-12T21:54:19Z\nGemini Models\tFive Hour Limit Remaining\tdisabled\t\nClaude and GPT models\tWeekly Limit Remaining\t100%%\t1970-01-01T00:00:00Z\n')
run_subagent launch --stage write --item changelog <<'BRIEF'
Write the changelog.
BRIEF
expect_status 0
expect_stderr_contains 'agy quota exhausted: Gemini Models Weekly Limit Remaining'
expect_stderr_contains 'falling back to claude/claude-opus-5-5/medium'
checks=$((checks + 1))
[ "$(printf '%s\n' "$error" | grep -c 'falling back to')" -eq 1 ] ||
    fail "the fallback should be one line, not:
$error"
# The switched profile is what actually ran, and agy never started.
expect_claude_option --model claude-opus-5-5
expect_claude_option --effort medium
checks=$((checks + 1))
[ ! -s "$fixture_agy_log" ] || fail "agy ran after the fallback:
$(cat "$fixture_agy_log")"
expect_contains '"name":"subagent-write-'

# The quota of another model family is not this Stage's business.
rm -f "$fixture_agy_log" "$fixture_claude_log"
fixture_agy_usage=$(printf 'Gemini Models\tWeekly Limit Remaining\t100%%\t1970-01-01T00:00:00Z\nClaude and GPT models\tWeekly Limit Remaining\t0%%\t2026-12-12T21:54:19Z\n')
run_subagent launch --stage write --item changelog <<'BRIEF'
Write the changelog.
BRIEF
expect_status 0
expect_agy_option --model gemini-4-neon-medium
checks=$((checks + 1))
[ ! -s "$fixture_claude_log" ] || fail "agy was usable but claude ran:
$(cat "$fixture_claude_log")"

# A quota report agy cannot produce is a reason too, not a free pass.
fixture_agy_usage_fail=1
run_subagent launch --stage write --item changelog2 <<'BRIEF'
Write the follow-up.
BRIEF
expect_status 0
expect_stderr_contains 'agy usage failed: Error: cannot reach the quota service'
expect_stderr_contains 'falling back to claude/claude-opus-5-5/medium'

# The harness and the model switch; an explicit --effort is the caller's and
# stays, so the launch runs (and says) claude/claude-opus-5-5/high.
rm -f "$fixture_claude_log" "$fixture_agy_log"
fixture_agy_usage=$(printf 'Gemini Models\tWeekly Limit Remaining\t0%%\t2026-12-12T21:54:19Z\nClaude and GPT models\tWeekly Limit Remaining\t100%%\t1970-01-01T00:00:00Z\n')
fixture_agy_usage_fail=
run_subagent launch --stage write --item changelog --effort high <<'BRIEF'
Write the changelog.
BRIEF
expect_status 0
expect_stderr_contains 'falling back to claude/claude-opus-5-5/high'
expect_claude_option --model claude-opus-5-5
expect_claude_option --effort high

rm -rf "$fixture_tmp"

# --- an explicit --harness or --model never falls back silently ------------

new_fixture
fixture_agy_usage=$(printf 'Gemini Models\tWeekly Limit Remaining\t0%%\t2026-12-12T21:54:19Z\nClaude and GPT models\tWeekly Limit Remaining\t100%%\t1970-01-01T00:00:00Z\n')
run_subagent launch --stage write --item changelog --harness agy <<'BRIEF'
Write the changelog.
BRIEF
expect_nonzero
expect_stderr_contains 'harness preflight failed: agy quota exhausted'
expect_stderr_contains 'chosen on the command line, not replaced by the fallback'
expect_no_rex_command

# --model is a choice of the harness's model too, so it refuses as well.
rm -f "$fixture_claude_log"
run_subagent launch --stage write --item changelog --model gemini-4-neon-high <<'BRIEF'
Write the changelog.
BRIEF
expect_nonzero
expect_stderr_contains 'harness preflight failed: agy quota exhausted'
checks=$((checks + 1))
[ ! -s "$fixture_claude_log" ] || fail "a refused launch still fell back:
$(cat "$fixture_claude_log")"

# --model with a role name only loads the profile the Stage already had: it is
# no model of the caller's own, so the profile's fallback still applies.
rm -f "$fixture_claude_log"
run_subagent launch --stage write --item changelog --model writer <<'BRIEF'
Write the changelog.
BRIEF
expect_status 0
expect_stderr_contains 'falling back to claude/claude-opus-5-5/medium'
expect_claude_option --model claude-opus-5-5
expect_not_contains 'chosen on the command line'

rm -rf "$fixture_tmp"

# --- a fallback is recorded on the launch line and in the Ledger -----------

# A Manager that reads only launch's stdout has to see the switch, and the
# Ledger keeps the dated record its `## Operations` section is for.
new_fixture
fixture_agy_usage=$(printf 'Gemini Models\tWeekly Limit Remaining\t0%%\t2026-12-12T21:54:19Z\nClaude and GPT models\tWeekly Limit Remaining\t100%%\t1970-01-01T00:00:00Z\n')
run_subagent launch --stage write --item changelog <<'BRIEF'
Write the changelog.
BRIEF
expect_status 0
checks=$((checks + 1))
printf '%s' "$output" | python3 -c '
import json, sys
want = {
    "from": "agy/gemini-4-neon-medium/medium",
    "to": "claude/claude-opus-5-5/medium",
    "reason": "agy quota exhausted: Gemini Models Weekly Limit Remaining",
}
got = json.load(sys.stdin).get("fallback")
sys.exit(0 if got == want else 1)' ||
    fail "the launch line does not record the fallback; got:
$output"
checks=$((checks + 1))
operations=$(awk '/^## Operations$/{inside = 1; next} /^## /{inside = 0} inside' \
    "$fixture_repo/.agents/ledger.md" 2>/dev/null || true)
case "$operations" in
    *"- $(date +%Y-%m-%d): changelog write fell back from agy/gemini-4-neon-medium/medium to claude/claude-opus-5-5/medium: agy quota exhausted: Gemini Models Weekly Limit Remaining"*) ;;
    *) fail "the Ledger's Operations section does not carry the switch; got:
$operations" ;;
esac

# A launch that switches nothing says nothing: no field, no Operations line.
fixture_agy_usage=
run_subagent launch --stage write --item changelog2 <<'BRIEF'
Write the follow-up.
BRIEF
expect_status 0
expect_not_contains '"fallback"'
checks=$((checks + 1))
operations=$(awk '/^## Operations$/{inside = 1; next} /^## /{inside = 0} inside' \
    "$fixture_repo/.agents/ledger.md" 2>/dev/null || true)
fell_backs=$(printf '%s\n' "$operations" | grep -c 'fell back' || true)
[ "$fell_backs" -eq 1 ] || fail "the second launch recorded a fallback that did not happen; got:
$operations"

rm -rf "$fixture_tmp"

# --- wait exits on inbox, exited, idle, and fails if exited without report --

new_fixture
run_subagent launch --stage build --item watch <<'BRIEF'
Build watch.
BRIEF
expect_status 0
watch_name=$(printf '%s' "$output" | python3 -c 'import json, sys; print(json.load(sys.stdin)["name"])')
watch_report=$(printf '%s' "$output" | python3 -c 'import json, sys; print(json.load(sys.stdin)["report"])')

# 1. Unknown window fails.
run_subagent wait win-unknown </dev/null
expect_nonzero
expect_stderr_contains 'unknown window'

# 2. Exited without writing report fails.
fixture_exited=blk-1
run_subagent wait win-1 </dev/null
expect_nonzero
expect_stderr_contains 'exited without writing report'

# 3. Report exists + exited -> reason: exited.
printf 'Summary\n' > "$watch_report"
run_subagent wait win-1 </dev/null
expect_status 0
expect_contains '"window":"win-1"'
expect_contains "\"name\":\"$watch_name\""
expect_contains "\"report\":\"$watch_report\""
expect_contains '"reason":"exited"'
# "line" belongs to a harness error only, not to every result.
expect_not_contains '"line":'

# 4. Report exists + inbox complete message -> reason: inbox.
fixture_exited=
fixture_inbox="{\"messages\":[{\"from\":\"recado://local/$watch_name\",\"kind\":\"complete\",\"meta\":{\"report\":\"$watch_report\"}}]}"
run_subagent wait win-1 </dev/null
expect_status 0
expect_contains '"reason":"inbox"'

# 5. Report exists + agent idle for N seconds -> reason: idle.
fixture_inbox=
fixture_agents="{\"agents\":[{\"name\":\"$watch_name\",\"address\":\"recado://local/$watch_name\",\"state\":\"idle\"}]}"
run_subagent wait win-1 --idle-seconds 1 </dev/null
expect_status 0
expect_contains '"reason":"idle"'

rm -rf "$fixture_tmp"

# --- wait returns early when the window shows a harness error --------------

new_fixture
run_subagent launch --stage build --item watch <<'BRIEF'
Build watch.
BRIEF
expect_status 0
watch_name=$(printf '%s' "$output" | python3 -c 'import json, sys; print(json.load(sys.stdin)["name"])')
ledger_file="$fixture_repo/.agents/ledger.md"

# The agy quota error the Retro hit, on the window's final screen: wait says so
# now and marks the row stalled, instead of waiting out the idle timeout.
fixture_capture=$(printf 'Gemini Models\n\nquota has been exceeded. Please try again later.\n')
run_subagent wait win-1 </dev/null
expect_status 0
expect_contains '"reason":"harness-error"'
expect_contains '"line":"quota has been exceeded. Please try again later."'
expect_contains "\"name\":\"$watch_name\""
expect_file_contains "$ledger_file" ledger stalled

# Claude's folder-trust prompt is the same kind of stuck window.
fixture_capture=$(printf 'Do you trust this folder?\n 1. Yes, proceed\n 2. No, exit\n')
run_subagent wait win-1 </dev/null
expect_status 0
expect_contains '"reason":"harness-error"'
expect_contains '"line":"Do you trust this folder?"'

# A test name and a grep hit that contain a pattern word are ordinary work,
# not a harness error: the window is busy, so wait keeps polling (Finding 1).
rm -f "$fixture_log.calls"
fixture_capture=$(printf 'PASS test_retries_when_rate_limited\nPASS test_api_error_mapping (API Error 500 fixture)\nRunning 40 more tests...\n')
fixture_alive_polls=3
run_subagent wait win-1 </dev/null
expect_nonzero
expect_not_contains 'harness-error'
expect_stderr_contains 'exited without writing report'
checks=$((checks + 1))
[ "$(cat "$fixture_log.calls")" -ge 4 ] ||
    fail "wait stopped at the first screen instead of polling: $(cat "$fixture_log.calls") block calls"

rm -f "$fixture_log.calls"
fixture_capture=$(printf 'grep -n overloaded src/\nsrc/fn.ts:12: function is overloaded\nthinking...\n')
fixture_alive_polls=2
run_subagent wait win-1 </dev/null
expect_nonzero
expect_not_contains 'harness-error'
expect_stderr_contains 'exited without writing report'

# A harness's own framed error is still caught: Claude reports a provider
# failure as an API Error line.
fixture_alive_polls=
fixture_capture=$(printf 'Working...\nAPI Error: 529 {"type":"error","error":{"type":"overloaded_error"}}\n')
run_subagent wait win-1 </dev/null
expect_status 0
expect_contains '"reason":"harness-error"'
expect_contains '"line":"API Error: 529'

# A screen of ordinary work is not a harness error: the same wait still ends
# the way it did before, for an agent that exited without a report.
fixture_capture=$(printf 'Reading agents/skills/subagents/scripts/subagent\n1500 lines\nbuilding the payload\n')
fixture_exited=blk-1
run_subagent wait win-1 </dev/null
expect_nonzero
expect_stderr_contains 'exited without writing report'

# A line that scrolled off the final screen is not one either: only the last
# lines of the visible screen are matched.
fixture_capture=$(printf 'quota exceeded\n%s\nreading\n' "$(printf 'line %s\n' $(seq 1 30))")
run_subagent wait win-1 </dev/null
expect_nonzero
expect_stderr_contains 'exited without writing report'

rm -rf "$fixture_tmp"

# --- REX_BLOCK session resolution via rex whoami --json ---------------------


# 1. Launch fails before opening a window when REX_BLOCK is unset.
new_fixture
fixture_rex_block=
run_subagent launch --stage build --item rex-block-missing <<'BRIEF'
Missing REX_BLOCK.
BRIEF
expect_nonzero
expect_stderr_contains 'REX_BLOCK'
checks=$((checks + 1))
if [ -f "$fixture_log" ]; then
    fail "rex should not be called when REX_BLOCK is unset; log:
$(cat "$fixture_log")"
fi
rm -rf "$fixture_tmp"

# 2. Launch fails before opening a window when rex whoami --json fails or omits session_id.
new_fixture
fixture_whoami_fail=1
run_subagent launch --stage build --item rex-whoami-fail <<'BRIEF'
whoami fails.
BRIEF
expect_nonzero
expect_stderr_contains 'rex whoami'
checks=$((checks + 1))
case "$(cat "$fixture_log" 2>/dev/null || true)" in
    *window*) fail "rex window new should not be called when whoami fails" ;;
esac
rm -rf "$fixture_tmp"

new_fixture
fixture_whoami='{"block_id":"block:test"}'
run_subagent launch --stage build --item rex-whoami-no-session <<'BRIEF'
whoami omits session_id.
BRIEF
expect_nonzero
expect_stderr_contains 'session_id'
checks=$((checks + 1))
case "$(cat "$fixture_log" 2>/dev/null || true)" in
    *window*) fail "rex window new should not be called when whoami omits session_id" ;;
esac
rm -rf "$fixture_tmp"

# --- ledger: launch, wait, close, and ledger CLI own Work Item rows ---------

new_fixture
ledger_file="$fixture_repo/.agents/ledger.md"
mkdir -p "$fixture_repo/.agents"
cat > "$ledger_file" <<'LEDGER'
# Ledger

Goal: Ship the widget cleanly.

## Open questions to user

- none

## Decisions

- keep the existing API (user, 2026-11-25).
LEDGER

worktree="$fixture_tmp/wt-widget"
# A worktree is its own start directory, and launch preflights nothing for
# Claude, so it needs no trust record of its own.
git -C "$fixture_repo" worktree add -q "$worktree" -b feat-widget

# 1. Build launch creates the Work Items table and row while preserving Goal/Decisions.
run_subagent launch --stage build --item widget --cwd "$worktree" <<'BRIEF'
Build widget.
BRIEF
expect_status 0
w1_name=$(printf '%s' "$output" | python3 -c 'import json, sys; print(json.load(sys.stdin)["name"])')
w1_report=$(printf '%s' "$output" | python3 -c 'import json, sys; print(json.load(sys.stdin)["report"])')
expect_file_contains "$ledger_file" "ledger" "Goal: Ship the widget cleanly."
expect_file_contains "$ledger_file" "ledger" "## Decisions"
expect_file_contains "$ledger_file" "ledger" "keep the existing API"
expect_file_contains "$ledger_file" "ledger" "| widget"
expect_file_contains "$ledger_file" "ledger" "| build"
expect_file_contains "$ledger_file" "ledger" "| running"
expect_file_contains "$ledger_file" "ledger" "$w1_name win-1"
expect_file_contains "$ledger_file" "ledger" "$worktree (feat-widget)"

# 2. Ad-hoc launch (no --stage) does not add a row to the Ledger.
run_subagent launch --item adhoc-check <<'BRIEF'
Ad-hoc check.
BRIEF
expect_status 0
expect_file_not_contains "$ledger_file" "ledger" "adhoc-check"

# 3. wait updates Status to reported / stalled / exited.
printf 'Summary\n' > "$w1_report"
fixture_inbox="{\"messages\":[{\"from\":\"recado://local/$w1_name\",\"kind\":\"complete\",\"meta\":{\"report\":\"$w1_report\"}}]}"
run_subagent wait win-1 </dev/null
expect_status 0
expect_file_contains "$ledger_file" "ledger" "reported; see .agents/reports/widget-build.md"

fixture_inbox=
fixture_agents="{\"agents\":[{\"name\":\"$w1_name\",\"address\":\"recado://local/$w1_name\",\"state\":\"idle\"}]}"
run_subagent wait win-1 --idle-seconds 1 </dev/null
expect_status 0
expect_file_contains "$ledger_file" "ledger" "stalled; see .agents/reports/widget-build.md"

fixture_agents=
fixture_exited=blk-1
run_subagent wait win-1 </dev/null
expect_status 0
expect_file_contains "$ledger_file" "ledger" "exited; see .agents/reports/widget-build.md"
fixture_exited=

# 4. Manager marks accepted via `subagent ledger`, then closes build window -> Subagent becomes '-'
#    and the finished row moves to the archive.
archive_file="$fixture_repo/.agents/ledger-archive.md"
run_subagent ledger --cwd "$worktree" widget accepted "Verdict VERIFIED" </dev/null
expect_status 0
expect_file_contains "$ledger_file" "ledger" "accepted; Verdict VERIFIED"

run_subagent close win-1 </dev/null
expect_status 0
expect_file_not_contains "$ledger_file" "ledger" "| widget"
checks=$((checks + 1))
python3 - "$archive_file" <<'PY' || fail "close did not archive the row with its Subagent cell cleared to '-'"
import sys
for line in open(sys.argv[1]):
    if line.startswith("| widget"):
        cells = [c.strip() for c in line.strip().strip("|").split("|")]
        assert cells[1] == "build", cells
        assert cells[2] == "accepted; Verdict VERIFIED", cells
        assert cells[3] == "-", cells
        sys.exit(0)
sys.exit(1)
PY

# 5. Parallel review axes append to the same item's Subagent cell; close removes only its own window.
run_subagent launch --stage review --axis spec --item widget --cwd "$worktree" <<'BRIEF'
Spec review.
BRIEF
expect_status 0
r1_name=$(printf '%s' "$output" | python3 -c 'import json, sys; print(json.load(sys.stdin)["name"])')
r1_win=$(printf '%s' "$output" | python3 -c 'import json, sys; print(json.load(sys.stdin)["window"])')

run_subagent launch --stage review --axis break --item widget --cwd "$worktree" <<'BRIEF'
Break review.
BRIEF
expect_status 0
r2_name=$(printf '%s' "$output" | python3 -c 'import json, sys; print(json.load(sys.stdin)["name"])')
r2_win=$(printf '%s' "$output" | python3 -c 'import json, sys; print(json.load(sys.stdin)["window"])')

expect_file_contains "$ledger_file" "ledger" "$r1_name $r1_win (spec); $r2_name $r2_win (break)"

run_subagent close "$r1_win" </dev/null
expect_status 0
expect_file_not_contains "$ledger_file" "ledger" "$r1_win"
expect_file_contains "$ledger_file" "ledger" "$r2_name $r2_win (break)"

run_subagent close "$r2_win" </dev/null
expect_status 0
expect_file_not_contains "$ledger_file" "ledger" "$r2_win"

# 6. Manager marks merged via `subagent ledger`: the row, with no open Subagent, moves to the
#    archive (and tests creating a missing row + validation).
run_subagent ledger widget merged "PR #99" </dev/null
expect_status 0
expect_file_contains "$archive_file" "archive" "merged; PR #99"
expect_file_not_contains "$ledger_file" "ledger" "| widget"

run_subagent ledger --stage build other "sent back" "missing test" </dev/null
expect_status 0
expect_file_contains "$ledger_file" "ledger" "| other"
expect_file_contains "$ledger_file" "ledger" "sent back; missing test"

run_subagent ledger only-item </dev/null
expect_nonzero
expect_stderr_contains "ledger needs ITEM and STATUS"

# 7. Ledger file is created automatically when missing on Stage launch.
rm -f "$ledger_file"
run_subagent launch --stage write --item docs <<'BRIEF'
Write docs.
BRIEF
expect_status 0
expect_file_contains "$ledger_file" "ledger" "# Ledger"
expect_file_contains "$ledger_file" "ledger" "| docs"
expect_file_contains "$ledger_file" "ledger" "| write"
expect_file_contains "$ledger_file" "ledger" "| running"

rm -rf "$fixture_tmp"

# --- ledger: --add/--remove keep one blank line around a section's bullets ----

new_fixture
ledger_file="$fixture_repo/.agents/ledger.md"
mkdir -p "$fixture_repo/.agents"
# The blank lines that asked-and-answered questions used to leave behind.
cat > "$ledger_file" <<'LEDGER'
# Ledger

Goal: Ship the widget cleanly.

## Open questions to user




## Decisions

- keep the existing API (user, 2026-11-25).

## Operations

- 2026-11-25: staging flushes nightly.
LEDGER

run_subagent ledger --add questions "first?" </dev/null
expect_status 0
run_subagent ledger --remove questions "first" </dev/null
expect_status 0
run_subagent ledger --add questions "second?" </dev/null
expect_status 0
run_subagent ledger --add questions "third?" </dev/null
expect_status 0
run_subagent ledger --remove questions "second" </dev/null
expect_status 0
run_subagent ledger --remove operations "flushes" </dev/null
expect_status 0

checks=$((checks + 1))
expected='# Ledger

Goal: Ship the widget cleanly.

## Open questions to user

- third?

## Decisions

- keep the existing API (user, 2026-11-25).

## Operations'
[ "$(cat "$ledger_file")" = "$expected" ] ||
    fail "ledger --add/--remove left stray blank lines:
$(cat "$ledger_file")"

rm -rf "$fixture_tmp"

# --- ledger --show prints Goal, table, open questions, and live Decisions ---

new_fixture
ledger_file="$fixture_repo/.agents/ledger.md"
mkdir -p "$fixture_repo/.agents"
# A live item (widget) and a Decision tagged with one that already archived
# (gone) sit in the same file: --show keeps the first and drops the second.
cat > "$ledger_file" <<'LEDGER'
# Ledger

Goal: Ship the widget cleanly.

| Item   | Stage | Status  | Subagent      | Worktree  |
| ------ | ----- | ------- | ------------- | --------- |
| widget | build | running | build-7 win-1 | wt-widget |

## Open questions to user

- which store backend?

## Decisions

- keep the existing API (user, 2026-11-25).
- [widget] widget uses sqlite (build, 2026-11-25).
- [gone] gone item picked postgres (build, 2026-11-25).

## Operations

- 2026-11-25: staging flushes nightly.
LEDGER

run_subagent ledger --show </dev/null
expect_status 0
expect_contains 'Goal: Ship the widget cleanly.'
expect_contains '| widget'
expect_contains 'which store backend?'
expect_contains 'keep the existing API'
expect_contains '[widget] widget uses sqlite'
expect_not_contains '[gone]'
expect_not_contains 'staging flushes nightly'

# The compact view is a view only: the file still holds everything, and a
# stray ITEM is refused rather than quietly ignored.
expect_file_contains "$ledger_file" ledger '[gone] gone item picked postgres'
expect_file_contains "$ledger_file" ledger 'staging flushes nightly'
run_subagent ledger --show widget </dev/null
expect_nonzero
expect_stderr_contains 'ledger: --show takes no other argument'

rm -rf "$fixture_tmp"

# --- wait counts the report's Environment problems lines -------------------

new_fixture
run_subagent launch --stage build --item env <<'BRIEF'
Build env.
BRIEF
expect_status 0
env_name=$(printf '%s' "$output" | python3 -c 'import json, sys; print(json.load(sys.stdin)["name"])')
env_report=$(printf '%s' "$output" | python3 -c 'import json, sys; print(json.load(sys.stdin)["report"])')
fixture_inbox="{\"messages\":[{\"from\":\"recado://local/$env_name\",\"kind\":\"complete\",\"meta\":{\"report\":\"$env_report\"}}]}"

# 1. Every non-empty line under the heading counts, and only that section's:
#    the Choices made bullet after it is not an environment problem.
cat > "$env_report" <<'REPORT'
# env build report

Verdict: done.

## Environment problems

`bun install` timed out after 300s: exit 124.
rex window new failed: daemon unreachable.

## Choices made

- counted the counter itself.
REPORT
run_subagent wait win-1 </dev/null
expect_status 0
expect_contains '"env_problems":2'

# 2. "none" under the heading counts 0.
printf 'Verdict: done.\n\n## Environment problems\n\nnone\n' > "$env_report"
run_subagent wait win-1 </dev/null
expect_status 0
expect_contains '"env_problems":0'

# 3. A report without the heading counts 0.
printf 'Verdict: done.\n\n## Pre-existing\n\n- flaky fixture.\n' > "$env_report"
run_subagent wait win-1 </dev/null
expect_status 0
expect_contains '"env_problems":0'

# 4. "No problems" variants count 0, in the punctuation, emphasis, fencing and
#    casing people actually write them; a real problem line still counts 1.
env_count_is() { # env_count_is EXPECTED REPORT_TEXT
    printf 'Verdict: done.\n\n## Environment problems\n\n%s\n' "$2" > "$env_report"
    run_subagent wait win-1 </dev/null
    checks=$((checks + 1))
    case "$output" in
        *"\"env_problems\":$1"*) ;;
        *) fail "expected $1 environment problems for '$2'; got:
$output" ;;
    esac
}

env_count_is 0 'none.'
env_count_is 0 'None found.'
env_count_is 0 '_none_'
env_count_is 0 'no problems'
env_count_is 0 '- none'
env_count_is 0 '- None'
env_count_is 0 '```
none
```'
env_count_is 1 'bun install timed out after 300s: exit 124.'

# 5. A CRLF report and a heading on the last line count 0 too.
printf 'Verdict: done.\r\n\r\n## Environment problems\r\n\r\n- none\r\n' > "$env_report"
run_subagent wait win-1 </dev/null
expect_status 0
expect_contains '"env_problems":0'
printf 'Verdict: done.\n\n## Environment problems\n' > "$env_report"
run_subagent wait win-1 </dev/null
expect_status 0
expect_contains '"env_problems":0'

rm -rf "$fixture_tmp"

if [ "$failures" -gt 0 ]; then
    printf '\n%s of %s checks failed\n' "$failures" "$checks"
    exit 1
fi

printf 'ok - %s checks\n' "$checks"
