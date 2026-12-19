package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"

	"subagent/internal/rex"
	"subagent/internal/state"
)

var windowTargetNotFoundRe = regexp.MustCompile(`(?i)window target .*not found`)

func runClose(ctx context.Context, errOut io.Writer, args []string) (int, error) {
	if len(args) != 1 {
		return 1, errors.New("close needs exactly one WINDOW")
	}
	target := args[0]

	rec, statePath, ok, err := resolveTarget(state.DefaultStore(), target)
	if err != nil {
		return 1, err
	}
	if !ok {
		return 1, fmt.Errorf("no Subagent or window named %s", target)
	}

	host := rec.Host
	if host == "" {
		host = "local"
	}
	if host != "local" {
		return 1, fmt.Errorf("remote close for %s is not built yet", host)
	}

	rexClient, err := rex.Find()
	if err != nil {
		return 1, err
	}

	closeOut, closeCode, closeErr := rexClient.CloseWindow(ctx, "", rec.Window)
	switch {
	case closeCode == 0:
		fmt.Fprintf(errOut, "[subagent] closed window %s\n", rec.Window)
	case closeCode == 3 && windowTargetNotFoundRe.MatchString(closeOut):
		fmt.Fprintf(errOut, "[subagent] window %s is already gone\n", rec.Window)
	default:
		msg := closeOut
		if msg == "" && closeErr != nil {
			msg = closeErr.Error()
		}
		fmt.Fprintf(errOut, "[subagent] rex could not close window %s: %s\n", rec.Window, msg)
		fmt.Fprintf(errOut, "[subagent] kept record %s; stopped nothing\n", statePath)
		return 1, nil
	}

	if err := state.RemoveFile(statePath); err != nil {
		return 1, err
	}
	return 0, nil
}
