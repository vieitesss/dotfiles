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
	},
	{
		Stage:     "build",
		ModelRole: "builder",
		Skills:    []string{"tdd", "coding", "principles"},
	},
	{
		Stage:     "write",
		ModelRole: "writer",
		Skills:    []string{"writing-for-agents", "unslop"},
	},
	{
		Stage:     "refine",
		ModelRole: "critic",
		Skills:    []string{"zero-tech-debt", "principles"},
	},
	{
		Stage:     "review",
		Axis:      "spec",
		ModelRole: "critic",
		Skills:    []string{"review"},
	},
	{
		Stage:     "review",
		Axis:      "quality",
		ModelRole: "critic",
		Skills:    []string{"review"},
	},
	{
		Stage:     "review",
		Axis:      "break",
		ModelRole: "critic",
		Skills:    []string{"interrogate"},
	},
	{
		Stage:     "retro",
		ModelRole: "writer",
		Skills:    []string{"retro", "writing-for-agents"},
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
