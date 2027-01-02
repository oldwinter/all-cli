package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestExecuteLeavesTelemetryDisabledByDefault(t *testing.T) {
	root := t.TempDir()
	logPath := filepath.Join(root, "events.jsonl")
	env := map[string]string{
		"ALL_CLI_LOG_PATH": logPath,
	}
	var stdout, stderr bytes.Buffer

	err := Execute(context.Background(), []string{"version"}, &stdout, &stderr, mapGetenv(env))

	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if stdout.Len() == 0 {
		t.Fatal("Execute(version) produced no stdout")
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("telemetry artifact exists without feature flag: %v", err)
	}
}

func TestExecuteRecordsEnabledCommandLifecycle(t *testing.T) {
	root := t.TempDir()
	logPath := filepath.Join(root, "events.jsonl")
	metricsPath := filepath.Join(root, "all-cli.prom")
	env := map[string]string{
		"ALL_CLI_FEATURES":     "telemetry-v1",
		"ALL_CLI_LOG_PATH":     logPath,
		"ALL_CLI_METRICS_PATH": metricsPath,
	}
	var stdout, stderr bytes.Buffer

	err := Execute(context.Background(), []string{"version"}, &stdout, &stderr, mapGetenv(env))

	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	event := readExecuteEvent(t, logPath)
	if event["command"] != "version" || event["result"] != "success" {
		t.Fatalf("telemetry event = %#v", event)
	}
	if _, err := os.Stat(metricsPath); err != nil {
		t.Fatalf("metrics file missing: %v", err)
	}
}

func TestExecuteRecordsInvalidInputAsUnknownCommand(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	privateInput := "token=do-not-record"
	env := map[string]string{
		"ALL_CLI_FEATURES": "telemetry-v1",
		"ALL_CLI_LOG_PATH": logPath,
	}
	var stdout, stderr bytes.Buffer

	err := Execute(context.Background(), []string{privateInput}, &stdout, &stderr, mapGetenv(env))

	if err == nil {
		t.Fatal("Execute(invalid command) error = nil")
	}
	event := readExecuteEvent(t, logPath)
	if event["command"] != "unknown" || event["result"] != "error" {
		t.Fatalf("telemetry event = %#v", event)
	}
	encoded, _ := json.Marshal(event)
	if strings.Contains(string(encoded), privateInput) {
		t.Fatalf("telemetry leaked invalid user input: %s", encoded)
	}
}

func TestExecuteRejectsUnknownFeatureFlags(t *testing.T) {
	var stdout, stderr bytes.Buffer

	err := Execute(context.Background(), []string{"version"}, &stdout, &stderr, mapGetenv(map[string]string{
		"ALL_CLI_FEATURES": "future-mode",
	}))

	if err == nil || !strings.Contains(err.Error(), "unknown ALL_CLI_FEATURES") {
		t.Fatalf("Execute() error = %v, want unknown feature error", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
	if !strings.Contains(stderr.String(), "Error: unknown ALL_CLI_FEATURES values: future-mode") {
		t.Fatalf("stderr = %q, want actionable unknown feature error", stderr.String())
	}
}

func TestExecuteOfflineMutesRemoteTelemetrySinks(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	parsedURL, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	dsn := parsedURL.Scheme + "://public@" + parsedURL.Host + "/1"

	t.Run("flag --offline suppresses Sentry and PostHog while keeping local log", func(t *testing.T) {
		hits.Store(0)
		logPath := filepath.Join(t.TempDir(), "events.jsonl")
		env := map[string]string{
			"ALL_CLI_FEATURES": "telemetry-v1",
			"ALL_CLI_LOG_PATH": logPath,
			"SENTRY_DSN":       dsn,
			"POSTHOG_API_KEY":  "phc_test",
			"POSTHOG_HOST":     srv.URL,
		}
		var stdout, stderr bytes.Buffer

		// Trigger both an error path (would otherwise fire Sentry + PostHog) and a success path.
		if err := Execute(context.Background(), []string{"--offline", "unknown-cmd"}, &stdout, &stderr, mapGetenv(env)); err == nil {
			t.Fatal("expected unknown command error")
		}
		if err := Execute(context.Background(), []string{"version", "--offline"}, &stdout, &stderr, mapGetenv(env)); err != nil {
			t.Fatalf("Execute(version --offline) error = %v", err)
		}
		if got := hits.Load(); got != 0 {
			t.Fatalf("expected 0 remote telemetry HTTP hits under --offline, got %d", got)
		}
		event := readExecuteEvent(t, logPath)
		if event["command"] != "unknown" {
			t.Fatalf("local structured log not written under --offline: %#v", event)
		}
	})

	t.Run("ALL_CLI_OFFLINE=1 suppresses Sentry and PostHog including invalid DSN init", func(t *testing.T) {
		hits.Store(0)
		env := map[string]string{
			"ALL_CLI_FEATURES": "telemetry-v1",
			"ALL_CLI_OFFLINE":  "1",
			"SENTRY_DSN":       "://not-a-valid-dsn",
			"POSTHOG_API_KEY":  "phc_test",
			"POSTHOG_HOST":     srv.URL,
		}
		var stdout, stderr bytes.Buffer

		if err := Execute(context.Background(), []string{"version"}, &stdout, &stderr, mapGetenv(env)); err != nil {
			t.Fatalf("Execute(version) error = %v", err)
		}
		if got := hits.Load(); got != 0 {
			t.Fatalf("expected 0 remote telemetry HTTP hits under ALL_CLI_OFFLINE=1, got %d", got)
		}
		if strings.Contains(stderr.String(), "warning:") {
			t.Fatalf("expected remote sink init to be skipped under ALL_CLI_OFFLINE=1, got stderr %q", stderr.String())
		}
	})

	t.Run("explicit --offline=false overrides ALL_CLI_OFFLINE=1", func(t *testing.T) {
		hits.Store(0)
		env := map[string]string{
			"ALL_CLI_FEATURES":             "telemetry-v1",
			"ALL_CLI_OFFLINE":              "1",
			"POSTHOG_API_KEY":              "phc_test",
			"POSTHOG_HOST":                 srv.URL,
			"ALL_CLI_INSTALLATION_ID_PATH": filepath.Join(t.TempDir(), "installation-id"),
		}
		var stdout, stderr bytes.Buffer

		if err := Execute(context.Background(), []string{"--offline=false", "version"}, &stdout, &stderr, mapGetenv(env)); err != nil {
			t.Fatalf("Execute(--offline=false version) error = %v", err)
		}
		if got := hits.Load(); got == 0 {
			t.Fatal("expected explicit --offline=false to re-enable remote telemetry")
		}
	})
}

func TestIsOfflineExecutionParsing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args []string
		env  string
		want bool
	}{
		{name: "default false", args: []string{"status"}, want: false},
		{name: "env enabled", args: []string{"status"}, env: "1", want: true},
		{name: "env true mixed case", args: []string{"status"}, env: " YES ", want: true},
		{name: "flag enables", args: []string{"status", "--offline"}, want: true},
		{name: "flag equals true", args: []string{"--offline=true", "status"}, want: true},
		{name: "flag equals false overrides env", args: []string{"status", "--offline=false"}, env: "1", want: false},
		{name: "double dash stops flag scan", args: []string{"diff", "--", "--offline"}, want: false},
		{name: "last explicit flag wins", args: []string{"--offline", "--offline=false", "status"}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := isOfflineExecution(tt.args, mapGetenv(map[string]string{"ALL_CLI_OFFLINE": tt.env}))
			if got != tt.want {
				t.Fatalf("isOfflineExecution(%v, %q) = %v, want %v", tt.args, tt.env, got, tt.want)
			}
		})
	}
}

func mapGetenv(values map[string]string) func(string) string {
	return func(key string) string {
		return values[key]
	}
}

func readExecuteEvent(t *testing.T, path string) map[string]any {
	t.Helper()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", path, err)
	}
	line := strings.SplitN(string(content), "\n", 2)[0]
	var event map[string]any
	if err := json.Unmarshal([]byte(line), &event); err != nil {
		t.Fatalf("Unmarshal(event) error = %v\n%s", err, line)
	}
	return event
}
