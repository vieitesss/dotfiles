// Package decide implements pure Subagent placement scoring and selection.
// It performs no I/O, runs no commands, and reads no clock.
package decide

import (
	"fmt"
	"strings"
	"time"
)

const (
	// MaxLoadPerCore is the maximum allowed effective load1 per core (including recent launches).
	MaxLoadPerCore = 0.75
	// MemoryReserveRatio is the fraction of total memory held back as reserve.
	MemoryReserveRatio = 0.15
	// SubagentBudgetKB is the 1 GB memory budget charged per Subagent in KiB.
	SubagentBudgetKB = 1048576
	// MaxTempMilliC is the 75 C temperature cutoff in millidegrees Celsius.
	MaxTempMilliC = 75000
	// RecentLaunchWindow is the 2-minute window during which a launch adds +1 to load1.
	RecentLaunchWindow = 2 * time.Minute
)

// PreferredLimit returns floor(cores / 1.5), the preferred open-Subagent count for a Host.
func PreferredLimit(cores int) int {
	return (2 * cores) / 3
}

// HostMeasurement holds one Host's raw probed metrics.
type HostMeasurement struct {
	Name       string
	Reachable  bool
	Cores      int
	Load1      float64
	Load1Raw   string
	TotalBytes int64
	AvailBytes int64
	HasTemp    bool
	TempMilliC int
	BlockRSSKB map[string]int64
}

// Record holds the subset of a Subagent window record needed for placement.
type Record struct {
	Host       string
	Block      string
	LaunchTime time.Time
	Open       bool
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

// Decide evaluates hosts in display order against records at timestamp now and
// returns each Host's formatted status line alongside the winning Host or wait reason.
func Decide(now time.Time, hosts []HostMeasurement, records []Record) Result {
	lines := make([]string, 0, len(hosts))
	var failures []string
	var best *candidate

	for _, h := range hosts {
		var openCount int
		var openBlocks []string
		var recentLaunches int

		for _, rec := range records {
			if rec.Host != h.Name {
				continue
			}
			if rec.Open {
				openCount++
				if rec.Block != "" {
					openBlocks = append(openBlocks, rec.Block)
				}
			}
			age := now.Sub(rec.LaunchTime)
			if age >= 0 && age < RecentLaunchWindow {
				recentLaunches++
			}
		}

		if !h.Reachable || h.Cores <= 0 || h.TotalBytes <= 0 || h.AvailBytes < 0 || h.Load1 < 0 {
			lines = append(lines, fmt.Sprintf("%s load=-/- mem=-%% temp=- open=%d unreachable", h.Name, openCount))
			failures = append(failures, fmt.Sprintf("%s: unreachable", h.Name))
			continue
		}

		tempDisplay := "-"
		tempOK := true
		if h.HasTemp {
			tempDisplay = fmt.Sprintf("%.1fC", float64(h.TempMilliC)/1000.0)
			if h.TempMilliC >= MaxTempMilliC {
				tempOK = false
			}
		}

		memPct := 100.0 * float64(h.AvailBytes) / float64(h.TotalBytes)
		load1Display := h.Load1Raw
		if load1Display == "" {
			load1Display = fmt.Sprintf("%.2f", h.Load1)
		}
		lines = append(lines, fmt.Sprintf(
			"%s load=%s/%d mem=%.0f%% temp=%s open=%d reachable",
			h.Name, load1Display, h.Cores, memPct, tempDisplay, openCount,
		))

		loadPerCore := (h.Load1 + float64(recentLaunches)) / float64(h.Cores)
		loadOK := loadPerCore <= MaxLoadPerCore

		var chargeKB int64 = SubagentBudgetKB
		for _, block := range openBlocks {
			rssKB := h.BlockRSSKB[block]
			if rssKB < SubagentBudgetKB {
				chargeKB += SubagentBudgetKB - rssKB
			}
		}

		availKB := h.AvailBytes / 1024
		totalKB := h.TotalBytes / 1024
		leftAfterReserveKB := float64(availKB) - MemoryReserveRatio*float64(totalKB)
		memoryOK := leftAfterReserveKB >= float64(chargeKB)

		var why []string
		if !loadOK {
			why = append(why, fmt.Sprintf("load %.3f > %.2f", loadPerCore, MaxLoadPerCore))
		}
		if !memoryOK {
			leftGB := leftAfterReserveKB / float64(SubagentBudgetKB)
			if leftGB < 0 {
				leftGB = 0
			}
			needGB := float64(chargeKB) / float64(SubagentBudgetKB)
			why = append(why, fmt.Sprintf("memory %.1f GB left < %.1f GB needed", leftGB, needGB))
		}
		if !tempOK {
			why = append(why, fmt.Sprintf("temperature %s >= %dC", tempDisplay, MaxTempMilliC/1000))
		}
		if len(why) > 0 {
			failures = append(failures, fmt.Sprintf("%s: %s", h.Name, strings.Join(why, "; ")))
			continue
		}

		preferredLimit := PreferredLimit(h.Cores)
		tier := 0
		tierReason := fmt.Sprintf("preferred count (open %d < %d)", openCount, preferredLimit)
		if openCount >= preferredLimit {
			tier = 1
			tierReason = fmt.Sprintf("over preferred count (open %d >= %d)", openCount, preferredLimit)
		}

		localFirst := 1
		reason := fmt.Sprintf("%s, lowest load per core %.6f", tierReason, loadPerCore)
		if h.Name == "local" {
			localFirst = 0
			reason = fmt.Sprintf("%s, local first", tierReason)
		}

		cand := candidate{
			tier:        tier,
			localFirst:  localFirst,
			loadPerCore: loadPerCore,
			host:        h.Name,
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
