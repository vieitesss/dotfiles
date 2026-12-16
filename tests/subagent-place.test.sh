#!/usr/bin/env bash
# Fixture tests for agents/skills/subagents/scripts/subagent-place.
#
# Usage: ./tests/subagent-place.test.sh
#
# Every case runs Placement with a throwaway HOME and state dir, fake sysctl,
# vm_stat, ps, rex and ssh on PATH, and fake Linux /proc and thermal readings
# for the remote rpi over the stub ssh. Nothing touches the network.

set -eu

repo_root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd -P)
place_src="$repo_root/agents/skills/subagents/scripts/subagent-place"

if [ -x /bin/bash ]; then
    place_bash=/bin/bash
else
    place_bash=bash
fi

failures=0
checks=0

new_fixture() {
    fixture_tmp=$(CDPATH='' cd "$(mktemp -d "${TMPDIR:-/tmp}/subagent-place-test.XXXXXX")" && pwd -P)
    fixture_home="$fixture_tmp/home"
    fixture_bin="$fixture_tmp/bin"
    fixture_remote_bin="$fixture_tmp/remote-bin"
    fixture_remote_home="$fixture_tmp/remote-home"
    fixture_state="$fixture_tmp/state"
    fixture_root="$fixture_tmp/root"
    fixture_ssh_log="$fixture_tmp/ssh.log"
    fixture_rex_map="$fixture_tmp/rex-map"
    fixture_rex_log="$fixture_tmp/rex-block.log"
    fixture_stderr="$fixture_tmp/stderr"

    mkdir -p "$fixture_home/.config/recado" "$fixture_bin" "$fixture_remote_bin" \
        "$fixture_remote_home" "$fixture_root/proc" \
        "$fixture_root/sys/class/thermal/thermal_zone0" "$fixture_tmp/tmp"
    cat > "$fixture_home/.config/recado/machines.toml" <<'TOML'
[machines.rpi]
kind = "ssh"
target = "vieitesrpi"
TOML
    : > "$fixture_rex_map"
    : > "$fixture_rex_log"

    t_local_cores=8
    t_local_load=0.40
    t_local_memsize=8589934592
    t_vm_free=200000
    t_vm_inactive=200000
    t_vm_speculative=58752
    t_rpi_cores=4
    t_rpi_load=0.10
    t_rpi_avail_kb=6815744
    t_rpi_temp=47000
    t_ps_local=
    t_ps_remote=
    t_ssh_fail_target=
    t_rex_fail_host=

    cat > "$fixture_bin/rex" <<'STUB'
#!/usr/bin/env bash
set -eu
rex_host=local
while [ "$#" -gt 0 ]; do
    case $1 in
        -S) rex_host=$2; shift 2 ;;
        --autostart=false) shift ;;
        *) break ;;
    esac
done
if [ -n "${REX_STUB_FAIL_HOST:-}" ] && [ "$rex_host" = "$REX_STUB_FAIL_HOST" ]; then
    exit 2
fi
if [ "${1-}" = block ] && [ "${2-}" = call ]; then
    shift 2
    block=
    while [ "$#" -gt 0 ]; do
        case $1 in
            -b) block=$2; shift 2 ;;
            *) shift ;;
        esac
    done
    pid=$(awk -v b="$block" '$1 == b { print $2; exit }' "${REX_STUB_MAP_FILE:-/dev/null}" 2>/dev/null || true)
    [ -n "$pid" ] || pid=999999
    [ -z "${REX_STUB_BLOCK_LOG:-}" ] || printf '%s\n' "$block" >> "$REX_STUB_BLOCK_LOG"
    case " ${REX_STUB_EXITED:-} " in
        *" $block "*) last=0 ;;
        *) last=null ;;
    esac
    printf '{"last_exit":%s,"child":{"pid":%s}}\n' "$last" "$pid"
    exit 0
fi
exit 1
STUB

    # ssh stub: runs the remote probe locally in an isolated remote HOME and
    # with the remote-bin PATH first, so the probe sees fake Linux readings.
    cat > "$fixture_bin/ssh" <<'STUB'
#!/usr/bin/env bash
set -eu
[ -z "${SSH_STUB_LOG:-}" ] || printf 'SSH %s\n' "$*" >> "$SSH_STUB_LOG"
while [ "$#" -gt 0 ]; do
    case $1 in
        -o) shift 2 ;;
        *) break ;;
    esac
done
[ "$#" -ge 2 ] || exit 1
target=$1
remote_cmd=$2
if [ -n "${SSH_STUB_FAIL_TARGET:-}" ] && [ "$target" = "$SSH_STUB_FAIL_TARGET" ]; then
    printf 'ssh: connect to host %s port 22: Connection refused\n' "$target" >&2
    exit 255
fi
: "${SSH_STUB_HOME:?SSH_STUB_HOME is not set}"
mkdir -p "$SSH_STUB_HOME"
HOME=$SSH_STUB_HOME
export HOME
PATH="$SSH_STUB_REMOTE_BIN:$PATH"
export PATH
exec /bin/sh -c "$remote_cmd"
STUB

    cat > "$fixture_remote_bin/uname" <<'STUB'
#!/usr/bin/env bash
printf 'Linux\n'
STUB
    cat > "$fixture_remote_bin/nproc" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "${NPROC_STUB:-4}"
STUB

    cat > "$fixture_bin/sysctl" <<'STUB'
#!/usr/bin/env bash
set -eu
[ "${1-}" = -n ] || exit 1
case ${2-} in
    hw.ncpu) printf '%s\n' "${SYSCTL_NCPU:-8}" ;;
    vm.loadavg) printf '{ %s 1.00 1.00 }\n' "${SYSCTL_LOAD1:-0.40}" ;;
    hw.memsize) printf '%s\n' "${SYSCTL_MEMSIZE:-8589934592}" ;;
    *) exit 1 ;;
esac
STUB

    cat > "$fixture_bin/vm_stat" <<'STUB'
#!/usr/bin/env bash
set -eu
printf 'Mach Virtual Memory Statistics: (page size of %s bytes)\n' "${VM_STAT_PAGE_SIZE:-16384}"
printf 'Pages free:                               %s.\n' "${VM_STAT_FREE:-200000}"
printf 'Pages inactive:                           %s.\n' "${VM_STAT_INACTIVE:-200000}"
printf 'Pages speculative:                        %s.\n' "${VM_STAT_SPECULATIVE:-58752}"
printf 'Pages wired down:                         0.\n'
STUB

    cat > "$fixture_bin/ps" <<'STUB'
#!/usr/bin/env bash
set -eu
if [ "${1-}" = -axo ]; then
    case ${2-} in
        *sess*) printf '%s\n' "${PS_STUB_TABLE_SESS:-}" ;;
        *) printf '%s\n' "${PS_STUB_TABLE:-}" ;;
    esac
    exit 0
fi
exec /bin/ps "$@"
STUB

    # These deliberately disagree with the /proc fixture: the Linux probe must
    # read /proc/loadavg and /proc/meminfo, not uptime or free.
    cat > "$fixture_bin/uptime" <<'STUB'
#!/usr/bin/env bash
printf ' 00:00:00 up 1 day,  1 user,  load average: 9.99, 9.99, 9.99\n'
STUB
    cat > "$fixture_bin/free" <<'STUB'
#!/usr/bin/env bash
printf '              total        used        free      shared  buff/cache   available\n'
printf 'Mem:             100           0         100           0           0           0\n'
STUB

    chmod +x "$fixture_bin/rex" "$fixture_bin/ssh" "$fixture_bin/sysctl" \
        "$fixture_bin/vm_stat" "$fixture_bin/ps" "$fixture_bin/uptime" \
        "$fixture_bin/free" "$fixture_remote_bin/uname" "$fixture_remote_bin/nproc"
}

sync_rpi_fixture() {
    printf 'MemTotal:       8388608 kB\nMemAvailable:   %s kB\n' \
        "$t_rpi_avail_kb" > "$fixture_root/proc/meminfo"
    printf '%s 0.00 0.00 1/100 12345\n' "$t_rpi_load" > "$fixture_root/proc/loadavg"
    if [ -n "${t_rpi_temp:-}" ]; then
        printf '%s\n' "$t_rpi_temp" > "$fixture_root/sys/class/thermal/thermal_zone0/temp"
    else
        rm -f "$fixture_root/sys/class/thermal/thermal_zone0/temp"
    fi
}

write_record() { # write_record WINDOW BLOCK NAME HOST [MTIME_TOUCH]
    mkdir -p "$fixture_state/subagent/windows"
    record_file="$fixture_state/subagent/windows/$1"
    printf '%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n' \
        "$fixture_tmp" "$2" "$3" build widget recado://local/manager \
        "$fixture_tmp/report.md" "$1" "$4" "" > "$record_file"
    if [ -n "${5-}" ]; then
        touch -t "$5" "$record_file"
    fi
}

add_rex() { # add_rex BLOCK PID: the rex stub's child pid for BLOCK
    printf '%s %s\n' "$1" "$2" >> "$fixture_rex_map"
}

run_place() {
    sync_rpi_fixture
    set +e
    output=$(
        cd "$fixture_tmp" || exit 1
        env -u CI -u XDG_CONFIG_HOME -u XDG_STATE_HOME \
            HOME="$fixture_home" \
            XDG_STATE_HOME="$fixture_state" \
            PATH="$fixture_bin:$PATH" \
            BASH_ENV=/dev/null ENV=/dev/null \
            TMPDIR="$fixture_tmp/tmp" \
            SSH_STUB_LOG="$fixture_ssh_log" \
            SSH_STUB_HOME="$fixture_remote_home" \
            SSH_STUB_REMOTE_BIN="$fixture_remote_bin" \
            SSH_STUB_FAIL_TARGET="$t_ssh_fail_target" \
            REX_STUB_MAP_FILE="$fixture_rex_map" \
            REX_STUB_BLOCK_LOG="$fixture_rex_log" \
            REX_STUB_FAIL_HOST="$t_rex_fail_host" \
            PS_STUB_TABLE="$t_ps_local" \
            PS_STUB_TABLE_SESS="$t_ps_remote" \
            SYSCTL_NCPU="$t_local_cores" \
            SYSCTL_LOAD1="$t_local_load" \
            SYSCTL_MEMSIZE="$t_local_memsize" \
            VM_STAT_FREE="$t_vm_free" \
            VM_STAT_INACTIVE="$t_vm_inactive" \
            VM_STAT_SPECULATIVE="$t_vm_speculative" \
            NPROC_STUB="$t_rpi_cores" \
            SUBAGENT_PLACE_ROOT="$fixture_root" \
            "$place_bash" "$place_src" "$@" 2>"$fixture_stderr"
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
$output
$error"
}

expect_contains() {
    checks=$((checks + 1))
    case "$output" in
        *"$1"*) ;;
        *) fail "expected stdout to contain '$1'; got:
$output" ;;
    esac
}

expect_last_starts() { # expect_last_starts PREFIX: the final line starts with PREFIX
    checks=$((checks + 1))
    last_line=$(printf '%s\n' "$output" | tail -n 1)
    case "$last_line" in
        "$1"*) ;;
        *) fail "expected the last line to start with '$1'; got:
$last_line" ;;
    esac
}

expect_line_contains() { # expect_line_contains HOST NEEDLE: that Host's output row
    checks=$((checks + 1))
    row=$(printf '%s\n' "$output" | grep "^$1 " | head -n 1 || true)
    case "$row" in
        *"$2"*) ;;
        *) fail "expected the '$1' line to contain '$2'; got:
$row" ;;
    esac
}

expect_wait_contains() {
    expect_last_starts 'wait:'
    checks=$((checks + 1))
    case "$last_line" in
        *"$1"*) ;;
        *) fail "expected the wait reason to contain '$1'; got:
$last_line" ;;
    esac
}

# --- per-core load rule, including the +1 recent-launch charge --------------

new_fixture
t_ssh_fail_target=vieitesrpi
t_local_load=5.2
write_record win-local b-local subagent-build-local local 202001010000
add_rex b-local 100
t_ps_local='100 1 100 122880'
run_place
expect_status 0
expect_last_starts 'local:'
expect_line_contains local 'load=5.2/8'
expect_line_contains local 'open=1'

# The same host with a launch in the last 2 minutes gets the +1 charge and
# fails the per-core load rule.
new_fixture
t_ssh_fail_target=vieitesrpi
t_local_load=5.2
write_record win-local b-local subagent-build-local local
add_rex b-local 100
t_ps_local='100 1 100 122880'
run_place
expect_nonzero
expect_line_contains local 'load=5.2/8'
expect_wait_contains 'load 0.775 > 0.75'

# At exactly 0.75 the rule still allows the Host.
new_fixture
t_ssh_fail_target=vieitesrpi
t_local_load=5.0
write_record win-local b-local subagent-build-local local
add_rex b-local 100
t_ps_local='100 1 100 122880'
run_place
expect_status 0
expect_last_starts 'local:'

# --- local probe receives bare block ids and counts their RSS --------------
new_fixture
t_ssh_fail_target=vieitesrpi
t_local_load=0.40
t_vm_free=200000
t_vm_inactive=0
t_vm_speculative=0
write_record win-local b-local subagent-build-local local 202001010000
add_rex b-local 100
t_ps_local='100 1 100 900000'
run_place
expect_status 0
expect_last_starts 'local:'
checks=$((checks + 1))
[ "$(sort -u "$fixture_rex_log")" = 'b-local' ] ||
    fail "local probe did not receive bare block id 'b-local'; got: $(sort -u "$fixture_rex_log")"
run_place --probe b-local
expect_status 0
checks=$((checks + 1))
case "$output" in
    *"rss_kb	b-local	900000"*) ;;
    *) fail "local probe did not report b-local's non-zero RSS; got:
$output" ;;
esac

# --- RAM rule: ADR 0010's rpi examples -------------------------------------

# 4 open, 2 mid-gate, 6.5 GB available on the rpi: it places.
new_fixture
t_local_load=7.0
t_rpi_avail_kb=6815744
write_record win-r1 b-idle1 subagent-r1 rpi 202001010000
write_record win-r2 b-idle2 subagent-r2 rpi 202001010000
write_record win-r3 b-mid1 subagent-r3 rpi 202001010000
write_record win-r4 b-mid2 subagent-r4 rpi 202001010000
add_rex b-idle1 200
add_rex b-idle2 202
add_rex b-mid1 100
add_rex b-mid2 102
t_ps_remote='100 1 100 100 122880
101 100 100 100 691200
102 1 102 102 122880
103 102 102 102 691200
200 1 200 200 122880
202 1 202 202 122880'
run_place
expect_status 0
expect_last_starts 'rpi:'
expect_line_contains rpi 'load=0.10/4'
expect_line_contains rpi 'open=4'
expect_line_contains rpi 'temp=47.0C'

# 5 idle with the same 6.5 GB available: it waits.
new_fixture
t_local_load=7.0
t_rpi_avail_kb=6815744
for n in 1 2 3 4 5; do
    write_record "win-r$n" "b-idle$n" "subagent-r$n" rpi 202001010000
    pid=$((100 + (n * 2)))
    add_rex "b-idle$n" "$pid"
    if [ "$n" -eq 1 ]; then
        t_ps_remote="$pid 1 $pid $pid 122880"
    else
        t_ps_remote="$t_ps_remote
$pid 1 $pid $pid 122880"
    fi
done
run_place
expect_nonzero
expect_last_starts 'wait:'
expect_line_contains rpi 'open=5'
expect_wait_contains 'memory'

# --- temperature cut-off ----------------------------------------------------

new_fixture
t_local_load=7.0
t_rpi_temp=74900
run_place
expect_status 0
expect_last_starts 'rpi:'
expect_line_contains rpi 'temp=74.9C'

new_fixture
t_local_load=7.0
t_rpi_temp=75000
run_place
expect_nonzero
expect_line_contains rpi 'temp=75.0C'
expect_wait_contains 'temperature 75.0C >= 75C'

# --- preferred-count ordering, local first ---------------------------------

# Both under their preferred count: local wins even with higher load per core.
new_fixture
t_local_load=4.0
t_rpi_load=0.10
run_place
expect_status 0
expect_last_starts 'local:'
expect_line_contains rpi 'reachable'

# Local past its preferred count leaves a preferred rpi to win.
new_fixture
write_record win-l1 b-l1 subagent-l1 local 202001010000
write_record win-l2 b-l2 subagent-l2 local 202001010000
write_record win-l3 b-l3 subagent-l3 local 202001010000
write_record win-l4 b-l4 subagent-l4 local 202001010000
write_record win-l5 b-l5 subagent-l5 local 202001010000
add_rex b-l1 100
add_rex b-l2 102
add_rex b-l3 104
add_rex b-l4 106
add_rex b-l5 108
t_ps_local='100 1 100 122880
102 1 102 122880
104 1 104 122880
106 1 106 122880
108 1 108 122880'
run_place
expect_status 0
expect_line_contains local 'open=5'
expect_line_contains rpi 'open=0'
expect_last_starts 'rpi:'

# --- an unreachable Host prints as unreachable and is never chosen ----------

new_fixture
t_local_load=7.0
t_ssh_fail_target=vieitesrpi
run_place
expect_nonzero
expect_line_contains rpi 'unreachable'
expect_last_starts 'wait:'

new_fixture
t_local_load=0.40
t_ssh_fail_target=vieitesrpi
run_place
expect_status 0
expect_line_contains rpi 'unreachable'
expect_last_starts 'local:'

# --- wait exits non-zero ----------------------------------------------------

new_fixture
t_ssh_fail_target=vieitesrpi
t_local_load=7.0
run_place
expect_nonzero
expect_last_starts 'wait:'

rm -rf "$fixture_tmp"

if [ "$failures" -gt 0 ]; then
    printf '\n%s of %s checks failed\n' "$failures" "$checks"
    exit 1
fi

printf 'ok - %s checks\n' "$checks"
