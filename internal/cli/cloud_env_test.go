package cli

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/oldwinter/all-cli/internal/execx"
)

func stubCloudEnvEnv(t *testing.T, env map[string]string, goos string) {
	t.Helper()
	oldGetenv := cloudEnvGetenv
	oldGOOS := cloudEnvGOOS
	cloudEnvGetenv = func(key string) string {
		return env[key]
	}
	cloudEnvGOOS = goos
	t.Cleanup(func() {
		cloudEnvGetenv = oldGetenv
		cloudEnvGOOS = oldGOOS
	})
}

func stubCloudEnvPlatform(t *testing.T, shellEnv, psModulePath, goos string) {
	t.Helper()
	stubCloudEnvEnv(t, map[string]string{
		"SHELL":        shellEnv,
		"PSModulePath": psModulePath,
	}, goos)
}

func TestAWSEnvCrossPlatformShellsAndUnset(t *testing.T) {
	runner := cliFakeRunner{
		results: map[string]execx.CmdResult{
			"aws configure list-profiles": {Stdout: "default\nprod-us\n"},
		},
	}

	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "sh set", args: []string{"env", "prod-us", "--shell", "sh"}, want: "export AWS_PROFILE='prod-us'"},
		{name: "bash set", args: []string{"env", "prod-us", "--shell", "bash"}, want: "export AWS_PROFILE='prod-us'"},
		{name: "zsh set", args: []string{"env", "prod-us", "--shell", "zsh"}, want: "export AWS_PROFILE='prod-us'"},
		{name: "fish set", args: []string{"env", "prod-us", "--shell", "fish"}, want: "set -gx AWS_PROFILE 'prod-us'"},
		{name: "powershell set", args: []string{"env", "prod-us", "--shell", "powershell"}, want: "$env:AWS_PROFILE = 'prod-us'"},
		{name: "pwsh alias set", args: []string{"env", "prod-us", "--shell", "pwsh"}, want: "$env:AWS_PROFILE = 'prod-us'"},
		{name: "sh unset", args: []string{"env", "--unset", "--shell", "sh"}, want: "unset AWS_PROFILE AWS_DEFAULT_PROFILE"},
		{name: "fish unset", args: []string{"env", "--unset", "--shell", "fish"}, want: "set -e AWS_PROFILE AWS_DEFAULT_PROFILE"},
		{name: "powershell unset", args: []string{"env", "--unset", "--shell", "powershell"}, want: "Remove-Item Env:AWS_PROFILE -ErrorAction SilentlyContinue\nRemove-Item Env:AWS_DEFAULT_PROFILE -ErrorAction SilentlyContinue"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, err := executeTestCommand(t, newAWSCommand(&rootOptions{Timeout: time.Second}, runner), tt.args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if stderr != "" {
				t.Fatalf("unexpected stderr: %q", stderr)
			}
			if got := strings.TrimSpace(stdout); got != tt.want {
				t.Fatalf("stdout = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAliyunEnvCrossPlatformShellsAndUnset(t *testing.T) {
	stubCloudEnvEnv(t, map[string]string{}, "darwin")

	runner := cliFakeRunner{
		results: map[string]execx.CmdResult{
			"aliyun configure list": {
				Stdout: `Profile   | Credential         | Valid   | Region      | Language
--------- | ------------------ | ------- | ----------- | --------
default * | AK:***6ps          | Valid   | cn-hangzhou | zh
staging   | AK:***123          | Valid   | cn-shanghai | en
`,
			},
		},
	}

	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "zsh set", args: []string{"env", "staging", "--shell", "zsh"}, want: "export ALIBABA_CLOUD_PROFILE='staging'"},
		{name: "fish set", args: []string{"env", "staging", "--shell", "fish"}, want: "set -gx ALIBABA_CLOUD_PROFILE 'staging'"},
		{name: "powershell set", args: []string{"env", "staging", "--shell", "powershell"}, want: "$env:ALIBABA_CLOUD_PROFILE = 'staging'"},
		{name: "bash unset", args: []string{"env", "--unset", "--shell", "bash"}, want: "unset ALIBABA_CLOUD_PROFILE ALIBABACLOUD_PROFILE ALICLOUD_PROFILE"},
		{name: "fish unset", args: []string{"env", "--unset", "--shell", "fish"}, want: "set -e ALIBABA_CLOUD_PROFILE ALIBABACLOUD_PROFILE ALICLOUD_PROFILE"},
		{name: "powershell unset", args: []string{"env", "--unset", "--shell", "powershell"}, want: "Remove-Item Env:ALIBABA_CLOUD_PROFILE -ErrorAction SilentlyContinue\nRemove-Item Env:ALIBABACLOUD_PROFILE -ErrorAction SilentlyContinue\nRemove-Item Env:ALICLOUD_PROFILE -ErrorAction SilentlyContinue"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, err := executeTestCommand(t, newAliyunCommand(&rootOptions{Timeout: time.Second}, runner), tt.args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if stderr != "" {
				t.Fatalf("unexpected stderr: %q", stderr)
			}
			if got := strings.TrimSpace(stdout); got != tt.want {
				t.Fatalf("stdout = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCloudEnvShellAutoDetection(t *testing.T) {
	tests := []struct {
		name      string
		shellEnv  string
		psModule  string
		goos      string
		wantCmd   string
		wantError string
	}{
		{name: "zsh from SHELL", shellEnv: "/bin/zsh", goos: "darwin", wantCmd: "export AWS_PROFILE='dev'"},
		{name: "fish from SHELL", shellEnv: "/opt/homebrew/bin/fish", goos: "darwin", wantCmd: "set -gx AWS_PROFILE 'dev'"},
		{name: "pwsh.exe path", shellEnv: `C:\Program Files\PowerShell\7\pwsh.exe`, goos: "windows", wantCmd: "$env:AWS_PROFILE = 'dev'"},
		{name: "windows empty SHELL", shellEnv: "", goos: "windows", wantCmd: "$env:AWS_PROFILE = 'dev'"},
		{name: "PSModulePath fallback", shellEnv: "", psModule: "/usr/local/share/powershell", goos: "linux", wantCmd: "$env:AWS_PROFILE = 'dev'"},
		{name: "posix empty SHELL defaults sh", shellEnv: "", goos: "linux", wantCmd: "export AWS_PROFILE='dev'"},
		{name: "unsupported SHELL", shellEnv: "/usr/bin/csh", goos: "linux", wantError: "cannot detect supported shell"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubCloudEnvPlatform(t, tt.shellEnv, tt.psModule, tt.goos)
			stdout, _, err := executeTestCommand(t, newAWSCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}), "env", "dev", "--no-verify")
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("err = %v, want substring %q", err, tt.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := strings.TrimSpace(stdout); got != tt.wantCmd {
				t.Fatalf("stdout = %q, want %q", got, tt.wantCmd)
			}
		})
	}
}

func TestCloudEnvRejectsShellInjectionAttempts(t *testing.T) {
	injections := []string{
		"prod; rm -rf /",
		"prod && id",
		"prod | cat /etc/passwd",
		"$(whoami)",
		"`whoami`",
		"prod'$(id)'",
		`prod"test"`,
		"prod\nexport EVIL=1",
		"prod\rbar",
		"prod space",
		"prod\ttab",
		"prod$HOME",
		`prod\escape`,
		"prod\x1b[31m",
		"-leading-dash",
		"",
	}

	for _, bad := range injections {
		// cliFakeRunner fails on any command; validation must reject BEFORE calling runner.
		_, _, err := executeTestCommand(t, newAWSCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}), "env", "--shell", "sh", "--no-verify", "--", bad)
		if err == nil {
			t.Errorf("aws env accepted unsafe profile %q", bad)
			continue
		}
		if strings.Contains(err.Error(), "\x1b") {
			t.Errorf("error leaked raw terminal escape for %q: %q", bad, err.Error())
		}

		_, _, err = executeTestCommand(t, newAliyunCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}), "env", "--shell", "sh", "--no-verify", "--", bad)
		if err == nil {
			t.Errorf("aliyun env accepted unsafe profile %q", bad)
		}
	}
}

func TestCloudEnvVerificationAndNoVerify(t *testing.T) {
	awsRunner := cliFakeRunner{
		results: map[string]execx.CmdResult{
			"aws configure list-profiles": {Stdout: "default\ndev\n"},
		},
	}

	// Missing profile lists available profiles.
	_, _, err := executeTestCommand(t, newAWSCommand(&rootOptions{Timeout: time.Second}, awsRunner), "env", "prod", "--shell", "sh")
	if err == nil || !strings.Contains(err.Error(), "available: default, dev") || !strings.Contains(err.Error(), "--no-verify") {
		t.Fatalf("expected missing profile error with available list, got: %v", err)
	}

	// --no-verify bypasses adapter completely.
	stdout, _, err := executeTestCommand(t, newAWSCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}), "env", "prod", "--shell", "sh", "--no-verify")
	if err != nil {
		t.Fatalf("expected --no-verify success, got: %v", err)
	}
	if strings.TrimSpace(stdout) != "export AWS_PROFILE='prod'" {
		t.Fatalf("unexpected stdout: %q", stdout)
	}

	// Verification failure when adapter errors.
	failingRunner := cliFakeRunner{
		results: map[string]execx.CmdResult{
			"aliyun configure list": {
				ExitCode: 1,
				Err:      errors.New("exit status 1"),
				Stderr:   "aliyun missing",
			},
		},
	}
	_, _, err = executeTestCommand(t, newAliyunCommand(&rootOptions{Timeout: time.Second}, failingRunner), "env", "prod", "--shell", "sh")
	if err == nil || !strings.Contains(err.Error(), "--no-verify") {
		t.Fatalf("expected verify failure hinting --no-verify, got: %v", err)
	}

	// Verification failure when no local profiles exist.
	emptyAWSRunner := cliFakeRunner{
		results: map[string]execx.CmdResult{
			"aws configure list-profiles": {Stdout: "\n"},
		},
	}
	_, _, err = executeTestCommand(t, newAWSCommand(&rootOptions{Timeout: time.Second}, emptyAWSRunner), "env", "prod", "--shell", "sh")
	if err == nil || !strings.Contains(err.Error(), "no local profiles configured") {
		t.Fatalf("expected empty profiles error, got: %v", err)
	}

	// Safe complex profile characters pass validation with --no-verify.
	stubCloudEnvEnv(t, map[string]string{}, "darwin")
	stdout, _, err = executeTestCommand(t, newAliyunCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}), "env", "org/prod:admin@work+1", "--shell", "sh", "--no-verify")
	if err != nil {
		t.Fatalf("expected valid complex profile name to pass: %v", err)
	}
	if strings.TrimSpace(stdout) != "export ALIBABA_CLOUD_PROFILE='org/prod:admin@work+1'" {
		t.Fatalf("unexpected stdout: %q", stdout)
	}

	// Arg validation errors.
	_, _, err = executeTestCommand(t, newAWSCommand(&rootOptions{Timeout: time.Second}, awsRunner), "env")
	if err == nil || !strings.Contains(err.Error(), "all-cli aws list") {
		t.Fatalf("expected missing profile hint, got: %v", err)
	}
	_, _, err = executeTestCommand(t, newAWSCommand(&rootOptions{Timeout: time.Second}, awsRunner), "env", "dev", "--unset")
	if err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("expected mutually exclusive error, got: %v", err)
	}
	_, _, err = executeTestCommand(t, newAWSCommand(&rootOptions{Timeout: time.Second}, awsRunner), "env", "dev", "--shell", "csh")
	if err == nil || !strings.Contains(err.Error(), "unsupported --shell") {
		t.Fatalf("expected unsupported shell error, got: %v", err)
	}
}

func TestCloudEnvJSONOutput(t *testing.T) {
	runner := cliFakeRunner{
		results: map[string]execx.CmdResult{
			"aws configure list-profiles": {Stdout: "prod\n"},
		},
	}
	stdout, _, err := executeTestCommand(t, newAWSCommand(&rootOptions{JSON: true, Timeout: time.Second}, runner), "env", "prod", "--shell", "zsh")
	if err != nil {
		t.Fatalf("aws env --json: %v", err)
	}

	var got cloudEnvResult
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if got.ToolID != "aws" || got.Shell != "zsh" || got.EnvVar != "AWS_PROFILE" || got.Action != "set" || got.Value != "prod" || !got.Verified || got.Command != "export AWS_PROFILE='prod'" {
		t.Fatalf("unexpected JSON result: %#v", got)
	}
}

func TestAliyunEnvSyncsShadowingAliasAcrossShells(t *testing.T) {
	stubCloudEnvEnv(t, map[string]string{
		"ALIBABACLOUD_PROFILE": "old-prod",
	}, "darwin")

	tests := []struct {
		shell string
		want  string
	}{
		{
			shell: "zsh",
			want:  "export ALIBABA_CLOUD_PROFILE='staging'\nexport ALIBABACLOUD_PROFILE='staging'",
		},
		{
			shell: "fish",
			want:  "set -gx ALIBABA_CLOUD_PROFILE 'staging'\nset -gx ALIBABACLOUD_PROFILE 'staging'",
		},
		{
			shell: "powershell",
			want:  "$env:ALIBABA_CLOUD_PROFILE = 'staging'\n$env:ALIBABACLOUD_PROFILE = 'staging'",
		},
	}

	for _, tt := range tests {
		t.Run(tt.shell, func(t *testing.T) {
			stdout, stderr, err := executeTestCommand(t, newAliyunCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}), "env", "staging", "--no-verify", "--shell", tt.shell)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if stderr != "" {
				t.Fatalf("unexpected stderr: %q", stderr)
			}
			if got := strings.TrimSpace(stdout); got != tt.want {
				t.Fatalf("stdout = %q, want %q", got, tt.want)
			}
		})
	}

	// JSON exposes both EnvVars when syncing shadowing alias.
	stdout, _, err := executeTestCommand(t, newAliyunCommand(&rootOptions{JSON: true, Timeout: time.Second}, cliFakeRunner{}), "env", "staging", "--no-verify", "--shell", "zsh")
	if err != nil {
		t.Fatalf("aliyun env --json: %v", err)
	}
	var got cloudEnvResult
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if len(got.EnvVars) != 2 || got.EnvVars[0] != "ALIBABA_CLOUD_PROFILE" || got.EnvVars[1] != "ALIBABACLOUD_PROFILE" {
		t.Fatalf("unexpected EnvVars: %#v", got.EnvVars)
	}

	// If ALIBABACLOUD_PROFILE already matches target profile, do not duplicate export.
	stubCloudEnvEnv(t, map[string]string{
		"ALIBABACLOUD_PROFILE": "staging",
	}, "darwin")
	stdout, _, err = executeTestCommand(t, newAliyunCommand(&rootOptions{Timeout: time.Second}, cliFakeRunner{}), "env", "staging", "--no-verify", "--shell", "zsh")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.TrimSpace(stdout); got != "export ALIBABA_CLOUD_PROFILE='staging'" {
		t.Fatalf("stdout = %q, want single export when alias already matches", got)
	}
}

func TestDescribeAutoDiscoversCloudEnvCommands(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		toolID string
		want   string
	}{
		{toolID: "aws", want: "all-cli aws env [profile]"},
		{toolID: "aliyun", want: "all-cli aliyun env [profile]"},
	} {
		t.Run(tc.toolID, func(t *testing.T) {
			t.Parallel()
			stdout, stderr, err := executeTestCommand(t, NewRootCommand(), "describe", tc.toolID)
			if err != nil {
				t.Fatalf("describe %s: %v", tc.toolID, err)
			}
			if stderr != "" {
				t.Fatalf("unexpected stderr: %q", stderr)
			}
			if !strings.Contains(stdout, tc.want) {
				t.Fatalf("describe %s missing %q:\n%s", tc.toolID, tc.want, stdout)
			}
		})
	}
}
