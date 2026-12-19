package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"subagent/internal/catalog"
	"subagent/internal/placement"
	"subagent/internal/rex"
	"subagent/internal/shell"
	"subagent/internal/state"
)

const childScript = `if ! prompt=$(cat "$1"); then printf "%s\n" "[subagent] cannot read prompt file: $1" >&2; rm -f "$1"; exit 1; fi; rm -f "$1"; for d in "$HOME/.local/bin" "$HOME/.local/share/mise/shims"; do if [ -d "$d" ]; then PATH="$d:$PATH"; fi; done; export PATH; unset ANTIGRAVITY_CONVERSATION_ID ANTIGRAVITY_LS_ADDRESS ANTIGRAVITY_CSRF_TOKEN CLAUDECODE; export RECADO_ADDR="$0" RECADO_MANAGER="$2" GIT_EDITOR=true GIT_SEQUENCE_EDITOR=true GIT_TERMINAL_PROMPT=0 GIT_PAGER=cat PAGER=cat GH_PROMPT_DISABLED=1; shift 2; exec "$@" "$prompt"`

type launchOptions struct {
	stage           string
	axis            string
	axisSet         bool
	item            string
	cwd             string
	overrideHarness string
	harnessSet      bool
	overrideModel   string
	modelSet        bool
	overrideEffort  string
	effortSet       bool
	host            string
	hostSet         bool
}

type launchProfile struct {
	skills  []string
	role    string
	rules   string
	profile catalog.Profile
	harness string
	model   string
	effort  string
	chosen  bool
}

type openParams struct {
	name       string
	tag        string
	stage      string
	axis       string
	item       string
	manager    string
	cwd        string
	mainDir    string
	reportName string
	skillsText string
	brief      string
	rexSession string
	profile    launchProfile
}

type launchResult struct {
	Name     string          `json:"name"`
	Window   string          `json:"window"`
	Block    string          `json:"block"`
	Report   string          `json:"report"`
	Fallback *fallbackRecord `json:"fallback,omitempty"`
}

type fallbackRecord struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Reason string `json:"reason"`
}

type launchTimings struct {
	pollInterval time.Duration
	startupPolls int
	briefPolls   int
}

func readLaunchTimings() launchTimings {
	return launchTimings{
		pollInterval: time.Duration(envNonNegInt("SUBAGENT_POLL_MS", 250)) * time.Millisecond,
		startupPolls: envNonNegInt("SUBAGENT_STARTUP_POLLS", 12),
		briefPolls:   envNonNegInt("SUBAGENT_BRIEF_POLLS", 40),
	}
}

func envNonNegInt(name string, def int) int {
	raw := os.Getenv(name)
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 0 {
		return def
	}
	return v
}

func parseLaunchArgs(args []string) (launchOptions, bool, error) {
	var opts launchOptions
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			return opts, true, nil
		}
		var flag, val string
		if name, v, hasEq := strings.Cut(arg, "="); hasEq {
			flag, val = name, v
			if !isLaunchValueFlag(flag) {
				return opts, false, fmt.Errorf("launch: unexpected argument: %s", arg)
			}
		} else if isLaunchValueFlag(arg) {
			if i+1 >= len(args) {
				return opts, false, fmt.Errorf("launch: %s needs a value", arg)
			}
			flag = arg
			val = args[i+1]
			i++
		} else {
			return opts, false, fmt.Errorf("launch: unexpected argument: %s", arg)
		}

		switch flag {
		case "--stage":
			opts.stage = val
		case "--axis":
			opts.axis = val
			opts.axisSet = true
		case "--item":
			opts.item = val
		case "--cwd":
			opts.cwd = val
		case "--harness":
			opts.overrideHarness = val
			opts.harnessSet = true
		case "--model":
			opts.overrideModel = val
			opts.modelSet = true
		case "--effort":
			opts.overrideEffort = val
			opts.effortSet = true
		case "--host":
			opts.host = val
			opts.hostSet = true
		}
	}
	return opts, false, nil
}

func isLaunchValueFlag(flag string) bool {
	switch flag {
	case "--stage", "--axis", "--item", "--cwd", "--harness", "--model", "--effort", "--host":
		return true
	default:
		return false
	}
}

func runLaunch(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	opts, showHelp, err := parseLaunchArgs(args)
	if err != nil {
		return err
	}
	if showHelp {
		_, err := io.WriteString(stdout, usageText)
		return err
	}
	if opts.item == "" {
		return errors.New("launch needs --item")
	}
	if opts.hostSet && opts.host == "" {
		return errors.New("launch: --host needs a host")
	}

	lp, err := resolveProfile(opts)
	if err != nil {
		return err
	}

	rawBrief, err := io.ReadAll(stdin)
	if err != nil {
		return fmt.Errorf("read brief: %w", err)
	}
	if bytes.IndexByte(rawBrief, 0) >= 0 {
		return errors.New("the brief on stdin contains a NUL byte")
	}
	brief := strings.TrimRight(string(rawBrief), "\n")
	if strings.TrimSpace(brief) == "" {
		return errors.New("the brief on stdin is empty; pass it with < brief.md")
	}

	host, err := resolveTargetHost(ctx, opts)
	if err != nil {
		return err
	}
	if host != "local" {
		return fmt.Errorf("remote host launch (--host %s) is not built yet", host)
	}

	cwd, err := resolvePhysicalDir(opts.cwd)
	if err != nil {
		return err
	}
	mainDir := mainCheckout(cwd)
	if mainDir == "" {
		mainDir = cwd
	}

	skillsText, err := resolveSkills(lp.skills, cwd, mainDir)
	if err != nil {
		return err
	}

	fallback, err := preflightWithFallback(ctx, stderr, &lp, opts.effortSet)
	if err != nil {
		return err
	}

	rexClient, err := rex.Find()
	if err != nil {
		return err
	}
	if _, err := exec.LookPath("recado"); err != nil {
		return errors.New("recado is not on PATH; install it and run recado skill setup")
	}
	if os.Getenv("REX_BLOCK") == "" {
		return errors.New("REX_BLOCK is not set; run from a Rex terminal")
	}
	rexSession, err := rexClient.WhoamiSession(ctx)
	if err != nil {
		return err
	}
	manager, err := recadoWhoami(ctx)
	if err != nil {
		return err
	}

	if err := runWorktreeSetup(ctx, cwd, mainDir); err != nil {
		return err
	}

	name, tag, reportName := launchIdentity(opts.stage, opts.axis, opts.item)

	store := state.Open()
	windowID, blockID, reportPath, promptPath, err := openAndRecord(ctx, rexClient, store, stderr, openParams{
		name:       name,
		tag:        tag,
		stage:      opts.stage,
		axis:       opts.axis,
		item:       opts.item,
		manager:    manager,
		cwd:        cwd,
		mainDir:    mainDir,
		reportName: reportName,
		skillsText: skillsText,
		brief:      brief,
		rexSession: rexSession,
		profile:    lp,
	})
	if err != nil {
		return err
	}

	if err := confirmStart(ctx, rexClient, store, stderr, name, windowID, blockID, promptPath, readLaunchTimings()); err != nil {
		return err
	}

	return writeJSONLine(stdout, launchResult{
		Name:     name,
		Window:   windowID,
		Block:    blockID,
		Report:   reportPath,
		Fallback: fallback,
	})
}

func resolveProfile(opts launchOptions) (launchProfile, error) {
	stageEntry, err := catalog.LookupStage(opts.stage, opts.axis, opts.axisSet)
	if err != nil {
		return launchProfile{}, err
	}

	var lp launchProfile
	if opts.stage != "" {
		lp.skills = stageEntry.Skills
		lp.role = stageEntry.Role
		lp.rules = catalog.StageRules
		lp.profile, _ = catalog.LookupProfile(stageEntry.ModelRole)
	} else {
		lp.role = catalog.AdhocRole
		lp.rules = catalog.AdhocRules
		lp.profile, _ = catalog.LookupProfile("builder")
	}

	lp.harness = lp.profile.Harness
	lp.model = lp.profile.Model
	lp.effort = lp.profile.Effort
	overrideModelRole := false

	if opts.modelSet {
		if p, ok := catalog.LookupProfile(opts.overrideModel); ok {
			lp.profile = p
			lp.harness = p.Harness
			lp.model = p.Model
			lp.effort = p.Effort
			overrideModelRole = true
		} else if catalog.ValidModelValue(opts.overrideModel) {
			lp.model = opts.overrideModel
		} else {
			bad := opts.overrideModel
			if bad == "" {
				bad = "an empty value"
			}
			return launchProfile{}, fmt.Errorf("--model takes a role (builder, writer, critic) or a non-empty model id without whitespace, not %s", bad)
		}
	}

	if opts.harnessSet {
		if catalog.KnownHarness(opts.overrideHarness) {
			lp.harness = opts.overrideHarness
		} else {
			bad := opts.overrideHarness
			if bad == "" {
				bad = "an empty value"
			}
			return launchProfile{}, fmt.Errorf("--harness takes pi, agy, claude, or opencode, not %s", bad)
		}
	}

	if opts.effortSet {
		if catalog.KnownEffort(opts.overrideEffort) {
			lp.effort = opts.overrideEffort
		} else {
			bad := opts.overrideEffort
			if bad == "" {
				bad = "an empty value"
			}
			return launchProfile{}, fmt.Errorf("--effort takes off, minimal, low, medium, high, xhigh, or max, not %s", bad)
		}
	}

	lp.chosen = opts.harnessSet || (opts.modelSet && !overrideModelRole)
	return lp, nil
}

func resolveTargetHost(ctx context.Context, opts launchOptions) (string, error) {
	if opts.hostSet {
		return opts.host, nil
	}
	res, err := placement.Place(ctx)
	if err != nil {
		return "", err
	}
	if res.Host == "" {
		if res.Reason == "" {
			return "", errors.New("placement failed")
		}
		return "", errors.New(res.Reason)
	}
	return res.Host, nil
}

func preflightWithFallback(ctx context.Context, stderr io.Writer, lp *launchProfile, effortOverride bool) (*fallbackRecord, error) {
	var fallback *fallbackRecord
	reason := harnessPreflight(ctx, lp.harness, lp.model)
	if reason != "" && !lp.chosen && lp.profile.Fallback != nil {
		from := fmt.Sprintf("%s/%s/%s", lp.harness, lp.model, lp.effort)
		lp.harness = lp.profile.Fallback.Harness
		lp.model = lp.profile.Fallback.Model
		if !effortOverride {
			lp.effort = lp.profile.Fallback.Effort
		}
		to := fmt.Sprintf("%s/%s/%s", lp.harness, lp.model, lp.effort)
		fallback = &fallbackRecord{
			From:   from,
			To:     to,
			Reason: reason,
		}
		fmt.Fprintf(stderr, "[subagent] %s; falling back to %s\n", reason, to)
		reason = harnessPreflight(ctx, lp.harness, lp.model)
	}
	if reason != "" {
		if lp.chosen && lp.profile.Fallback != nil {
			reason += " (chosen on the command line, not replaced by the fallback)"
		}
		return nil, fmt.Errorf("harness preflight failed: %s", reason)
	}
	return fallback, nil
}

func launchIdentity(stage, axis, item string) (name, tag, reportName string) {
	if stage != "" {
		stageLabel := stage
		if axis != "" {
			stageLabel = stage + " " + axis
		}
		name = fmt.Sprintf("subagent-%s-%d", stage, os.Getpid())
		tag = fmt.Sprintf("%s · %s · %s", name, item, stageLabel)
		reportName = item + "-" + stage
		if axis != "" {
			reportName += "-" + axis
		}
		return name, tag, reportName
	}
	name = fmt.Sprintf("subagent-adhoc-%d", os.Getpid())
	tag = fmt.Sprintf("%s · %s", name, item)
	reportName = item
	return name, tag, reportName
}

func openAndRecord(ctx context.Context, rexClient *rex.Client, store *state.Store, stderr io.Writer, p openParams) (string, string, string, string, error) {
	release, err := state.LockLaunches()
	if err != nil {
		return "", "", "", "", err
	}
	defer release()

	reportPath, err := pickReportPath(store, filepath.Join(p.mainDir, ".agents", "reports"), p.reportName)
	if err != nil {
		return "", "", "", "", err
	}

	prompt := buildPrompt(p.profile.role, p.tag, p.skillsText, reportPath, p.manager, p.item, p.stage, p.axis, p.profile.rules, p.brief)
	promptFile, err := os.CreateTemp("", p.name+".*")
	if err != nil {
		return "", "", "", "", fmt.Errorf("create prompt file: %w", err)
	}
	promptPath := promptFile.Name()
	keepPrompt := false
	defer func() {
		if !keepPrompt {
			_ = os.Remove(promptPath)
		}
	}()

	if _, err := io.WriteString(promptFile, prompt+"\n"); err != nil {
		_ = promptFile.Close()
		return "", "", "", "", fmt.Errorf("write prompt file: %w", err)
	}
	if err := promptFile.Close(); err != nil {
		return "", "", "", "", fmt.Errorf("close prompt file: %w", err)
	}

	agentCmd, err := buildAgentCmd(p.profile.harness, p.profile.role, p.profile.model, p.profile.effort, p.cwd)
	if err != nil {
		return "", "", "", "", err
	}
	shellBin := os.Getenv("SHELL")
	if shellBin == "" {
		shellBin = "/bin/sh"
	}
	launchCmd := make([]string, 0, 6+len(agentCmd))
	launchCmd = append(launchCmd, shellBin, "-lc", childScript, p.name, promptPath, p.manager)
	launchCmd = append(launchCmd, agentCmd...)

	if err := ctx.Err(); err != nil {
		return "", "", "", "", err
	}
	fmt.Fprintf(stderr, "[subagent] %s harness %s model %s effort %s\n", p.name, p.profile.harness, p.profile.model, p.profile.effort)
	windowID, blockID, err := rexClient.WindowNew(ctx, "local", p.rexSession, p.name, p.cwd, launchCmd)
	if err != nil {
		if errors.Is(err, rex.ErrWindowNewOutput) {
			keepPrompt = true
			return "", "", "", "", fmt.Errorf("%w (prompt file kept at %s)", err, promptPath)
		}
		return "", "", "", "", err
	}
	keepPrompt = true
	fmt.Fprintf(stderr, "[subagent] %s window %s block %s\n", p.name, windowID, blockID)

	if writeErr := store.Write(state.Record{
		Window: windowID,
		Block:  blockID,
		Name:   p.name,
		Stage:  p.stage,
		Axis:   p.axis,
		Item:   p.item,
		Caller: p.manager,
		CWD:    p.cwd,
		Host:   "local",
		Report: reportPath,
	}); writeErr != nil {
		fmt.Fprintf(stderr, "[subagent] cannot record %s; close cannot reap it\n", windowID)
	}

	return windowID, blockID, reportPath, promptPath, nil
}

func confirmStart(ctx context.Context, rexClient *rex.Client, store *state.Store, stderr io.Writer, name, windowID, blockID, promptPath string, timings launchTimings) error {
	alive := true
	for poll := 0; poll < timings.startupPolls; poll++ {
		if st, _ := rexClient.Alive(ctx, "local", blockID); st != rex.StatusRunning {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			alive = false
			break
		}
		if err := sleepContext(ctx, timings.pollInterval); err != nil {
			return err
		}
	}
	if alive {
		if st, _ := rexClient.Alive(ctx, "local", blockID); st != rex.StatusRunning {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			alive = false
		}
	}
	if !alive {
		_ = os.Remove(promptPath)
		if tail := rexClient.CaptureTail(ctx, "local", blockID, 15); tail != "" {
			fmt.Fprintln(stderr, tail)
		}
		return fmt.Errorf("agent start failed for %s; window %s is left open", name, windowID)
	}

	for poll := 0; ; poll++ {
		if _, statErr := os.Stat(promptPath); errors.Is(statErr, os.ErrNotExist) {
			break
		}
		if poll >= timings.briefPolls {
			return fmt.Errorf("cannot confirm that %s read its brief; window %s is left open", name, windowID)
		}
		if err := sleepContext(ctx, timings.pollInterval); err != nil {
			return err
		}
	}

	_ = store.MarkBriefRead(windowID)
	return nil
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func resolvePhysicalDir(dir string) (string, error) {
	target := dir
	if target == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("cwd is not a directory: %w", err)
		}
		target = wd
	}
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("cwd is not a directory: %s", target)
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", fmt.Errorf("cwd is not a directory: %s", target)
	}
	phys, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return abs, nil
	}
	return phys, nil
}

func mainCheckout(dir string) string {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		out, err = exec.Command("git", "-C", dir, "rev-parse", "--git-common-dir").Output()
		if err != nil {
			return ""
		}
	}
	common := strings.TrimRight(string(out), "\r\n")
	if common == "" {
		return ""
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(dir, common)
	}
	common = filepath.Clean(common)
	parent := filepath.Dir(common)
	if phys, err := filepath.EvalSymlinks(parent); err == nil {
		return phys
	}
	return parent
}

func resolveSkills(names []string, cwd, mainDir string) (string, error) {
	if len(names) == 0 {
		return "", nil
	}
	home := state.ResolveHome()
	roots := []string{
		filepath.Join(cwd, ".agents", "skills"),
		filepath.Join(mainDir, ".agents", "skills"),
		filepath.Join(home, ".agents", "skills"),
		filepath.Join(home, ".pi", "agent", "skills"),
		filepath.Join(home, ".gemini", "config", "skills"),
	}
	var missing []string
	var buf strings.Builder
	for _, name := range names {
		found := ""
		for _, root := range roots {
			candidate := filepath.Join(root, name, "SKILL.md")
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				found = candidate
				break
			}
		}
		if found == "" {
			missing = append(missing, name)
			continue
		}
		fmt.Fprintf(&buf, "- %s: %s\n", name, found)
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("skills not installed for %s: %s", cwd, strings.Join(missing, " "))
	}
	return buf.String(), nil
}

func harnessPreflight(ctx context.Context, harness, model string) string {
	if harness != "agy" {
		return ""
	}
	cmd := exec.CommandContext(ctx, "agy", "usage")
	out, err := cmd.CombinedOutput()
	if err != nil {
		line := firstNonEmptyLine(string(out))
		if line == "" {
			line = err.Error()
		}
		return "agy usage failed: " + line
	}
	family := strings.ToLower(strings.SplitN(model, "-", 2)[0])
	for _, row := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		cols := strings.SplitN(row, "\t", 4)
		var group, metric, remaining string
		if len(cols) > 0 {
			group = cols[0]
		}
		if len(cols) > 1 {
			metric = cols[1]
		}
		if len(cols) > 2 {
			remaining = cols[2]
		}
		if strings.Contains(strings.ToLower(group), family) &&
			strings.Contains(strings.ToLower(metric), "limit remaining") &&
			strings.TrimSpace(remaining) == "0%" {
			return fmt.Sprintf("agy quota exhausted: %s %s", group, metric)
		}
	}
	return ""
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func runWorktreeSetup(ctx context.Context, cwd, mainDir string) error {
	hook := filepath.Join(cwd, ".agents", "worktree-setup")
	if !isExecutableFile(hook) {
		hook = filepath.Join(mainDir, ".agents", "worktree-setup")
		if !isExecutableFile(hook) {
			return nil
		}
	}
	outFile, err := os.CreateTemp("", "subagent-worktree-setup-*")
	if err != nil {
		return fmt.Errorf("create worktree setup log: %w", err)
	}
	outPath := outFile.Name()
	defer func() {
		_ = outFile.Close()
		_ = os.Remove(outPath)
	}()

	cmd := exec.CommandContext(ctx, hook)
	cmd.Dir = cwd
	cmd.Stdout = outFile
	cmd.Stderr = outFile
	if err := cmd.Run(); err != nil {
		out, _ := os.ReadFile(outPath)
		trimmed := strings.TrimRight(string(out), "\n")
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() >= 0 {
			return fmt.Errorf("worktree setup failed (%s) in %s (exit %d):\n%s", hook, cwd, exitErr.ExitCode(), trimmed)
		}
		if trimmed == "" {
			return fmt.Errorf("worktree setup failed (%s) in %s: %w", hook, cwd, err)
		}
		return fmt.Errorf("worktree setup failed (%s) in %s (%v):\n%s", hook, cwd, err, trimmed)
	}
	return nil
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0
}

func recadoWhoami(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "recado", "whoami").Output()
	if err != nil {
		return "", errors.New("recado whoami cannot identify the caller; run recado skill setup and restart the session")
	}
	manager := strings.TrimSpace(string(out))
	if manager == "" {
		return "", errors.New("recado whoami cannot identify the caller; run recado skill setup and restart the session")
	}
	return manager, nil
}

func pickReportPath(store *state.Store, reportDir, reportName string) (string, error) {
	records, err := store.List()
	if err != nil {
		return "", err
	}
	used := make(map[string]bool, len(records))
	for _, rec := range records {
		if rec.Report != "" {
			used[rec.Report] = true
		}
	}
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		return "", err
	}
	for round := 1; ; round++ {
		name := reportName + ".md"
		if round > 1 {
			name = fmt.Sprintf("%s-r%d.md", reportName, round)
		}
		candidate := filepath.Join(reportDir, name)
		if used[candidate] {
			continue
		}
		if _, err := os.Stat(candidate); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		return candidate, nil
	}
}

func buildPrompt(role, tag, skills, report, manager, item, stage, axis, rules, brief string) string {
	var sendCmd strings.Builder
	sendCmd.WriteString(`recado send "$RECADO_MANAGER" --kind complete`)
	sendCmd.WriteString(" --meta ")
	sendCmd.WriteString(shell.Quote("item=" + item))
	if stage != "" {
		sendCmd.WriteString(" --meta ")
		sendCmd.WriteString(shell.Quote("stage=" + stage))
	}
	if axis != "" {
		sendCmd.WriteString(" --meta ")
		sendCmd.WriteString(shell.Quote("axis=" + axis))
	}
	sendCmd.WriteString(" --meta ")
	sendCmd.WriteString(shell.Quote("report=" + report))

	escapedTag := doubleQuoteEscape(tag)

	var p strings.Builder
	p.WriteString(role)
	p.WriteString("\n\nYou are ")
	p.WriteString(tag)
	p.WriteString(". Start every message to the caller with [")
	p.WriteString(tag)
	p.WriteString("], exactly as written here; it is the [TAG] in the commands below.")
	if skills != "" {
		p.WriteString("\nRead and follow these skills:\n")
		p.WriteString(skills)
	}
	p.WriteString("\nWrite your full report to ")
	p.WriteString(report)
	p.WriteString("; the completion report is one line pointing at it.\nReport through recado to ")
	p.WriteString(manager)
	p.WriteString(" (`$RECADO_MANAGER` in your environment). Its send and ask commands below are the complete route. Ask if the reporting command fails.\nRun these exact commands to report and to ask (the address and tag are already filled in; never retype them):\n")
	p.WriteString(sendCmd.String())
	p.WriteString(` "[`)
	p.WriteString(escapedTag)
	p.WriteString(`] TASK COMPLETE: <one line>"`)
	p.WriteString("\n")
	p.WriteString(`recado ask "$RECADO_MANAGER" "[`)
	p.WriteString(escapedTag)
	p.WriteString(`] QUESTION: <question>"`)
	p.WriteString("\n\n")
	p.WriteString(rules)
	p.WriteString("\n\n")
	p.WriteString(brief)
	return p.String()
}

func buildAgentCmd(harness, role, model, effort, cwd string) ([]string, error) {
	switch harness {
	case "pi":
		return []string{"pi", "--append-system-prompt", role, "--model", model, "--thinking", effort, "--"}, nil
	case "agy":
		settings, err := marshalCompactJSON(struct {
			TrustedWorkspaces []string `json:"trustedWorkspaces"`
		}{
			TrustedWorkspaces: []string{cwd},
		})
		if err != nil {
			return nil, fmt.Errorf("cannot build agy trusted-workspace settings: %w", err)
		}
		return []string{"agy", "--settings", settings, "--model", model, "--mode", "auto", "-i"}, nil
	case "claude":
		return []string{"claude", "--append-system-prompt", role, "--model", model, "--effort", effort, "--permission-mode", "auto", "--"}, nil
	case "opencode":
		return []string{"opencode", "mini", "--model", model, "--prompt"}, nil
	default:
		return nil, fmt.Errorf("--harness takes pi, agy, claude, or opencode, not %s", harness)
	}
}

func marshalCompactJSON(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

func writeJSONLine(w io.Writer, v any) error {
	s, err := marshalCompactJSON(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, s)
	return err
}

var dqReplacer = strings.NewReplacer(
	`\`, `\\`,
	`"`, `\"`,
	`$`, `\$`,
	"`", "\\`",
)

func doubleQuoteEscape(s string) string {
	return dqReplacer.Replace(s)
}
