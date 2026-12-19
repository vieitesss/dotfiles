package remote

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"subagent/internal/rex"
	"subagent/internal/shell"
	"subagent/internal/ssh"
	"subagent/internal/state"
	"subagent/internal/wait"
)

const remoteHookFailMarker = "__SUBAGENT_HOOK_FAIL__"

type remoteTarget struct {
	host        string
	sshTarget   string
	localCWD    string
	localMain   string
	repoRel     string
	headCommit  string
	baseCommits []string

	remoteHome      string
	remoteRepo      string
	remoteWT        string
	branch          string
	createdBranch   bool
	createdWorktree bool
}

func (r *remoteTarget) ValidateLocal(_ []string) error {
	target, err := SSHTarget(r.host)
	if err != nil {
		return err
	}
	r.sshTarget = target

	if r.localMain == "" {
		return fmt.Errorf("launch --host %s needs --cwd in a git repository: %s", r.host, r.localCWD)
	}
	headOut, err := gitOutput(r.localCWD, "rev-parse", "HEAD")
	if err != nil || headOut == "" {
		return fmt.Errorf("launch --host %s: %s has no commit to push", r.host, r.localCWD)
	}
	basesOut, err := gitOutput(r.localMain, "rev-list", "--max-parents=0", headOut)
	if err != nil {
		return fmt.Errorf("cannot determine base commit of %s", r.localMain)
	}
	bases := strings.Fields(basesOut)
	if len(bases) == 0 {
		return fmt.Errorf("cannot determine base commit of %s", r.localMain)
	}

	homePhys := evalPhysicalDir(state.ResolveHome())
	if r.localMain == homePhys {
		return fmt.Errorf("launch --host %s: repo is HOME (%s), cannot place it relative to ~", r.host, r.localMain)
	}
	rel, err := filepath.Rel(homePhys, r.localMain)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("launch --host %s: repo %s is not under %s; it cannot be placed relative to ~ on %s", r.host, r.localMain, homePhys, r.host)
	}

	r.headCommit = headOut
	r.baseCommits = bases
	r.repoRel = filepath.ToSlash(rel)
	return nil
}

func (r *remoteTarget) CheckCaller(ctx context.Context, _ *rex.Client, getCaller func(context.Context) (string, error)) (string, error) {
	raw, err := getCaller(ctx)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(raw, "recado://local/") {
		id := strings.TrimPrefix(raw, "recado://local/")
		if id == "" {
			return "", fmt.Errorf("recado whoami returned an unusable address: %s", raw)
		}
		hostName, err := os.Hostname()
		if err != nil || hostName == "" {
			return "", fmt.Errorf("cannot determine local hostname for %s: %w", raw, err)
		}
		return "recado+upstream://" + hostName + "/" + id, nil
	}
	if strings.HasPrefix(raw, "recado+upstream://") {
		return raw, nil
	}
	return "", fmt.Errorf("recado whoami returned an unusable address: %s", raw)
}

func (r *remoteTarget) Prepare(ctx context.Context, rexClient *rex.Client, name string, skills []string) (Prepared, error) {
	r.branch = name

	homeOut, err := r.runScript(ctx, nil, nil, `printf '%s\n' "$HOME"`)
	if err != nil {
		return Prepared{}, fmt.Errorf("ssh %s failed while looking up HOME on %s", r.host, r.host)
	}
	remoteHome := strings.TrimRight(homeOut, "\r\n")
	if !strings.HasPrefix(remoteHome, "/") {
		return Prepared{}, fmt.Errorf("ssh %s returned an unusable HOME: %s", r.host, remoteHome)
	}
	r.remoteHome = remoteHome
	r.remoteRepo = path.Join(remoteHome, r.repoRel)
	r.remoteWT = path.Join(remoteHome, "personal", filepath.Base(r.localMain)+"-"+name)

	if err := r.prepareRepoAndWorktree(ctx, name); err != nil {
		return Prepared{}, err
	}
	if err := r.runMiseAndSetup(ctx); err != nil {
		return Prepared{}, err
	}
	skillsText, err := r.resolveSkills(ctx, skills)
	if err != nil {
		return Prepared{}, err
	}
	session, err := rexClient.EnsureSession(ctx, r.host, "subagents", r.remoteHome)
	if err != nil {
		return Prepared{}, err
	}
	return Prepared{
		CWD:     r.remoteWT,
		Main:    r.localMain,
		Skills:  skillsText,
		Session: session,
	}, nil
}

func (r *remoteTarget) prepareRepoAndWorktree(ctx context.Context, branch string) error {
	args := make([]string, 0, 3+len(r.baseCommits))
	args = append(args, r.remoteRepo, r.remoteWT, "refs/heads/"+branch)
	args = append(args, r.baseCommits...)

	const inspectScript = `repo="$1"; wt="$2"; ref="$3"; shift 3; ` +
		`if [ -e "$wt" ] || [ -L "$wt" ]; then printf 'wt-exists\n'; exit 0; fi; ` +
		`if [ ! -e "$repo" ] && [ ! -L "$repo" ]; then printf 'repo-missing\n'; exit 0; fi; ` +
		`if [ ! -d "$repo" ] || ! git -C "$repo" rev-parse --git-dir >/dev/null 2>&1; then printf 'repo-not-git\n'; exit 0; fi; ` +
		`ready=0; for base in "$@"; do if git -C "$repo" cat-file -e "$base^{commit}" >/dev/null 2>&1; then ready=1; break; fi; done; ` +
		`if [ "$ready" -ne 1 ]; then printf 'repo-lacks-base\n'; exit 0; fi; ` +
		`if git -C "$repo" show-ref --verify --quiet "$ref"; then printf 'branch-exists\n'; exit 0; fi; ` +
		`printf 'repo-ready\n'`

	stateOut, err := r.runScript(ctx, nil, args, inspectScript)
	if err != nil {
		return fmt.Errorf("ssh %s failed while checking %s", r.host, r.remoteRepo)
	}
	switch strings.TrimSpace(stateOut) {
	case "wt-exists":
		return fmt.Errorf("remote worktree already exists on %s: %s; refusing to overwrite", r.host, r.remoteWT)
	case "repo-not-git":
		return fmt.Errorf("remote path on %s is not a git repo: %s; refusing to overwrite", r.host, r.remoteRepo)
	case "repo-lacks-base":
		return fmt.Errorf("remote repo on %s lacks base commit (looked for roots %s): %s; refusing to overwrite", r.host, strings.Join(r.baseCommits, " "), r.remoteRepo)
	case "branch-exists":
		return fmt.Errorf("remote branch already exists on %s: %s; refusing to overwrite", r.host, branch)
	case "repo-missing":
		if _, err := r.runScript(ctx, nil, []string{r.remoteRepo}, `mkdir -p "$(dirname "$1")" && git init -q "$1"`); err != nil {
			return fmt.Errorf("cannot initialize remote repo on %s: %s", r.host, r.remoteRepo)
		}
	case "repo-ready":
	default:
		return fmt.Errorf("ssh %s returned unexpected state %q for %s", r.host, strings.TrimSpace(stateOut), r.remoteRepo)
	}

	r.createdBranch = true
	if err := r.gitPush(ctx, branch); err != nil {
		return err
	}

	personalDir := path.Join(r.remoteHome, "personal")
	r.createdWorktree = true
	if _, err := r.runScript(ctx, nil, []string{personalDir, r.remoteRepo, r.remoteWT, branch},
		`mkdir -p "$1" && git -C "$2" worktree add "$3" "$4"`); err != nil {
		return fmt.Errorf("cannot create remote worktree %s on %s", r.remoteWT, r.host)
	}
	return nil
}

func (r *remoteTarget) gitPush(ctx context.Context, branch string) error {
	cmd := exec.CommandContext(ctx, "git", "-C", r.localMain, "push", r.sshTarget+":"+r.repoRel, r.headCommit+":refs/heads/"+branch)
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if os.Getenv("GIT_SSH_COMMAND") == "" {
		env = append(env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=10")
	}
	cmd.Env = env
	configureGroupCancel(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("git push to %s failed for %s: %s", r.host, r.remoteRepo, msg)
		}
		return fmt.Errorf("git push to %s failed for %s: %w", r.host, r.remoteRepo, err)
	}
	return nil
}

func (r *remoteTarget) runMiseAndSetup(ctx context.Context) error {
	if _, err := r.runScript(ctx, nil, []string{r.remoteWT},
		`cd "$1" && if command -v mise >/dev/null 2>&1; then mise trust; fi`); err != nil {
		return fmt.Errorf("mise trust failed in %s on %s", r.remoteWT, r.host)
	}

	const setupScript = `wt="$1"; repo="$2"; ` +
		`hook="$wt/.agents/worktree-setup"; ` +
		`if [ ! -f "$hook" ] || [ ! -x "$hook" ]; then ` +
		`hook="$repo/.agents/worktree-setup"; ` +
		`if [ ! -f "$hook" ] || [ ! -x "$hook" ]; then exit 0; fi; ` +
		`fi; ` +
		`cd "$wt" || exit 1; ` +
		`out_file=$(mktemp "${TMPDIR:-/tmp}/subagent-worktree-setup.XXXXXX") || exit 1; ` +
		`trap 'rm -f "$out_file"' EXIT; ` +
		`rc=0; "$hook" >"$out_file" 2>&1 || rc=$?; ` +
		`if [ "$rc" -eq 0 ]; then exit 0; fi; ` +
		`printf '%s\n%s\n%d\n' '` + remoteHookFailMarker + `' "$hook" "$rc"; cat "$out_file"`

	out, err := r.runScript(ctx, nil, []string{r.remoteWT, r.remoteRepo}, setupScript)
	if err != nil {
		return fmt.Errorf("worktree setup failed in %s on %s: %w", r.remoteWT, r.host, err)
	}
	prefix := remoteHookFailMarker + "\n"
	if strings.HasPrefix(out, prefix) {
		rest := strings.TrimPrefix(out, prefix)
		lines := strings.SplitN(rest, "\n", 3)
		hookPath, rcStr, hookOut := "", "", ""
		if len(lines) > 0 {
			hookPath = lines[0]
		}
		if len(lines) > 1 {
			rcStr = lines[1]
		}
		if len(lines) > 2 {
			hookOut = strings.TrimRight(lines[2], "\n")
		}
		code, _ := strconv.Atoi(rcStr)
		return fmt.Errorf("worktree setup failed (%s) in %s (exit %d):\n%s", hookPath, r.remoteWT, code, hookOut)
	}
	return nil
}

func (r *remoteTarget) resolveSkills(ctx context.Context, names []string) (string, error) {
	if len(names) == 0 {
		return "", nil
	}
	args := make([]string, 0, 5+len(names))
	args = append(args,
		path.Join(r.remoteWT, ".agents", "skills"),
		path.Join(r.remoteRepo, ".agents", "skills"),
		path.Join(r.remoteHome, ".agents", "skills"),
		path.Join(r.remoteHome, ".pi", "agent", "skills"),
		path.Join(r.remoteHome, ".gemini", "config", "skills"),
	)
	args = append(args, names...)

	const skillScript = `r1="$1"; r2="$2"; r3="$3"; r4="$4"; r5="$5"; shift 5; ` +
		`for name in "$@"; do found=""; ` +
		`for root in "$r1" "$r2" "$r3" "$r4" "$r5"; do cand="$root/$name/SKILL.md"; if [ -f "$cand" ]; then found="$cand"; break; fi; done; ` +
		`if [ -n "$found" ]; then printf 'ok\t%s\n' "$found"; else printf 'missing\t%s\n' "$name"; fi; ` +
		`done`

	out, err := r.runScript(ctx, nil, args, skillScript)
	if err != nil {
		return "", fmt.Errorf("cannot resolve skills on %s: %w", r.host, err)
	}
	var missing []string
	var buf strings.Builder
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	for i, line := range lines {
		if i >= len(names) {
			break
		}
		kind, val, ok := strings.Cut(line, "\t")
		if !ok {
			return "", fmt.Errorf("unexpected skill lookup output on %s: %s", r.host, line)
		}
		if kind == "missing" {
			missing = append(missing, val)
			continue
		}
		fmt.Fprintf(&buf, "- %s: %s\n", names[i], val)
	}
	if len(lines) != len(names) {
		return "", fmt.Errorf("unexpected skill count on %s: got %d, want %d", r.host, len(lines), len(names))
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("skills not installed for %s: %s", r.remoteWT, strings.Join(missing, " "))
	}
	return buf.String(), nil
}

func (r *remoteTarget) PickReport(ctx context.Context, store *state.Store, _, reportName string) (string, string, error) {
	records, err := store.List()
	if err != nil {
		return "", "", err
	}
	reportDir := path.Join(r.remoteRepo, ".agents", "reports")
	args := make([]string, 0, 2+len(records))
	args = append(args, reportDir, reportName)
	for _, rec := range records {
		if rec.Host == r.host && rec.RemoteReport != "" {
			args = append(args, rec.RemoteReport)
		}
	}

	const reportScript = `dir="$1"; name="$2"; shift 2; ` +
		`mkdir -p "$dir" || exit 1; ` +
		`round=1; ` +
		`while :; do ` +
		`if [ "$round" -eq 1 ]; then cand="$dir/$name.md"; else cand="$dir/$name-r$round.md"; fi; ` +
		`taken=0; ` +
		`if [ -e "$cand" ]; then taken=1; else for u in "$@"; do if [ "$u" = "$cand" ]; then taken=1; break; fi; done; fi; ` +
		`if [ "$taken" -eq 0 ]; then printf '%s\n' "$cand"; exit 0; fi; ` +
		`round=$((round + 1)); ` +
		`done`

	out, err := r.runScript(ctx, nil, args, reportScript)
	if err != nil {
		return "", "", fmt.Errorf("cannot prepare remote report on %s: %w", r.host, err)
	}
	remoteReport := strings.TrimSuffix(strings.TrimSuffix(out, "\n"), "\r")
	if remoteReport == "" {
		return "", "", fmt.Errorf("cannot prepare remote report on %s: empty path", r.host)
	}
	return remoteReport, remoteReport, nil
}

func (r *remoteTarget) WritePrompt(ctx context.Context, _ string, promptText string) (string, func(), error) {
	payload := promptText + "\n"
	localCmd := exec.CommandContext(ctx, "cksum")
	localCmd.Stdin = strings.NewReader(payload)
	localOut, err := localCmd.Output()
	if err != nil {
		return "", nil, fmt.Errorf("cannot checksum prompt locally: %w", err)
	}
	wantFields := strings.Fields(string(localOut))
	if len(wantFields) < 2 {
		return "", nil, fmt.Errorf("unexpected local cksum output: %q", string(localOut))
	}

	out, err := r.runScript(ctx, nil, nil, `mktemp "${TMPDIR:-/tmp}/subagent-prompt.XXXXXX"`)
	if err != nil {
		return "", nil, fmt.Errorf("cannot create a prompt file on %s", r.host)
	}
	promptPath := strings.TrimSuffix(strings.TrimSuffix(out, "\n"), "\r")
	if promptPath == "" {
		return "", nil, fmt.Errorf("cannot create a prompt file on %s", r.host)
	}
	remove := func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = r.runScript(bgCtx, nil, []string{promptPath}, `rm -f "$1"`)
	}

	sumOut, err := r.runScript(ctx, strings.NewReader(payload), []string{promptPath}, `cat > "$1" && cksum < "$1"`)
	if err != nil {
		remove()
		return "", nil, fmt.Errorf("cannot copy the prompt to %s", r.host)
	}
	gotFields := strings.Fields(sumOut)
	if len(gotFields) < 2 || gotFields[0] != wantFields[0] || gotFields[1] != wantFields[1] {
		remove()
		return "", nil, fmt.Errorf("the prompt reached %s damaged; launch again", r.host)
	}
	return promptPath, remove, nil
}

func (r *remoteTarget) ChildCommand(name, promptPath, caller, childScript string, agentCmd []string) []string {
	cmd := make([]string, 0, 6+len(agentCmd))
	cmd = append(cmd, "/bin/sh", "-c", childScript, name, promptPath, caller)
	cmd = append(cmd, agentCmd...)
	return cmd
}

func (r *remoteTarget) WaitPromptRead(ctx context.Context, promptPath string, pollInterval time.Duration, maxPolls int) bool {
	for poll := 0; ; poll++ {
		if _, err := r.runScript(ctx, nil, []string{promptPath}, `[ ! -e "$1" ]`); err == nil {
			return true
		}
		if poll >= maxPolls {
			return false
		}
		if !wait.Pause(ctx, pollInterval) {
			return false
		}
	}
}

func (r *remoteTarget) AfterBriefRead(ctx context.Context, rec state.Record) error {
	cmd := exec.CommandContext(ctx, "recado", "send", "recado://"+rec.Host+"/"+rec.Name, "ack")
	out, err := cmd.CombinedOutput()
	if err != nil {
		line := firstNonEmptyLine(string(out))
		if line == "" {
			line = err.Error()
		}
		return fmt.Errorf("relay ack failed: %s; remote window %s (%s) on %s is open", line, rec.Window, rec.Block, rec.Host)
	}
	return nil
}

func (r *remoteTarget) KeptPromptNote(promptPath string) string {
	return fmt.Sprintf("prompt file kept on %s at %s; kept remote worktree %s and branch %s", r.host, promptPath, r.remoteWT, r.branch)
}

func (r *remoteTarget) Cleanup() error {
	if !r.createdWorktree && !r.createdBranch {
		return nil
	}
	bgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var left []string
	if r.createdWorktree {
		if _, err := r.runScript(bgCtx, nil, []string{r.remoteRepo, r.remoteWT},
			`git -C "$1" worktree remove --force "$2" >/dev/null 2>&1 || { rm -rf "$2" && git -C "$1" worktree prune >/dev/null 2>&1; }`); err != nil {
			left = append(left, fmt.Sprintf("remote worktree %s", r.remoteWT))
		}
		r.createdWorktree = false
	}
	if r.createdBranch {
		if _, err := r.runScript(bgCtx, nil, []string{r.remoteRepo, r.branch},
			`git -C "$1" branch -D "$2" >/dev/null 2>&1 || ! git -C "$1" show-ref --verify --quiet "refs/heads/$2"`); err != nil {
			left = append(left, fmt.Sprintf("branch %s", r.branch))
		}
		r.createdBranch = false
	}
	if len(left) > 0 {
		return fmt.Errorf("cleanup failed on %s; %s may be left", r.host, strings.Join(left, " and "))
	}
	return nil
}

// runScript is the single boundary where values reach remote shells, always
// quoted via shell.Quote into positional parameters (`set -- ...`).
func (r *remoteTarget) runScript(ctx context.Context, stdin io.Reader, args []string, body string) (string, error) {
	return runRemoteScript(ctx, r.sshTarget, stdin, args, body)
}

func buildRemoteScript(args []string, body string) string {
	var script strings.Builder
	script.WriteString(`PATH="$HOME/.local/bin:$HOME/.local/share/mise/shims:$PATH"; export PATH; `)
	if len(args) > 0 {
		script.WriteString("set --")
		for _, arg := range args {
			script.WriteByte(' ')
			script.WriteString(shell.Quote(arg))
		}
		script.WriteString("; ")
	}
	script.WriteString(body)
	return script.String()
}

func runRemoteScript(ctx context.Context, sshTarget string, stdin io.Reader, args []string, body string) (string, error) {
	script := buildRemoteScript(args, body)
	cmd, err := ssh.Command(ctx, sshTarget, script)
	if err != nil {
		return "", err
	}
	if stdin != nil {
		cmd.Stdin = stdin
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	configureGroupCancel(cmd)
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return "", fmt.Errorf("%w: %s", err, msg)
		}
		return "", err
	}
	return outBuf.String(), nil
}

func configureGroupCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 200 * time.Millisecond
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

func gitOutput(dir string, args ...string) (string, error) {
	fullArgs := append([]string{"-C", dir}, args...)
	out, err := exec.Command("git", fullArgs...).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(out), "\r\n"), nil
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
