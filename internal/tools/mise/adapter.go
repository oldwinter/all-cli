package mise

import (
	"context"
	"fmt"
	"strings"

	"github.com/oldwinter/all-cli/internal/execx"
)

type Adapter struct {
	runner execx.Runner
}

func New(runner execx.Runner) Adapter {
	return Adapter{runner: runner}
}

func (a Adapter) Current(ctx context.Context) (map[string]string, []string, []string, error) {
	res := a.runner.Run(ctx, "mise", "current")
	if res.Err != nil {
		return nil, nil, []string{execx.ErrMessage(res)}, fmt.Errorf("mise current failed (exit=%d)", res.ExitCode)
	}
	return parseMiseCurrent(res.Stdout)
}

func parseMiseCurrent(stdout string) (map[string]string, []string, []string, error) {
	out := map[string]string{}
	warnings := []string{}
	errs := []string{}

	for _, rawLine := range strings.Split(stdout, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			warnings = append(warnings, "unexpected mise current output line: "+line)
			continue
		}
		tool := fields[0]
		version := fields[1]
		if tool == "" || version == "" {
			continue
		}
		out[tool] = version
	}
	return out, warnings, errs, nil
}
