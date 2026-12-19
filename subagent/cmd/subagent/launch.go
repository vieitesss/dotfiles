package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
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
	"subagent/internal/remote"
	"subagent/internal/rex"
	"subagent/internal/shell"
	"subagent/internal/state"
	"subagent/internal/wait"
)

const childScript = `
if ! prompt=$(cat "$1"); then
	printf "%s\n" "[subagent] cannot read prompt file: $1" >&2
	rm -f "$1"
	exit 1
fi
rm -f "$1"
for d in "$HOME/.local/bin" "$HOME/.local/share/mise/shims"; do
	if [ -d "$d" ]; then
		PATH="$d:$PATH"
	fi
done
export PATH
unset ANTIGRAVITY_CONVERSATION_ID ANTIGRAVITY_LS_ADDRESS ANTIGRAVITY_CSRF_TOKEN CLAUDECODE
export RECADO_ADDR="$0" RECADO_MANAGER="$2" GIT_EDITOR=true GIT_SEQUENCE_EDITOR=true GIT_TERMINAL_PROMPT=0 GIT_PAGER=cat PAGER=cat GH_PROMPT_DISABLED=1
shift 2
exec "$@" "$prompt"
`

type stringFlag struct {
	val string
	set bool
}

func (f *stringFlag) String() string { return f.val }

func (f *stringFlag) Set(v string) error {
	if v == "" {
		return errors.New("an empty value is not allowed")
	}
	f.val = v
	f.set = true
	return nil
}

type launchOptions struct {
	stage   stringFlag
	axis    stringFlag
	item    stringFlag
	cwd     stringFlag
	harness stringFlag
	model   stringFlag
	effort  stringFlag
	host    stringFlag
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
	fs := flag.NewFlagSet("launch", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	fs.Var(&opts.stage, "stage", "")
	fs.Var(&opts.axis, "axis", "")
	fs.Var(&opts.item, "item", "")
	fs.Var(&opts.cwd, "cwd", "")
	fs.Var(&opts.harness, "harness", "")
	fs.Var(&opts.model, "model", "")
	fs.Var(&opts.effort, "effort", "")
	fs.Var(&opts.host, "host", "")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return opts, true, nil
		}
		return opts, false, err
	}
	if fs.NArg() > 0 {
		return opts, false, fmt.Errorf("launch: unexpected argument: %s", fs.Arg(0))
	}
	return opts, false, nil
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
	if opts.item.val == "" {
		return errors.New("launch needs --item")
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
		Stage: opts.stage.val,
		Axis:  opts.axis.val,
		Item:  opts.item.val,
	}

	rec.Host, err = resolveTargetHost(ctx, opts)
	if err != nil {
		return err
	}

	localCWD, err := resolvePhysicalDir(opts.cwd.val)
	if err != nil {
		return err
	}
	localMain := mainCheckout(localCWD)

	target := remote.Open(rec.Host, localCWD, localMain)
	if err := target.ValidateLocal(stageEntry.Skills); err != nil {
		return err
	}

	fallback, err := preflightWithFallback(ctx, stderr, &profile, chosen, opts.effort.set)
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
	rec.Caller, err = target.CheckCaller(ctx, rexClient, recadoWhoami)
	if err != nil {
		return err
	}

	rec.Name = launchName(rec.Stage)

	windowOpened := false
	defer func() {
		if !windowOpened {
			if err := target.Cleanup(); err != nil {
				fmt.Fprintf(stderr, "[subagent] %v\n", err)
			}
		}
	}()

	// Catch termination signals from workspace setup until the window is open
	// so remote resources and unrecorded prompt files are cleaned up on abort,
	// while stdin brief reads retain OS default signal termination.
	caught := make([]os.Signal, 0, 3)
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		if sysSig, ok := sig.(syscall.Signal); ok && signal.Ignored(sysSig) {
			continue
		}
		caught = append(caught, sig)
	}
	var sigCtx context.Context
	var stop context.CancelFunc
	if len(caught) == 0 {
		// NotifyContext with no signals catches every signal; catch none instead.
		sigCtx, stop = context.WithCancel(ctx)
	} else {
		sigCtx, stop = signal.NotifyContext(ctx, caught...)
	}
	defer stop()
	if err := sigCtx.Err(); err != nil {
		return err
	}

	prep, err := target.Prepare(sigCtx, rexClient, rec.Name, stageEntry.Skills)
	if err != nil {
		return err
	}
	rec.CWD = prep.CWD
	rec.Main = prep.Main

	store := state.Open()
	promptPath, removePrompt, opened, err := openAndRecord(sigCtx, rexClient, store, stderr, target, &rec, profile, stageEntry.Role, prep.Skills, brief, prep.Session)
	windowOpened = opened
	if err != nil {
		return err
	}
	stop()

	if err := confirmStart(ctx, rexClient, store, stderr, target, rec, promptPath, removePrompt, readLaunchTimings()); err != nil {
		return err
	}

	return json.NewEncoder(stdout).Encode(newLaunchResult(rec, fallback))
}

func resolveProfile(opts launchOptions) (catalog.StageEntry, catalog.Profile, bool, error) {
	stageEntry, err := catalog.LookupStage(opts.stage.val, opts.axis.val, opts.axis.set)
	if err != nil {
		return catalog.StageEntry{}, catalog.Profile{}, false, err
	}

	var profile catalog.Profile
	if opts.stage.val != "" {
		profile, _ = catalog.LookupProfile(stageEntry.ModelRole)
	} else {
		stageEntry.Role = catalog.AdhocRole
		profile, _ = catalog.LookupProfile("builder")
	}

	overrideModelRole := false

	if opts.model.set {
		if p, ok := catalog.LookupProfile(opts.model.val); ok {
			profile = p
			overrideModelRole = true
		} else if catalog.ValidModelValue(opts.model.val) {
			profile.Model = opts.model.val
		} else {
			return catalog.StageEntry{}, catalog.Profile{}, false, fmt.Errorf("--model takes a role (builder, writer, critic) or a non-empty model id without whitespace, not %s", opts.model.val)
		}
	}

	if opts.harness.set {
		if harness.Known(opts.harness.val) {
			profile.Harness = opts.harness.val
		} else {
			return catalog.StageEntry{}, catalog.Profile{}, false, fmt.Errorf("--harness takes %s, not %s", harness.Names(), opts.harness.val)
		}
	}

	if opts.effort.set {
		if catalog.KnownEffort(opts.effort.val) {
			profile.Effort = opts.effort.val
		} else {
			return catalog.StageEntry{}, catalog.Profile{}, false, fmt.Errorf("--effort takes off, minimal, low, medium, high, xhigh, or max, not %s", opts.effort.val)
		}
	}

	chosen := opts.harness.set || (opts.model.set && !overrideModelRole)
	return stageEntry, profile, chosen, nil
}

func resolveTargetHost(ctx context.Context, opts launchOptions) (string, error) {
	if opts.host.set {
		return opts.host.val, nil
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

func openAndRecord(sigCtx context.Context, rexClient *rex.Client, store *state.Store, stderr io.Writer, target remote.Target, rec *state.Record, profile catalog.Profile, role, skillsText, brief, rexSession string) (string, func(), bool, error) {
	release, err := state.LockLaunches(sigCtx)
	if err != nil {
		return "", nil, false, err
	}
	defer release()

	baseName := reportBaseName(*rec)
	rec.Report, err = pickReportPath(store, filepath.Join(rec.Main, ".agents", "reports"), baseName)
	if err != nil {
		return "", nil, false, err
	}

	if err := sigCtx.Err(); err != nil {
		return "", nil, false, err
	}

	var promptReport string
	rec.RemoteReport, promptReport, err = target.PickReport(sigCtx, store, rec.Report, baseName)
	if err != nil {
		return "", nil, false, err
	}

	prompt := buildPrompt(*rec, role, skillsText, promptReport, brief)

	agentCmd, err := harness.Command(profile.Harness, role, profile.Model, profile.Effort, rec.CWD)
	if err != nil {
		return "", nil, false, err
	}
	if err := sigCtx.Err(); err != nil {
		return "", nil, false, err
	}
	fmt.Fprintf(stderr, "[subagent] %s harness %s model %s effort %s\n", rec.Name, profile.Harness, profile.Model, profile.Effort)

	promptPath, removePrompt, err := target.WritePrompt(sigCtx, rec.Name, prompt)
	if err != nil {
		return "", nil, false, err
	}
	keepPrompt := false
	defer func() {
		if !keepPrompt && removePrompt != nil {
			removePrompt()
		}
	}()

	launchCmd := target.ChildCommand(rec.Name, promptPath, rec.Caller, childScript, agentCmd)
	rec.Window, rec.Block, err = rexClient.WindowNew(sigCtx, rec.Host, rexSession, rec.Name, rec.CWD, launchCmd)
	if err != nil {
		if errors.Is(err, rex.ErrWindowNewOutput) {
			keepPrompt = true
			return "", nil, true, fmt.Errorf("%w (%s)", err, target.KeptPromptNote(promptPath))
		}
		exists, queryErr := windowExistsAfterFailure(rexClient, rec.Host, rexSession, rec.Name)
		if exists || queryErr != nil {
			keepPrompt = true
			reason := fmt.Sprintf("cannot confirm with Rex that window %s is closed on %s: %v", rec.Name, rec.Host, queryErr)
			if exists {
				reason = fmt.Sprintf("window %s is still open on %s", rec.Name, rec.Host)
			}
			return "", nil, true, fmt.Errorf("%w\n%s; %s", err, reason, target.KeptPromptNote(promptPath))
		}
		return "", nil, false, err
	}
	keepPrompt = true
	fmt.Fprintf(stderr, "[subagent] %s window %s block %s\n", rec.Name, rec.Window, rec.Block)

	if writeErr := store.Write(*rec); writeErr != nil {
		fmt.Fprintf(stderr, "[subagent] cannot record %s; close cannot reap it\n", rec.Window)
	}

	return promptPath, removePrompt, true, nil
}

func windowExistsAfterFailure(rexClient *rex.Client, host, session, name string) (bool, error) {
	bgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return rexClient.WindowExists(bgCtx, host, session, name)
}

func confirmStart(ctx context.Context, rexClient *rex.Client, store *state.Store, stderr io.Writer, target remote.Target, rec state.Record, promptPath string, removePrompt func(), timings launchTimings) error {
	alive := true
	for poll := 0; poll < timings.startupPolls; poll++ {
		if st, _ := rexClient.Alive(ctx, rec.Host, rec.Block); st != rex.StatusRunning {
			alive = false
			break
		}
		if !wait.Pause(ctx, timings.pollInterval) {
			return ctx.Err()
		}
	}
	if alive {
		if st, _ := rexClient.Alive(ctx, rec.Host, rec.Block); st != rex.StatusRunning {
			alive = false
		}
	}
	if !alive {
		if removePrompt != nil {
			removePrompt()
		}
		if tail := rexClient.CaptureTail(ctx, rec.Host, rec.Block, 15); tail != "" {
			fmt.Fprintln(stderr, tail)
		}
		return fmt.Errorf("agent start failed for %s; window %s is left open", rec.Name, rec.Window)
	}

	if !target.WaitPromptRead(ctx, promptPath, timings.pollInterval, timings.briefPolls) {
		return fmt.Errorf("cannot confirm that %s read its brief; window %s is left open", rec.Name, rec.Window)
	}

	_ = store.MarkBriefRead(rec.Window)
	return target.AfterBriefRead(ctx, rec)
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
		return ""
	}
	common := strings.TrimRight(string(out), "\r\n")
	if common == "" {
		return ""
	}
	parent := filepath.Dir(filepath.Clean(common))
	if phys, err := filepath.EvalSymlinks(parent); err == nil {
		return phys
	}
	return parent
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

const promptTemplate = `%s

You are %s. Start every message to the caller with [%s], exactly as written here; it is the [TAG] in the commands below.%s
Write your full report to %s; the completion report is one line pointing at it.
Report through recado to %s (` + "`$RECADO_MANAGER`" + ` in your environment). Its send and ask commands below are the complete route. Ask if the reporting command fails.
Run these exact commands to report and to ask (the address and tag are already filled in; never retype them):
%s "[%s] TASK COMPLETE: <one line>"
recado ask "$RECADO_MANAGER" "[%s] QUESTION: <question>"

%s

%s`

func buildPrompt(rec state.Record, role, skills, reportPath, brief string) string {
	meta := []string{"item=" + rec.Item}
	if rec.Stage != "" {
		meta = append(meta, "stage="+rec.Stage)
	}
	if rec.Axis != "" {
		meta = append(meta, "axis="+rec.Axis)
	}
	meta = append(meta, "report="+rec.Report)

	sendCmd := `recado send "$RECADO_MANAGER" --kind complete`
	for _, m := range meta {
		sendCmd += " --meta " + shell.Quote(m)
	}

	skillsBlock := ""
	if skills != "" {
		skillsBlock = "\nRead and follow these skills:\n" + skills
	}

	tag := launchTag(rec)
	escapedTag := doubleQuoteEscape(tag)
	rules := catalog.StageRules
	if rec.Stage == "" {
		rules = catalog.AdhocRules
	}

	return fmt.Sprintf(
		promptTemplate,
		role,
		tag,
		tag,
		skillsBlock,
		reportPath,
		rec.Caller,
		sendCmd,
		escapedTag,
		escapedTag,
		rules,
		brief,
	)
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
