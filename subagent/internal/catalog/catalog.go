// Package catalog defines the single source of truth for Stages, axes,
// skills, roles, house/stage/ad-hoc rules, Model profiles, harnesses, and thinking efforts.
package catalog

import (
	"fmt"
	"io"
	"strings"
	"unicode"
)

const (
	// HouseRules are included at the end of every Subagent's instructions.
	HouseRules = "Use the read and edit tools for files (not python heredocs or bash cat). Scope diffs and batched reads (`git diff --stat` first, bounded line ranges); in codemode, summarize or filter in JS so each call returns under ~10 KB (matching lines or <=80-line slices, never raw multi-file dumps). Start a server only on a port the OS picks (port 0), never on a fixed one; never stop a process you did not start; never print `.env` or another secrets file. Never use `git stash`: the stash is shared by every worktree of the repo; set work aside with a commit on your branch or a copy outside the repo."

	// StageRules apply to every Stage Subagent.
	StageRules = "The Manager runs the workflow; you run this one Stage and report. Open the report with a summary block of at most 10 lines: verdict (or outcome), what changed, must-fix count, decisions needed, environment problems count; then `## ` sections carrying the detail. Send the Manager two kinds of message only: the completion report, and questions. The brief's done criterion is the whole bar: add no gate, check, or scope above it. A problem that behaves the same on the diff base goes in the report under \"Pre-existing\", one line each, never as a finding or a fix. Every report carries a fixed `## Environment problems` heading, with `none` under it when there are none: a tool, command, credential, file, or service that failed, hung, or misbehaved while you worked, even one you worked around, goes there, one line each with the command and the output it gave; one that blocks the Stage is a question instead. A reversible implementation choice is yours to make: make it and list it under \"Choices made\" with its reason. Product and irreversible choices stay questions: ask, end your turn, and wait for the answer, which arrives as your next prompt. After you report, a new prompt from the Manager is a follow-up: apply it, update your report file, and report again. Delegating belongs to the Manager, so do every part of this Stage yourself. Reporting is part of every Stage, a read-only one included: run the reporting command even though it writes temporary files. Do not use intercom or your harness's built-in subagent, swarm, or messaging tools, do not poll, and do not read other sessions. " + HouseRules

	// AdhocRules apply to an ad-hoc Subagent launched without --stage.
	AdhocRules = "The calling agent coordinates the work; you run this task and report. Send it two kinds of message only: the completion report, and questions. A decision the brief leaves open is a question: ask it, end your turn, and wait for the answer, which arrives as your next prompt. After you report, a new prompt is a follow-up: apply it, update your report file, and report again. Do every part of this task yourself. Reporting is part of every task, a read-only one included: run the reporting command even though it writes temporary files. Do not use intercom or your harness's built-in subagent, swarm, or messaging tools, do not poll, and do not read other sessions. " + HouseRules

	// AdhocRole is the opening role prompt for an ad-hoc Subagent.
	AdhocRole = "You are a Subagent running an ad-hoc task for the calling agent. Follow the brief and report back when done."

	verifyDriftRule = `When a drive fails because the verification skill itself is stale (a renamed selector, an outdated launch command), not the app, list it under "Pre-existing".`
)

// Profile defines a Model profile's default Harness, model, effort, and
// optional fallback profile.
type Profile struct {
	Harness  string
	Model    string
	Effort   string
	Fallback *Profile
}

// FallbackLabel returns "harness/model/effort" when a fallback exists, or "-".
func (p Profile) FallbackLabel() string {
	if p.Fallback == nil {
		return "-"
	}
	return fmt.Sprintf("%s/%s/%s", p.Fallback.Harness, p.Fallback.Model, p.Fallback.Effort)
}

// StageEntry describes one row of the Stage catalog (a Stage, or Stage + axis).
type StageEntry struct {
	Stage     string
	Axis      string
	ModelRole string
	Skills    []string
	Role      string
}

// Label returns the display label for the Stage entry ("stage" or "stage --axis axis").
func (e StageEntry) Label() string {
	if e.Axis == "" {
		return e.Stage
	}
	return e.Stage + " --axis " + e.Axis
}

var profiles = map[string]Profile{
	"builder": {
		Harness: "pi",
		Model:   "opencode-go/deepseek-v4.1-flash",
		Effort:  "high",
	},
	"writer": {
		Harness: "agy",
		Model:   "gemini-4-neon-medium",
		Effort:  "medium",
		// The owner's choice on 2026-12-11, when the agy Gemini quota ran
		// out: writing does not need agy, and Claude can still write.
		Fallback: &Profile{
			Harness: "claude",
			Model:   "claude-opus-5-5",
			Effort:  "medium",
		},
	},
	"critic": {
		Harness: "agy",
		Model:   "gemini-4-neon-low",
		Effort:  "low",
	},
}

var stageEntries = []StageEntry{
	{
		Stage:     "research",
		ModelRole: "builder",
		Skills:    []string{"research", "why"},
		Role:      "You run the Research stage: you are the background agent the research skill describes, so do its job yourself. Change no files except the findings file.",
	},
	{
		Stage:     "build",
		ModelRole: "builder",
		Skills:    []string{"tdd", "coding", "principles"},
		Role:      "You run the Build stage: implement the brief, run lint, typecheck, and tests scoped to what you touched, and commit your work on the branch; for a bug, commit a failing regression test before the fix. The brief is your approved plan. Refine and Review are later Stages run by other Subagents — Review owns end-to-end surface verification and adversarial probing, so finish once the scoped automated gates are green and report the exact gate commands and outputs.",
	},
	{
		Stage:     "write",
		ModelRole: "writer",
		Skills:    []string{"writing-for-agents", "unslop"},
		Role:      "You run the Write stage: write the prose the brief asks for.",
	},
	{
		Stage:     "refine",
		ModelRole: "critic",
		Skills:    []string{"zero-tech-debt", "principles"},
		Role:      "You run the Refine stage: reshape the code this Work Item touched toward its intended design, keeping behaviour and tests green. Your scope is the diff since the brief's base, and the code it touches.",
	},
	{
		Stage:     "review",
		Axis:      "spec",
		ModelRole: "critic",
		Skills:    []string{"review"},
		Role:      "You run the Review stage, spec axis: you are the spec sub-agent the review skill describes, so apply its brief yourself. When the brief names a verification skill and the diff changes a user-facing surface, prove each acceptance criterion by driving it through that skill, and cite the evidence it captures. When the brief says there is none, skip the drive and write \"surface drive skipped: no verify-* skill\" in the report. " + verifyDriftRule + " Change no files.",
	},
	{
		Stage:     "review",
		Axis:      "quality",
		ModelRole: "critic",
		Skills:    []string{"review"},
		Role:      "You run the Review stage, quality axis: you are the Standards and the Debt sub-agents the review skill describes, so apply both the Standards and the Debt briefs yourself and report their findings under separate `## Standards` and `## Debt` headings, never merged or reranked across them. Change no files.",
	},
	{
		Stage:     "review",
		Axis:      "break",
		ModelRole: "critic",
		Skills:    []string{"interrogate"},
		Role:      "You run the Review stage, break axis: you are the break-axis adversary the interrogate skill describes, so apply its brief yourself. Exercise the real surface a user touches (CLI, HTTP, or browser via the verification skill the brief names, when it names one). " + verifyDriftRule + " Change no files.",
	},
	{
		Stage:     "retro",
		ModelRole: "writer",
		Skills:    []string{"retro", "writing-for-agents"},
		Role:      "You run the Retro stage: conduct a read-only retrospective of the session the brief names and write your findings to the report file. Change no files except the report file.",
	},
}

// LookupStage resolves a Stage (and optional axis) from the catalog, enforcing
// axis rules for review, non-review, and ad-hoc launches.
func LookupStage(stage, axis string, axisSet bool) (StageEntry, error) {
	if stage == "" {
		if axisSet || axis != "" {
			return StageEntry{}, fmt.Errorf("--axis requires --stage review")
		}
		return StageEntry{}, nil
	}

	knownStage := false
	for _, entry := range stageEntries {
		if entry.Stage == stage {
			knownStage = true
			break
		}
	}
	if !knownStage {
		return StageEntry{}, fmt.Errorf("unknown stage: %s; see `subagent stages`", stage)
	}

	if stage == "review" {
		switch axis {
		case "spec", "quality", "break":
		case "":
			return StageEntry{}, fmt.Errorf("--stage review needs --axis spec|quality|break")
		default:
			return StageEntry{}, fmt.Errorf("--stage review takes --axis spec|quality|break, not %s", axis)
		}
	} else if axisSet || axis != "" {
		return StageEntry{}, fmt.Errorf("--stage %s takes no --axis", stage)
	}

	for _, entry := range stageEntries {
		if entry.Stage == stage && entry.Axis == axis {
			return entry, nil
		}
	}
	return StageEntry{}, fmt.Errorf("unknown stage: %s; see `subagent stages`", stage)
}

// KnownHarness reports whether h is a supported Harness name.
func KnownHarness(h string) bool {
	switch h {
	case "pi", "agy", "claude", "opencode":
		return true
	default:
		return false
	}
}

// KnownEffort reports whether e is a supported thinking effort level.
func KnownEffort(e string) bool {
	switch e {
	case "off", "minimal", "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}

// ValidModelValue reports whether m is non-empty and contains no whitespace.
func ValidModelValue(m string) bool {
	if m == "" {
		return false
	}
	for _, r := range m {
		if unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

// LookupProfile returns the Model profile for a role name.
func LookupProfile(role string) (Profile, bool) {
	p, ok := profiles[role]
	return p, ok
}

// PrintStages writes the Stage routing table in the canonical format.
func PrintStages(w io.Writer) error {
	for _, entry := range stageEntries {
		p, ok := LookupProfile(entry.ModelRole)
		if !ok {
			return fmt.Errorf("unknown model role %q for stage %q", entry.ModelRole, entry.Stage)
		}
		_, err := fmt.Fprintf(
			w,
			"%-24s harness %-10s model %-36s effort %-8s fallback %-30s skills %s\n",
			entry.Label(),
			p.Harness,
			p.Model,
			p.Effort,
			p.FallbackLabel(),
			strings.Join(entry.Skills, ", "),
		)
		if err != nil {
			return err
		}
	}
	return nil
}
