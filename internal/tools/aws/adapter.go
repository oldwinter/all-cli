package aws

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/oldwinter/all-cli/internal/execx"
)

type Adapter struct {
	runner execx.Runner
}

func New(runner execx.Runner) Adapter {
	return Adapter{runner: runner}
}

func (a Adapter) Configured(ctx context.Context) (bool, []string, []string, error) {
	profiles, warnings, errs, err := a.ListProfiles(ctx)
	if err != nil {
		return false, warnings, errs, err
	}
	return len(profiles) > 0, warnings, errs, nil
}

func (a Adapter) ListProfiles(ctx context.Context) ([]string, []string, []string, error) {
	res := a.runner.Run(ctx, "aws", "configure", "list-profiles")
	if res.Err != nil {
		errMsg := strings.TrimSpace(res.Stderr)
		if errMsg == "" {
			errMsg = res.Err.Error()
		}
		return nil, nil, []string{errMsg}, fmt.Errorf("aws configure list-profiles failed (exit=%d)", res.ExitCode)
	}

	var out []string
	for _, line := range strings.Split(res.Stdout, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return out, nil, nil, nil
}

func (a Adapter) Current(ctx context.Context) (map[string]string, []string, []string, error) {
	profile := currentProfile()
	out := map[string]string{
		"profile": profile,
	}
	warnings := []string{}
	errs := []string{}

	region := execx.FirstNonEmpty(os.Getenv("AWS_REGION"), os.Getenv("AWS_DEFAULT_REGION"))
	format := strings.TrimSpace(os.Getenv("AWS_DEFAULT_OUTPUT"))

	var (
		rVal, fVal   string
		rWarn, fWarn []string
		rErrs, fErrs []string
		wg           sync.WaitGroup
	)
	if region == "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rVal, rWarn, rErrs, _ = a.configureGet(ctx, profile, "region", false)
		}()
	}
	if format == "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fVal, fWarn, fErrs, _ = a.configureGet(ctx, profile, "output", true)
		}()
	}
	wg.Wait()

	if region == "" {
		warnings = append(warnings, rWarn...)
		errs = append(errs, rErrs...)
		region = strings.TrimSpace(rVal)
	}
	if region != "" {
		out["region"] = region
	}

	if format == "" {
		warnings = append(warnings, fWarn...)
		errs = append(errs, fErrs...)
		format = strings.TrimSpace(fVal)
	}
	if format != "" {
		out["output"] = format
	}

	return out, warnings, errs, nil
}

func currentProfile() string {
	p := execx.FirstNonEmpty(os.Getenv("AWS_PROFILE"), os.Getenv("AWS_DEFAULT_PROFILE"))
	if p == "" {
		return "default"
	}
	return p
}

func (a Adapter) configureGet(ctx context.Context, profile, key string, optional bool) (string, []string, []string, error) {
	if err := execx.ValidateRequiredArg("aws profile", profile); err != nil {
		return "", nil, []string{err.Error()}, err
	}
	if err := execx.ValidateRequiredArg("aws config key", key); err != nil {
		return "", nil, []string{err.Error()}, err
	}
	res := a.runner.Run(ctx, "aws", "configure", "get", key, "--profile", profile)
	if res.Err != nil {
		// AWS CLI returns exit 1 with empty stderr when an optional config value is unset.
		if optional && strings.TrimSpace(res.Stderr) == "" && res.ExitCode == 1 {
			return "", nil, nil, nil
		}
		return "", nil, []string{execx.ErrMessage(res)}, fmt.Errorf("aws configure get %s failed (exit=%d)", key, res.ExitCode)
	}
	return strings.TrimSpace(res.Stdout), nil, nil, nil
}
