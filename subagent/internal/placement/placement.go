// Package placement measures local and remote Hosts and chooses where to place the next Subagent.
package placement

import (
	"context"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"subagent/internal/machines"
	"subagent/internal/placement/decide"
	"subagent/internal/proc"
	"subagent/internal/rex"
	"subagent/internal/state"
)

// Result holds the placement decision and per-host status lines.
type Result = decide.Result

const probeScript = `set -eu
probe_os=$(uname -s 2>/dev/null || true)
probe_root=${SUBAGENT_PLACE_ROOT:-}
probe_proc="$probe_root/proc"
probe_thermal="$probe_root/sys/class/thermal/thermal_zone0/temp"

printf 'os\t%s\n' "$probe_os"
printf 'self_pid\t%s\n' "$$"

case $probe_os in
    Linux)
        printf 'cores\t%s\n' "$(nproc 2>/dev/null || true)"
        printf '%s\n' '@@BEGIN loadavg@@'
        if [ -r "$probe_proc/loadavg" ]; then
            cat "$probe_proc/loadavg" 2>/dev/null || true
        fi
        printf '\n@@END loadavg@@\n'
        printf '%s\n' '@@BEGIN meminfo@@'
        if [ -r "$probe_proc/meminfo" ]; then
            cat "$probe_proc/meminfo" 2>/dev/null || true
        fi
        printf '\n@@END meminfo@@\n'
        printf '%s\n' '@@BEGIN temp@@'
        if [ -r "$probe_thermal" ]; then
            cat "$probe_thermal" 2>/dev/null || true
        fi
        printf '\n@@END temp@@\n'
        ;;
    Darwin)
        printf 'cores\t%s\n' "$(sysctl -n hw.ncpu 2>/dev/null || true)"
        printf '%s\n' '@@BEGIN loadavg@@'
        sysctl -n vm.loadavg 2>/dev/null || true
        printf '\n@@END loadavg@@\n'
        printf 'total_bytes\t%s\n' "$(sysctl -n hw.memsize 2>/dev/null || true)"
        printf '%s\n' '@@BEGIN vm_stat@@'
        if command -v vm_stat >/dev/null 2>&1; then
            vm_stat 2>/dev/null || true
        fi
        printf '\n@@END vm_stat@@\n'
        ;;
    *)
        exit 1
        ;;
esac

probe_rex=
if command -v rex >/dev/null 2>&1; then
    probe_rex=$(command -v rex)
elif [ -n "${REX_BIN_DIR:-}" ] && [ -x "$REX_BIN_DIR/rex" ]; then
    probe_rex="$REX_BIN_DIR/rex"
fi
if [ -n "$probe_rex" ] && [ "$#" -gt 0 ]; then
    printf '%s\n' '@@BEGIN ps@@'
    if [ "$probe_os" = Linux ]; then
        ps -axo pid=,ppid=,pgid=,sess=,rss= 2>/dev/null || true
    else
        ps -axo pid=,ppid=,pgid=,rss= 2>/dev/null || true
    fi
    printf '\n@@END ps@@\n'
    for probe_block in "$@"; do
        printf '@@BEGIN rex\t%s@@\n' "$probe_block"
        "$probe_rex" --autostart=false block call -b "$probe_block" process 2>/dev/null || true
        printf '\n@@END rex@@\n'
    done
fi
`

// Place probes the local Host and all configured SSH Hosts concurrently and returns
// the chosen Host (or a wait: reason) without writing to stdout or stderr.
func Place(ctx context.Context) (Result, error) {
	rexClient, err := rex.Find()
	if err != nil {
		return Result{}, err
	}

	records, err := state.DefaultStore().List()
	if err != nil {
		return Result{}, err
	}

	allHosts, err := machines.Load()
	if err != nil {
		return Result{}, err
	}

	targets := []machines.Host{{Name: "local", Kind: "local", Target: "local"}}
	for _, h := range allHosts {
		if h.Name == "local" {
			continue
		}
		if looked, ok := machines.Lookup(allHosts, h.Name); ok && looked.Kind == "ssh" {
			targets = append(targets, looked)
		}
	}

	decideRecords := make([]decide.Record, len(records))
	recordsByHost := make(map[string][]int)
	for i, rec := range records {
		host := rec.Host
		if host == "" {
			host = "local"
		}
		decideRecords[i] = decide.Record{
			Host:       host,
			Block:      rec.Block,
			LaunchTime: rec.LaunchTime,
		}
		recordsByHost[host] = append(recordsByHost[host], i)
	}

	measurements := make([]decide.HostMeasurement, len(targets))
	var wg sync.WaitGroup

	for i, host := range targets {
		wg.Add(1)
		go func(idx int, h machines.Host) {
			defer wg.Done()

			recIndices := recordsByHost[h.Name]
			statuses := make([]rex.AliveStatus, len(recIndices))
			if len(recIndices) > 0 {
				var aliveWG sync.WaitGroup
				server := ""
				if h.Name != "local" {
					server = h.Name
				}
				for j, recIdx := range recIndices {
					aliveWG.Add(1)
					go func(pos, rIdx int) {
						defer aliveWG.Done()
						statuses[pos] = rexClient.Alive(ctx, server, records[rIdx].Block)
					}(j, recIdx)
				}
				aliveWG.Wait()
			}

			var openBlocks []string
			seenBlocks := make(map[string]bool)
			var unknownIndices []int
			for j, recIdx := range recIndices {
				switch statuses[j] {
				case rex.StatusRunning:
					decideRecords[recIdx].Open = true
					b := records[recIdx].Block
					if b != "" && !seenBlocks[b] {
						seenBlocks[b] = true
						openBlocks = append(openBlocks, b)
					}
				case rex.StatusUnknown:
					unknownIndices = append(unknownIndices, recIdx)
				}
			}

			var raw []byte
			var probeErr error
			if h.Name == "local" {
				raw, probeErr = runLocalProbe(ctx, openBlocks)
			} else {
				raw, probeErr = runRemoteProbe(ctx, h, openBlocks)
			}

			if probeErr != nil {
				if h.Name != "local" {
					for _, recIdx := range unknownIndices {
						decideRecords[recIdx].Open = true
					}
				}
				measurements[idx] = decide.HostMeasurement{Name: h.Name, Reachable: false}
				return
			}

			m := parseProbeOutput(h.Name, string(raw))
			if !m.Reachable && h.Name != "local" {
				for _, recIdx := range unknownIndices {
					decideRecords[recIdx].Open = true
				}
			}
			measurements[idx] = m
		}(i, host)
	}

	wg.Wait()

	now := time.Now()
	return decide.Decide(now, measurements, decideRecords), nil
}

func runLocalProbe(ctx context.Context, blocks []string) ([]byte, error) {
	args := make([]string, 0, len(blocks)+2)
	args = append(args, "-s", "--")
	args = append(args, blocks...)
	cmd := exec.CommandContext(ctx, "sh", args...)
	cmd.Stdin = strings.NewReader(probeScript)
	return cmd.Output()
}

func runRemoteProbe(ctx context.Context, h machines.Host, blocks []string) ([]byte, error) {
	if !h.IsSSH() {
		return nil, exec.ErrNotFound
	}
	var remoteCmd strings.Builder
	remoteCmd.WriteString(`for d in "$HOME/.local/bin" "$HOME/.local/share/mise/shims"; do if [ -d "$d" ]; then PATH="$d:$PATH"; fi; done; export PATH; sh -s --`)
	for _, b := range blocks {
		remoteCmd.WriteByte(' ')
		remoteCmd.WriteString(shellQuote(b))
	}
	cmd := exec.CommandContext(
		ctx,
		"ssh",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=10",
		h.Target,
		remoteCmd.String(),
	)
	cmd.Stdin = strings.NewReader(probeScript)
	return cmd.Output()
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func parseProbeOutput(hostName, raw string) decide.HostMeasurement {
	unreachable := decide.HostMeasurement{Name: hostName, Reachable: false}

	scalars := make(map[string]string)
	sections := make(map[string]string)
	rexJSONs := make(map[string]string)

	var curKind, curKey string
	var curBuf strings.Builder

	for _, line := range strings.Split(raw, "\n") {
		if curKind != "" {
			if line == "@@END "+curKind+"@@" {
				if curKind == "rex" {
					rexJSONs[curKey] = curBuf.String()
				} else {
					sections[curKind] = curBuf.String()
				}
				curKind = ""
				curKey = ""
				curBuf.Reset()
				continue
			}
			curBuf.WriteString(line)
			curBuf.WriteByte('\n')
			continue
		}

		if strings.HasPrefix(line, "@@BEGIN ") && strings.HasSuffix(line, "@@") {
			inner := strings.TrimSuffix(strings.TrimPrefix(line, "@@BEGIN "), "@@")
			if kind, key, ok := strings.Cut(inner, "\t"); ok {
				curKind = kind
				curKey = key
			} else {
				curKind = inner
				curKey = ""
			}
			curBuf.Reset()
			continue
		}

		if k, v, ok := strings.Cut(line, "\t"); ok {
			scalars[k] = v
		}
	}

	osName := strings.TrimSpace(scalars["os"])
	if osName != "Linux" && osName != "Darwin" {
		return unreachable
	}

	cores, err := strconv.Atoi(strings.TrimSpace(scalars["cores"]))
	if err != nil || cores <= 0 {
		return unreachable
	}

	load1Str, load1Val, ok := parseLoad1(osName, sections["loadavg"])
	if !ok {
		return unreachable
	}

	var totalBytes, availBytes int64
	var hasTemp bool
	var tempMC int

	switch osName {
	case "Linux":
		totalBytes, availBytes, ok = parseMeminfo(sections["meminfo"])
		if !ok {
			return unreachable
		}
		tempRaw := strings.TrimSpace(sections["temp"])
		if isDigits(tempRaw) {
			if v, err := strconv.Atoi(tempRaw); err == nil {
				hasTemp = true
				tempMC = v
			}
		}
	case "Darwin":
		totalBytes, err = strconv.ParseInt(strings.TrimSpace(scalars["total_bytes"]), 10, 64)
		if err != nil || totalBytes <= 0 {
			return unreachable
		}
		availBytes, ok = parseVMStat(sections["vm_stat"])
		if !ok {
			return unreachable
		}
	}

	selfPID, _ := strconv.Atoi(strings.TrimSpace(scalars["self_pid"]))
	useSession := osName == "Linux"
	var blockRSSKB map[string]int64
	if len(rexJSONs) > 0 {
		procs := proc.ParsePS(sections["ps"], useSession)
		blockRSSKB = make(map[string]int64, len(rexJSONs))
		for block, jsonBody := range rexJSONs {
			pid, ok := proc.ParseRexChildPID([]byte(jsonBody))
			if !ok {
				continue
			}
			tree := proc.SelectTree(procs, pid, selfPID, useSession)
			blockRSSKB[block] = proc.TotalRSSKB(tree)
		}
	}

	return decide.HostMeasurement{
		Name:       hostName,
		Reachable:  true,
		Cores:      cores,
		Load1:      load1Val,
		Load1Raw:   load1Str,
		TotalBytes: totalBytes,
		AvailBytes: availBytes,
		HasTemp:    hasTemp,
		TempMilliC: tempMC,
		BlockRSSKB: blockRSSKB,
	}
}

func parseLoad1(osName, raw string) (string, float64, bool) {
	trimmed := strings.TrimSpace(raw)
	if osName == "Darwin" {
		trimmed = strings.TrimPrefix(trimmed, "{")
		trimmed = strings.TrimSuffix(trimmed, "}")
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return "", 0, false
	}
	tok := fields[0]
	if !isDecimalNumber(tok) {
		return "", 0, false
	}
	v, err := strconv.ParseFloat(tok, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return "", 0, false
	}
	return tok, v, true
}

func parseMeminfo(raw string) (totalBytes, availBytes int64, ok bool) {
	var hasTotal, hasAvail bool
	var totalKB, availKB int64

	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			v, err := strconv.ParseInt(fields[1], 10, 64)
			if err == nil && v > 0 {
				totalKB = v
				hasTotal = true
			}
		case "MemAvailable:":
			v, err := strconv.ParseInt(fields[1], 10, 64)
			if err == nil && v >= 0 {
				availKB = v
				hasAvail = true
			}
		}
	}
	if !hasTotal || !hasAvail {
		return 0, 0, false
	}
	return totalKB * 1024, availKB * 1024, true
}

func parseVMStat(raw string) (availBytes int64, ok bool) {
	if strings.TrimSpace(raw) == "" {
		return 0, false
	}
	var pageSize int64 = 16384
	var pages int64
	var sawPages bool

	for _, line := range strings.Split(raw, "\n") {
		if idx := strings.Index(line, "page size of "); idx >= 0 {
			rest := line[idx+len("page size of "):]
			if end := strings.Index(rest, " bytes"); end > 0 {
				if ps, err := strconv.ParseInt(strings.TrimSpace(rest[:end]), 10, 64); err == nil && ps > 0 {
					pageSize = ps
				}
			}
			continue
		}
		if strings.HasPrefix(line, "Pages ") {
			sawPages = true
		}
		if strings.HasPrefix(line, "Pages free:") ||
			strings.HasPrefix(line, "Pages inactive:") ||
			strings.HasPrefix(line, "Pages speculative:") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			numStr := strings.TrimSuffix(fields[len(fields)-1], ".")
			if v, err := strconv.ParseInt(numStr, 10, 64); err == nil && v >= 0 {
				pages += v
			}
		}
	}
	if !sawPages {
		return 0, false
	}
	return pages * pageSize, true
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isDecimalNumber(s string) bool {
	if s == "" {
		return false
	}
	dots := 0
	digits := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			digits++
		case c == '.':
			dots++
			if dots > 1 {
				return false
			}
		default:
			return false
		}
	}
	return digits > 0
}
