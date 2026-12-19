package main

import (
	"context"
	"fmt"
	"io"

	"subagent/internal/placement"
)

func runPlace(ctx context.Context, out, errOut io.Writer, args []string) (int, error) {
	if len(args) != 0 {
		fmt.Fprintln(errOut, "usage: subagent place")
		return 2, nil
	}

	res, err := placement.Place(ctx)
	if err != nil {
		return 1, err
	}

	for _, line := range res.Lines {
		if _, err := fmt.Fprintln(out, line); err != nil {
			return 1, err
		}
	}

	if res.Host != "" {
		if _, err := fmt.Fprintf(out, "%s: %s\n", res.Host, res.Reason); err != nil {
			return 1, err
		}
		return 0, nil
	}

	if _, err := fmt.Fprintln(out, res.Reason); err != nil {
		return 1, err
	}
	return 1, nil
}
