// Package catalog defines the single source of truth for Stages, axes,
// skills, Model profiles, harnesses, and thinking efforts.
package catalog

import (
	"fmt"
	"io"
	"strings"
)

// Profile defines a Model profile's default Harness, model, effort, and
// optional fallback profile.
type Profile struct {
	Role     string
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
		Role:    "builder",
		Harness: "pi",
		Model:   "opencode-go/deepseek-v4.1-flash",
		Effort:  "high",
	},
	"writer": {
		Role:    "writer",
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
		Role:    "critic",
		Harness: "agy",
		Model:   "gemini-4-neon-low",
		Effort:  "low",
	},
}

const verifyDriftNote = `When a drive fails because the verification skill itself is stale (a renamed selector, an outdated launch command), not the app, list it under "Pre-existing".`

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
		Role:      "You run the Review stage, spec axis: you are the spec sub-agent the review skill describes, so apply its brief yourself. When the brief names a verification skill and the diff changes a user-facing surface, prove each acceptance criterion by driving it through that skill, and cite the evidence it captures. When the brief says there is none, skip the drive and write \"surface drive skipped: no verify-* skill\" in the report. " + verifyDriftNote + " Change no files.",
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
		Role:      "You run the Review stage, break axis: you are the break-axis adversary the interrogate skill describes, so apply its brief yourself. Exercise the real surface a user touches (CLI, HTTP, or browser via the verification skill the brief names, when it names one). " + verifyDriftNote + " Change no files.",
	},
	{
		Stage:     "retro",
		ModelRole: "writer",
		Skills:    []string{"retro", "writing-for-agents"},
		Role:      "You run the Retro stage: conduct a read-only retrospective of the session the brief names and write your findings to the report file. Change no files except the report file.",
	},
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
