package kargo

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

func (a Adapter) Configured(ctx context.Context) (bool, []string, []string, error) {
	cfg, warnings, errs, err := a.ViewConfig(ctx)
	if err != nil {
		return false, warnings, errs, err
	}
	return strings.TrimSpace(cfg.APIAddress) != "", warnings, errs, nil
}

func (a Adapter) Current(ctx context.Context) (map[string]string, []string, []string, error) {
	cfg, warnings, errs, err := a.ViewConfig(ctx)
	if err != nil {
		return nil, warnings, errs, err
	}
	out := map[string]string{}
	if strings.TrimSpace(cfg.APIAddress) != "" {
		out["api_address"] = cfg.APIAddress
	}
	if strings.TrimSpace(cfg.DefaultProject) != "" {
		out["project"] = cfg.DefaultProject
	}
	return out, warnings, errs, nil
}

type Config struct {
	APIAddress     string
	DefaultProject string
}

func (a Adapter) ViewConfig(ctx context.Context) (Config, []string, []string, error) {
	res := a.runner.Run(ctx, "kargo", "config", "view")
	if res.Err != nil {
		return Config{}, nil, []string{execx.ErrMessage(res)}, fmt.Errorf("kargo config view failed (exit=%d)", res.ExitCode)
	}
	return parseConfigView(res.Stdout)
}

func (a Adapter) SetDefaultProject(ctx context.Context, project string) error {
	if err := execx.ValidateArg("kargo project", project); err != nil {
		return err
	}
	res := a.runner.Run(ctx, "kargo", "config", "set-project", "--", project)
	if res.Err != nil {
		return fmt.Errorf("kargo config set-project failed (exit=%d): %s", res.ExitCode, execx.ErrMessage(res))
	}
	return nil
}

func parseConfigView(stdout string) (Config, []string, []string, error) {
	cfg := Config{}
	warnings := []string{}
	errs := []string{}

	for _, rawLine := range strings.Split(stdout, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		val = strings.Trim(val, `"'`)

		switch key {
		case "apiAddress":
			cfg.APIAddress = val
		case "defaultProject":
			cfg.DefaultProject = val
		case "bearerToken", "refreshToken":
			// ignore (even if redacted)
		default:
			// ignore
		}
	}
	return cfg, warnings, errs, nil
}
