package placement

import (
	"fmt"
	"strings"
	"time"

	"subagent/internal/state"
)

const (
	maxLoadPerCore     = 0.75
	memoryReserveRatio = 0.15
	subagentBudgetKB   = 1048576
	maxTempMilliC      = 75000
	recentLaunchWindow = 2 * time.Minute
)

func preferredLimit(cores int) int {
	return (2 * cores) / 3
}

type hostMeasurement struct {
	name       string
	reachable  bool
	cores      int
	load1      float64
	load1Raw   string
	totalBytes int64
	availBytes int64
	hasTemp    bool
	tempMilliC int
	blockRSSKB map[string]int64
}

// Result holds the placement decision and per-host status lines.
type Result struct {
	Host   string
	Reason string
	Lines  []string
}

type candidate struct {
	tier        int
	localFirst  int
	loadPerCore float64
	host        string
	reason      string
}

// decide evaluates hosts in display order against records (and matching open flags)
// at timestamp now and returns each Host's formatted status line alongside the winning Host or wait reason.
func decide(now time.Time, hosts []hostMeasurement, records []state.Record, open []bool) Result {
	lines := make([]string, 0, len(hosts))
	var failures []string
	var best *candidate

	for _, h := range hosts {
		var openCount int
		var openBlocks []string
		var recentLaunches int

		for i, rec := range records {
			host := rec.Host
			if host == "" {
				host = "local"
			}
			if host != h.name {
				continue
			}
			if open[i] {
				openCount++
				if rec.Block != "" {
					openBlocks = append(openBlocks, rec.Block)
				}
			}
			age := now.Sub(rec.LaunchTime)
			if age >= 0 && age < recentLaunchWindow {
				recentLaunches++
			}
		}

		if !h.reachable {
			lines = append(lines, fmt.Sprintf("%s load=-/- mem=-%% temp=- open=%d unreachable", h.name, openCount))
			failures = append(failures, fmt.Sprintf("%s: unreachable", h.name))
			continue
		}

		tempDisplay := "-"
		tempOK := true
		if h.hasTemp {
			tempDisplay = fmt.Sprintf("%.1fC", float64(h.tempMilliC)/1000.0)
			if h.tempMilliC >= maxTempMilliC {
				tempOK = false
			}
		}

		memPct := 100.0 * float64(h.availBytes) / float64(h.totalBytes)
		lines = append(lines, fmt.Sprintf(
			"%s load=%s/%d mem=%.0f%% temp=%s open=%d reachable",
			h.name, h.load1Raw, h.cores, memPct, tempDisplay, openCount,
		))

		loadPerCore := (h.load1 + float64(recentLaunches)) / float64(h.cores)
		loadOK := loadPerCore <= maxLoadPerCore

		var chargeKB int64 = subagentBudgetKB
		for _, block := range openBlocks {
			rssKB := h.blockRSSKB[block]
			if rssKB < subagentBudgetKB {
				chargeKB += subagentBudgetKB - rssKB
			}
		}

		availKB := h.availBytes / 1024
		totalKB := h.totalBytes / 1024
		leftAfterReserveKB := float64(availKB) - memoryReserveRatio*float64(totalKB)
		memoryOK := leftAfterReserveKB >= float64(chargeKB)

		var why []string
		if !loadOK {
			why = append(why, fmt.Sprintf("load %.3f > %.2f", loadPerCore, maxLoadPerCore))
		}
		if !memoryOK {
			leftGB := leftAfterReserveKB / float64(subagentBudgetKB)
			if leftGB < 0 {
				leftGB = 0
			}
			needGB := float64(chargeKB) / float64(subagentBudgetKB)
			why = append(why, fmt.Sprintf("memory %.1f GB left < %.1f GB needed", leftGB, needGB))
		}
		if !tempOK {
			why = append(why, fmt.Sprintf("temperature %s >= %dC", tempDisplay, maxTempMilliC/1000))
		}
		if len(why) > 0 {
			failures = append(failures, fmt.Sprintf("%s: %s", h.name, strings.Join(why, "; ")))
			continue
		}

		prefLimit := preferredLimit(h.cores)
		tier := 0
		tierReason := fmt.Sprintf("preferred count (open %d < %d)", openCount, prefLimit)
		if openCount >= prefLimit {
			tier = 1
			tierReason = fmt.Sprintf("over preferred count (open %d >= %d)", openCount, prefLimit)
		}

		localFirst := 1
		reason := fmt.Sprintf("%s, lowest load per core %.6f", tierReason, loadPerCore)
		if h.name == "local" {
			localFirst = 0
			reason = fmt.Sprintf("%s, local first", tierReason)
		}

		cand := candidate{
			tier:        tier,
			localFirst:  localFirst,
			loadPerCore: loadPerCore,
			host:        h.name,
			reason:      reason,
		}
		if best == nil || betterCandidate(cand, *best) {
			best = &cand
		}
	}

	if best != nil {
		return Result{
			Host:   best.host,
			Reason: best.reason,
			Lines:  lines,
		}
	}

	return Result{
		Reason: fmt.Sprintf("wait: no Host takes a Subagent (%s)", strings.Join(failures, "; ")),
		Lines:  lines,
	}
}

func betterCandidate(a, b candidate) bool {
	if a.tier != b.tier {
		return a.tier < b.tier
	}
	if a.localFirst != b.localFirst {
		return a.localFirst < b.localFirst
	}
	if a.loadPerCore != b.loadPerCore {
		return a.loadPerCore < b.loadPerCore
	}
	return a.host < b.host
}
