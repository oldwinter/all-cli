package model

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
)

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found from cwd")
		}
		dir = parent
	}
}

func TestStatusReportSchemaFileIsValidJSON(t *testing.T) {
	t.Parallel()

	path := filepath.Join(moduleRoot(t), "schemas", "status-report-v0.1.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("schema file: %v", err)
	}
}

func TestStatusReportJSONKeyContract(t *testing.T) {
	t.Parallel()

	report := NewStatusReport(1)
	report.GeneratedAt = time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	report.Tools[0] = ToolSummary{
		ID:              "example",
		DisplayName:     "Example",
		Category:        "test",
		Installed:       true,
		ConfiguredState: ConfiguredNA,
		Configured:      true,
		Capabilities:    Capability{},
	}

	data, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, key := range []string{"schema_version", "generated_at", "legend", "tools"} {
		if _, ok := top[key]; !ok {
			t.Errorf("missing top-level key %q in marshaled status JSON", key)
		}
	}

	var tools []json.RawMessage
	if err := json.Unmarshal(top["tools"], &tools); err != nil {
		t.Fatalf("tools array: %v", err)
	}
	if len(tools) != 1 {
		t.Fatalf("tools len = %d, want 1", len(tools))
	}

	var row map[string]json.RawMessage
	if err := json.Unmarshal(tools[0], &row); err != nil {
		t.Fatalf("tool row: %v", err)
	}
	for _, key := range []string{
		"id", "display_name", "category", "installed",
		"configured_state", "configured", "capabilities",
	} {
		if _, ok := row[key]; !ok {
			t.Errorf("missing tool key %q", key)
		}
	}
}

const statusReportSchemaURL = "https://github.com/oldwinter/all-cli/schemas/status-report-v0.1.json"

func TestStatusReportMarshalsAgainstStatusSchema(t *testing.T) {
	t.Parallel()

	path := filepath.Join(moduleRoot(t), "schemas", "status-report-v0.1.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	var schemaDoc any
	if err := json.Unmarshal(raw, &schemaDoc); err != nil {
		t.Fatalf("parse schema: %v", err)
	}

	c := jsonschema.NewCompiler()
	if err := c.AddResource(statusReportSchemaURL, schemaDoc); err != nil {
		t.Fatalf("add schema resource: %v", err)
	}
	sch, err := c.Compile(statusReportSchemaURL)
	if err != nil {
		t.Fatalf("compile schema: %v", err)
	}

	report := NewStatusReport(1)
	report.GeneratedAt = time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	report.Tools[0] = ToolSummary{
		ID:                "example",
		DisplayName:       "Example",
		Category:          "test",
		Installed:         true,
		InstallPath:       "/usr/bin/example",
		ConfiguredState:   ConfiguredYes,
		Configured:        true,
		CredentialStorage: CredentialStorageKeychain,
		Capabilities: Capability{
			HasContexts: true,
			CanSwitch:   false,
		},
		Current: map[string]string{"context": "dev"},
		Metadata: ToolMetadata{
			Purpose:        "Exercise every metadata field for schema validation.",
			ConfiguredWhen: "A synthetic positive case for contract testing.",
			CurrentFieldDescriptions: map[string]string{
				"context": "Synthetic current field for schema validation.",
			},
			AgentActions: []string{"inspect_status"},
			Notes:        []string{"Synthetic note for schema validation."},
		},
		Warnings: []string{"synthetic warning"},
		Errors:   []string{"synthetic error"},
	}

	payload, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	var instance any
	if err := json.Unmarshal(payload, &instance); err != nil {
		t.Fatalf("unmarshal instance: %v", err)
	}

	if err := sch.Validate(instance); err != nil {
		t.Fatalf("instance does not validate against %s: %v", statusReportSchemaURL, err)
	}
}

const diagnosticReportSchemaURL = "https://github.com/oldwinter/all-cli/schemas/diagnostic-report-v0.1.json"

func TestDiagnosticReportMarshalsAgainstDiagnosticSchema(t *testing.T) {
	t.Parallel()

	path := filepath.Join(moduleRoot(t), "schemas", "diagnostic-report-v0.1.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	var schemaDoc any
	if err := json.Unmarshal(raw, &schemaDoc); err != nil {
		t.Fatalf("parse schema: %v", err)
	}

	c := jsonschema.NewCompiler()
	if err := c.AddResource(diagnosticReportSchemaURL, schemaDoc); err != nil {
		t.Fatalf("add schema resource: %v", err)
	}
	statusRaw, err := os.ReadFile(filepath.Join(moduleRoot(t), "schemas", "status-report-v0.1.json"))
	if err != nil {
		t.Fatalf("read status schema: %v", err)
	}
	var statusSchemaDoc any
	if err := json.Unmarshal(statusRaw, &statusSchemaDoc); err != nil {
		t.Fatalf("parse status schema: %v", err)
	}
	if err := c.AddResource(statusReportSchemaURL, statusSchemaDoc); err != nil {
		t.Fatalf("add status schema resource: %v", err)
	}
	sch, err := c.Compile(diagnosticReportSchemaURL)
	if err != nil {
		t.Fatalf("compile schema: %v", err)
	}

	report := DiagnosticReport{
		SchemaVersion:       DiagnosticSchemaVersionV01,
		GeneratedAt:         time.Date(2026, 5, 2, 12, 0, 0, 0, time.UTC),
		SourceSchemaVersion: SchemaVersionV01,
		Profile:             "agent",
		Summary: DiagnosticSummary{
			Total:   1,
			Warning: 1,
		},
		Tools: []ToolSummary{{
			ID:                "kubectl",
			DisplayName:       "kubectl",
			Category:          "k8s",
			Installed:         true,
			ConfiguredState:   ConfiguredNo,
			CredentialStorage: CredentialStorageFile,
			Capabilities:      Capability{HasContexts: true, CanSwitch: true},
		}},
		Diagnostics: []DiagnosticItem{{
			ID:            "kubectl.configured_state",
			Severity:      DiagnosticWarning,
			Problem:       "kubectl is installed but not configured.",
			Evidence:      []string{"configured_state=no"},
			RelatedTool:   "kubectl",
			SafeToAutofix: false,
			SuggestedActions: []SuggestedAction{{
				ID:          "configure_tool",
				Title:       "Configure kubectl",
				Description: "Authenticate or create local configuration before using kubectl.",
				Kind:        "configure",
				Command:     []string{"kubectl", "config", "get-contexts"},
				Mutates:     false,
			}},
		}},
	}

	payload, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	var instance any
	if err := json.Unmarshal(payload, &instance); err != nil {
		t.Fatalf("unmarshal instance: %v", err)
	}

	if err := sch.Validate(instance); err != nil {
		t.Fatalf("instance does not validate against %s: %v", diagnosticReportSchemaURL, err)
	}
}

func TestStatusSchemaValidatesCredentialStorageEnumAndOmitEmpty(t *testing.T) {
	t.Parallel()

	path := filepath.Join(moduleRoot(t), "schemas", "status-report-v0.1.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	var schemaDoc any
	if err := json.Unmarshal(raw, &schemaDoc); err != nil {
		t.Fatalf("parse schema: %v", err)
	}

	c := jsonschema.NewCompiler()
	if err := c.AddResource(statusReportSchemaURL, schemaDoc); err != nil {
		t.Fatalf("add schema resource: %v", err)
	}
	sch, err := c.Compile(statusReportSchemaURL)
	if err != nil {
		t.Fatalf("compile schema: %v", err)
	}

	for _, kind := range []CredentialStorageKind{
		"",
		CredentialStorageKeychain,
		CredentialStorageFile,
		CredentialStorageEnv,
		CredentialStorageUnknown,
	} {
		report := NewStatusReport(1)
		report.GeneratedAt = time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
		report.Tools[0] = ToolSummary{
			ID:                "example",
			DisplayName:       "Example",
			Category:          "test",
			Installed:         true,
			ConfiguredState:   ConfiguredYes,
			Configured:        true,
			CredentialStorage: kind,
		}
		payload, err := json.Marshal(report)
		if err != nil {
			t.Fatalf("marshal (%q): %v", kind, err)
		}
		if kind == "" {
			var decoded struct {
				Tools []map[string]any `json:"tools"`
			}
			if err := json.Unmarshal(payload, &decoded); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if _, exists := decoded.Tools[0]["credential_storage"]; exists {
				t.Fatalf("expected empty credential_storage to be omitted from JSON")
			}
		}
		var instance any
		if err := json.Unmarshal(payload, &instance); err != nil {
			t.Fatalf("unmarshal instance (%q): %v", kind, err)
		}
		if err := sch.Validate(instance); err != nil {
			t.Fatalf("valid credential_storage %q failed validation: %v", kind, err)
		}
	}

	bad := NewStatusReport(1)
	bad.GeneratedAt = time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	bad.Tools[0] = ToolSummary{
		ID:                "example",
		DisplayName:       "Example",
		Category:          "test",
		Installed:         true,
		ConfiguredState:   ConfiguredYes,
		Configured:        true,
		CredentialStorage: CredentialStorageKind("plaintext"),
	}
	payload, err := json.Marshal(bad)
	if err != nil {
		t.Fatalf("marshal bad: %v", err)
	}
	var badInstance any
	if err := json.Unmarshal(payload, &badInstance); err != nil {
		t.Fatalf("unmarshal bad: %v", err)
	}
	if err := sch.Validate(badInstance); err == nil {
		t.Fatalf("expected invalid credential_storage enum to fail schema validation")
	}
}
