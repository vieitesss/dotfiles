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
	"subagent/internal/rex"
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

	stageEntry, err := catalog.LookupStage(opts.stage, opts.axis, opts.axisSet)
	if err != nil {
		return err
	}

	var role, rules string
	var profile catalog.Profile
	if opts.stage != "" {
		role = stageEntry.Role
		rules = catalog.StageRules
		profile, _ = catalog.LookupProfile(stageEntry.ModelRole)
	} else {
		role = catalog.AdhocRole
		rules = catalog.AdhocRules
		profile, _ = catalog.LookupProfile("builder")
	}

	harness := profile.Harness
	model := profile.Model
	effort := profile.Effort
	overrideModelRole := false

	if opts.modelSet {
		if p, ok := catalog.LookupProfile(opts.overrideModel); ok {
			profile = p
			harness = p.Harness
			model = p.Model
			effort = p.Effort
			overrideModelRole = true
		} else if catalog.ValidModelValue(opts.overrideModel) {
			model = opts.overrideModel
		} else {
			bad := opts.overrideModel
			if bad == "" {
				bad = "an empty value"
			}
			return fmt.Errorf("--model takes a role (builder, writer, critic) or a non-empty model id without whitespace, not %s", bad)
		}
	}

	if opts.harnessSet {
		if catalog.KnownHarness(opts.overrideHarness) {
			harness = opts.overrideHarness
		} else {
			bad := opts.overrideHarness
			if bad == "" {
				bad = "an empty value"
			}
			return fmt.Errorf("--harness takes pi, agy, claude, or opencode, not %s", bad)
		}
	}

	if opts.effortSet {
		if catalog.KnownEffort(opts.overrideEffort) {
			effort = opts.overrideEffort
		} else {
			bad := opts.overrideEffort
			if bad == "" {
				bad = "an empty value"
			}
			return fmt.Errorf("--effort takes off, minimal, low, medium, high, xhigh, or max, not %s", bad)
		}
	}

	rawBrief, err := io.ReadAll(stdin)
	if err != nil {
		return fmt.Errorf("read brief: %w", err)
	}
	brief := strings.TrimRight(string(rawBrief), "\n")
	if strings.TrimSpace(brief) == "" {
		return errors.New("the brief on stdin is empty; pass it with < brief.md")
	}

	if !opts.hostSet {
		return errors.New("placement is not built yet; pass --host local")
	}
	if opts.host != "local" {
		return fmt.Errorf("remote host launch (--host %s) is not built yet", opts.host)
	}

	cwd, err := resolvePhysicalDir(opts.cwd)
	if err != nil {
		return err
	}
	mainDir := mainCheckout(cwd)
	if mainDir == "" {
		mainDir = cwd
	}

	skillsText, err := resolveSkills(stageEntry.Skills, cwd, mainDir)
	if err != nil {
		return err
	}

	chosen := opts.harnessSet || (opts.modelSet && !overrideModelRole)
	var fallback *fallbackRecord
	preflightReason := harnessPreflight(ctx, harness, model)
	if preflightReason != "" && !chosen && profile.Fallback != nil {
		from := fmt.Sprintf("%s/%s/%s", harness, model, effort)
		harness = profile.Fallback.Harness
		model = profile.Fallback.Model
		if !opts.effortSet {
			effort = profile.Fallback.Effort
		}
		to := fmt.Sprintf("%s/%s/%s", harness, model, effort)
		fallback = &fallbackRecord{
			From:   from,
			To:     to,
			Reason: preflightReason,
		}
		fmt.Fprintf(stderr, "[subagent] %s; falling back to %s\n", preflightReason, to)
		preflightReason = harnessPreflight(ctx, harness, model)
	}
	if preflightReason != "" {
		if chosen && profile.Fallback != nil {
			preflightReason += " (chosen on the command line, not replaced by the fallback)"
		}
		return fmt.Errorf("harness preflight failed: %s", preflightReason)
	}

	if err := runWorktreeSetup(ctx, cwd, mainDir); err != nil {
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

	var name, tag, reportName, stageLabel string
	if opts.stage != "" {
		stageLabel = opts.stage
		if opts.axis != "" {
			stageLabel = opts.stage + " " + opts.axis
		}
		name = fmt.Sprintf("subagent-%s-%d", opts.stage, os.Getpid())
		tag = fmt.Sprintf("%s · %s · %s", name, opts.item, stageLabel)
		reportName = opts.item + "-" + opts.stage
		if opts.axis != "" {
			reportName += "-" + opts.axis
		}
	} else {
		stageLabel = "-"
		name = fmt.Sprintf("subagent-adhoc-%d", os.Getpid())
		tag = fmt.Sprintf("%s · %s", name, opts.item)
		reportName = opts.item
	}

	lock := state.NewLock(state.SubagentHome())
	if err := lock.Acquire(); err != nil {
		return err
	}
	reportPath, err := reserveReportPath(filepath.Join(mainDir, ".agents", "reports"), reportName)
	_ = lock.Release()
	if err != nil {
		return err
	}

	windowOpened := false
	defer func() {
		if !windowOpened {
			removeIfEmpty(reportPath)
		}
	}()

	prompt := buildPrompt(role, tag, skillsText, reportPath, manager, opts.item, opts.stage, opts.axis, rules, brief)
	promptFile, err := os.CreateTemp("", name+".*")
	if err != nil {
		return fmt.Errorf("create prompt file: %w", err)
	}
	promptPath := promptFile.Name()
	if _, err := io.WriteString(promptFile, prompt+"\n"); err != nil {
		_ = promptFile.Close()
		_ = os.Remove(promptPath)
		return fmt.Errorf("write prompt file: %w", err)
	}
	if err := promptFile.Close(); err != nil {
		_ = os.Remove(promptPath)
		return fmt.Errorf("close prompt file: %w", err)
	}
	defer func() {
		if !windowOpened {
			_ = os.Remove(promptPath)
		}
	}()

	agentCmd, err := buildAgentCmd(harness, role, model, effort, cwd)
	if err != nil {
		return err
	}
	shellBin := os.Getenv("SHELL")
	if shellBin == "" {
		shellBin = "/bin/sh"
	}
	launchCmd := make([]string, 0, 6+len(agentCmd))
	launchCmd = append(launchCmd, shellBin, "-lc", childScript, name, promptPath, manager)
	launchCmd = append(launchCmd, agentCmd...)

	fmt.Fprintf(stderr, "[subagent] %s harness %s model %s effort %s\n", name, harness, model, effort)
	windowID, blockID, err := rexClient.WindowNew(ctx, "", rexSession, name, cwd, launchCmd)
	if err != nil {
		return err
	}
	windowOpened = true
	fmt.Fprintf(stderr, "[subagent] %s window %s block %s\n", name, windowID, blockID)

	store := state.DefaultStore()
	if err := lock.Acquire(); err != nil {
		fmt.Fprintf(stderr, "[subagent] cannot record %s; close cannot reap it\n", windowID)
	} else {
		writeErr := store.Write(state.Record{
			Window: windowID,
			Block:  blockID,
			Name:   name,
			Stage:  stageLabel,
			Axis:   opts.axis,
			Item:   opts.item,
			Caller: manager,
			CWD:    cwd,
			Host:   "local",
			Report: reportPath,
		})
		_ = lock.Release()
		if writeErr != nil {
			fmt.Fprintf(stderr, "[subagent] cannot record %s; close cannot reap it\n", windowID)
		}
	}

	timings := readLaunchTimings()
	alive := true
	for poll := 0; poll < timings.startupPolls; poll++ {
		if rexClient.Alive(ctx, "", blockID) != rex.StatusRunning {
			alive = false
			break
		}
		time.Sleep(timings.pollInterval)
	}
	if alive && rexClient.Alive(ctx, "", blockID) != rex.StatusRunning {
		alive = false
	}
	if !alive {
		_ = os.Remove(promptPath)
		if tail := rexClient.CaptureTail(ctx, "", blockID, 15); tail != "" {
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
		time.Sleep(timings.pollInterval)
	}

	_ = store.MarkBriefRead(windowID)

	return writeJSONLine(stdout, launchResult{
		Name:     name,
		Window:   windowID,
		Block:    blockID,
		Report:   reportPath,
		Fallback: fallback,
	})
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
	cmd := exec.CommandContext(ctx, hook)
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	if err != nil {
		exitCode := 1
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
		trimmed := strings.TrimRight(string(out), "\n")
		return fmt.Errorf("worktree setup failed (%s) in %s (exit %d):\n%s", hook, cwd, exitCode, trimmed)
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

func reserveReportPath(reportDir, reportName string) (string, error) {
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		return "", err
	}
	for round := 1; ; round++ {
		name := reportName + ".md"
		if round > 1 {
			name = fmt.Sprintf("%s-r%d.md", reportName, round)
		}
		candidate := filepath.Join(reportDir, name)
		f, err := os.OpenFile(candidate, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			_ = f.Close()
			return candidate, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
}

func removeIfEmpty(path string) {
	info, err := os.Stat(path)
	if err == nil && info.Size() == 0 {
		_ = os.Remove(path)
	}
}

func buildPrompt(role, tag, skills, report, manager, item, stage, axis, rules, brief string) string {
	var sendCmd strings.Builder
	sendCmd.WriteString(`recado send "$RECADO_MANAGER" --kind complete`)
	sendCmd.WriteString(" --meta ")
	sendCmd.WriteString(shellQuote("item=" + item))
	if stage != "" {
		sendCmd.WriteString(" --meta ")
		sendCmd.WriteString(shellQuote("stage=" + stage))
	}
	if axis != "" {
		sendCmd.WriteString(" --meta ")
		sendCmd.WriteString(shellQuote("axis=" + axis))
	}
	sendCmd.WriteString(" --meta ")
	sendCmd.WriteString(shellQuote("report=" + report))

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

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '.' || c == '/' || c == '=' || c == ':' || c == '@' || c == '+' || c == ',' || c == '%' || c == '-') {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '.' || c == '/' || c == '=' || c == ':' || c == '@' || c == '+' || c == ',' || c == '%' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('\\')
			b.WriteByte(c)
		}
	}
	return b.String()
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
