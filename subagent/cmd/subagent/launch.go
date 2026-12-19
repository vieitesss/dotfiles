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
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"subagent/internal/catalog"
	"subagent/internal/harness"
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

type launchResult struct {
	Name     string          `json:"name"`
	Window   string          `json:"window"`
	Block    string          `json:"block"`
	Report   string          `json:"report"`
	Fallback *fallbackRecord `json:"fallback,omitempty"`
}

func newLaunchResult(rec state.Record, fallback *fallbackRecord) launchResult {
	return launchResult{
		Name:     rec.Name,
		Window:   rec.Window,
		Block:    rec.Block,
		Report:   rec.Report,
		Fallback: fallback,
	}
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

	stageEntry, profile, chosen, err := resolveProfile(opts)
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

	rec := state.Record{
		Stage: opts.stage,
		Axis:  opts.axis,
		Item:  opts.item,
	}

	rec.Host, err = resolveTargetHost(ctx, opts)
	if err != nil {
		return err
	}
	if rec.Host != "local" {
		return fmt.Errorf("remote host launch (--host %s) is not built yet", rec.Host)
	}

	rec.CWD, err = resolvePhysicalDir(opts.cwd)
	if err != nil {
		return err
	}
	mainDir := mainCheckout(rec.CWD)
	if mainDir == "" {
		mainDir = rec.CWD
	}

	skillsText, err := resolveSkills(stageEntry.Skills, rec.CWD, mainDir)
	if err != nil {
		return err
	}

	fallback, err := preflightWithFallback(ctx, stderr, &profile, chosen, opts.effortSet)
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
	rec.Caller, err = recadoWhoami(ctx)
	if err != nil {
		return err
	}

	if err := runWorktreeSetup(ctx, rec.CWD, mainDir); err != nil {
		return err
	}

	rec.Name = launchName(rec.Stage)

	store := state.Open()
	promptPath, err := openAndRecord(ctx, rexClient, store, stderr, &rec, profile, stageEntry.Role, skillsText, brief, mainDir, rexSession)
	if err != nil {
		return err
	}

	if err := confirmStart(ctx, rexClient, store, stderr, rec, promptPath, readLaunchTimings()); err != nil {
		return err
	}

	return writeJSONLine(stdout, newLaunchResult(rec, fallback))
}

func resolveProfile(opts launchOptions) (catalog.StageEntry, catalog.Profile, bool, error) {
	stageEntry, err := catalog.LookupStage(opts.stage, opts.axis, opts.axisSet)
	if err != nil {
		return catalog.StageEntry{}, catalog.Profile{}, false, err
	}

	var profile catalog.Profile
	if opts.stage != "" {
		profile, _ = catalog.LookupProfile(stageEntry.ModelRole)
	} else {
		stageEntry.Role = catalog.AdhocRole
		profile, _ = catalog.LookupProfile("builder")
	}

	overrideModelRole := false

	if opts.modelSet {
		if p, ok := catalog.LookupProfile(opts.overrideModel); ok {
			profile = p
			overrideModelRole = true
		} else if catalog.ValidModelValue(opts.overrideModel) {
			profile.Model = opts.overrideModel
		} else {
			bad := opts.overrideModel
			if bad == "" {
				bad = "an empty value"
			}
			return catalog.StageEntry{}, catalog.Profile{}, false, fmt.Errorf("--model takes a role (builder, writer, critic) or a non-empty model id without whitespace, not %s", bad)
		}
	}

	if opts.harnessSet {
		if harness.Known(opts.overrideHarness) {
			profile.Harness = opts.overrideHarness
		} else {
			bad := opts.overrideHarness
			if bad == "" {
				bad = "an empty value"
			}
			return catalog.StageEntry{}, catalog.Profile{}, false, fmt.Errorf("--harness takes %s, not %s", harness.Names(), bad)
		}
	}

	if opts.effortSet {
		if catalog.KnownEffort(opts.overrideEffort) {
			profile.Effort = opts.overrideEffort
		} else {
			bad := opts.overrideEffort
			if bad == "" {
				bad = "an empty value"
			}
			return catalog.StageEntry{}, catalog.Profile{}, false, fmt.Errorf("--effort takes off, minimal, low, medium, high, xhigh, or max, not %s", bad)
		}
	}

	chosen := opts.harnessSet || (opts.modelSet && !overrideModelRole)
	return stageEntry, profile, chosen, nil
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

func preflightWithFallback(ctx context.Context, stderr io.Writer, profile *catalog.Profile, chosen, effortOverride bool) (*fallbackRecord, error) {
	var fallback *fallbackRecord
	reason := harness.Preflight(ctx, profile.Harness, profile.Model)
	if reason != "" && !chosen && profile.Fallback != nil {
		from := profile.String()
		profile.Harness = profile.Fallback.Harness
		profile.Model = profile.Fallback.Model
		if !effortOverride {
			profile.Effort = profile.Fallback.Effort
		}
		to := profile.String()
		fallback = &fallbackRecord{
			From:   from,
			To:     to,
			Reason: reason,
		}
		fmt.Fprintf(stderr, "[subagent] %s; falling back to %s\n", reason, to)
		reason = harness.Preflight(ctx, profile.Harness, profile.Model)
	}
	if reason != "" {
		if chosen && profile.Fallback != nil {
			reason += " (chosen on the command line, not replaced by the fallback)"
		}
		return nil, fmt.Errorf("harness preflight failed: %s", reason)
	}
	return fallback, nil
}

func launchName(stage string) string {
	if stage == "" {
		stage = "adhoc"
	}
	return fmt.Sprintf("subagent-%s-%d", stage, os.Getpid())
}

func launchTag(rec state.Record) string {
	if rec.Stage != "" {
		return fmt.Sprintf("%s · %s · %s", rec.Name, rec.Item, stageLabel(rec.Stage, rec.Axis))
	}
	return fmt.Sprintf("%s · %s", rec.Name, rec.Item)
}

func reportBaseName(rec state.Record) string {
	if rec.Stage == "" {
		return rec.Item
	}
	name := rec.Item + "-" + rec.Stage
	if rec.Axis != "" {
		name += "-" + rec.Axis
	}
	return name
}

func openAndRecord(ctx context.Context, rexClient *rex.Client, store *state.Store, stderr io.Writer, rec *state.Record, profile catalog.Profile, role, skillsText, brief, mainDir, rexSession string) (string, error) {
	release, err := state.LockLaunches()
	if err != nil {
		return "", err
	}
	defer release()

	rec.Report, err = pickReportPath(store, filepath.Join(mainDir, ".agents", "reports"), reportBaseName(*rec))
	if err != nil {
		return "", err
	}

	prompt := buildPrompt(*rec, role, skillsText, brief)

	// Catch termination signals only while this function owns an unrecorded
	// prompt file so stdin reads and lock waits keep OS default signal exit.
	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := sigCtx.Err(); err != nil {
		return "", err
	}

	promptFile, err := os.CreateTemp("", rec.Name+".*")
	if err != nil {
		return "", fmt.Errorf("create prompt file: %w", err)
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
		return "", fmt.Errorf("write prompt file: %w", err)
	}
	if err := promptFile.Close(); err != nil {
		return "", fmt.Errorf("close prompt file: %w", err)
	}

	agentCmd, err := harness.Command(profile.Harness, role, profile.Model, profile.Effort, rec.CWD)
	if err != nil {
		return "", err
	}
	shellBin := os.Getenv("SHELL")
	if shellBin == "" {
		shellBin = "/bin/sh"
	}
	launchCmd := make([]string, 0, 6+len(agentCmd))
	launchCmd = append(launchCmd, shellBin, "-lc", childScript, rec.Name, promptPath, rec.Caller)
	launchCmd = append(launchCmd, agentCmd...)

	if err := sigCtx.Err(); err != nil {
		return "", err
	}
	fmt.Fprintf(stderr, "[subagent] %s harness %s model %s effort %s\n", rec.Name, profile.Harness, profile.Model, profile.Effort)
	rec.Window, rec.Block, err = rexClient.WindowNew(sigCtx, rec.Host, rexSession, rec.Name, rec.CWD, launchCmd)
	if err != nil {
		if errors.Is(err, rex.ErrWindowNewOutput) {
			keepPrompt = true
			return "", fmt.Errorf("%w (prompt file kept at %s)", err, promptPath)
		}
		return "", err
	}
	keepPrompt = true
	fmt.Fprintf(stderr, "[subagent] %s window %s block %s\n", rec.Name, rec.Window, rec.Block)

	if writeErr := store.Write(*rec); writeErr != nil {
		fmt.Fprintf(stderr, "[subagent] cannot record %s; close cannot reap it\n", rec.Window)
	}

	return promptPath, nil
}

func confirmStart(ctx context.Context, rexClient *rex.Client, store *state.Store, stderr io.Writer, rec state.Record, promptPath string, timings launchTimings) error {
	alive := true
	for poll := 0; poll < timings.startupPolls; poll++ {
		if st, _ := rexClient.Alive(ctx, rec.Host, rec.Block); st != rex.StatusRunning {
			alive = false
			break
		}
		time.Sleep(timings.pollInterval)
	}
	if alive {
		if st, _ := rexClient.Alive(ctx, rec.Host, rec.Block); st != rex.StatusRunning {
			alive = false
		}
	}
	if !alive {
		_ = os.Remove(promptPath)
		if tail := rexClient.CaptureTail(ctx, rec.Host, rec.Block, 15); tail != "" {
			fmt.Fprintln(stderr, tail)
		}
		return fmt.Errorf("agent start failed for %s; window %s is left open", rec.Name, rec.Window)
	}

	for poll := 0; ; poll++ {
		if _, statErr := os.Stat(promptPath); errors.Is(statErr, os.ErrNotExist) {
			break
		}
		if poll >= timings.briefPolls {
			return fmt.Errorf("cannot confirm that %s read its brief; window %s is left open", rec.Name, rec.Window)
		}
		time.Sleep(timings.pollInterval)
	}

	_ = store.MarkBriefRead(rec.Window)
	return nil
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

func buildPrompt(rec state.Record, role, skills, brief string) string {
	var sendCmd strings.Builder
	sendCmd.WriteString(`recado send "$RECADO_MANAGER" --kind complete`)
	sendCmd.WriteString(" --meta ")
	sendCmd.WriteString(shell.Quote("item=" + rec.Item))
	if rec.Stage != "" {
		sendCmd.WriteString(" --meta ")
		sendCmd.WriteString(shell.Quote("stage=" + rec.Stage))
	}
	if rec.Axis != "" {
		sendCmd.WriteString(" --meta ")
		sendCmd.WriteString(shell.Quote("axis=" + rec.Axis))
	}
	sendCmd.WriteString(" --meta ")
	sendCmd.WriteString(shell.Quote("report=" + rec.Report))

	tag := launchTag(rec)
	escapedTag := doubleQuoteEscape(tag)
	rules := catalog.StageRules
	if rec.Stage == "" {
		rules = catalog.AdhocRules
	}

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
	p.WriteString(rec.Report)
	p.WriteString("; the completion report is one line pointing at it.\nReport through recado to ")
	p.WriteString(rec.Caller)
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
