package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNewStatusReportIncludesLegend(t *testing.T) {
	t.Parallel()

	report := NewStatusReport(2)

	if report.SchemaVersion != SchemaVersionV01 {
		t.Fatalf("schema version = %q, want %q", report.SchemaVersion, SchemaVersionV01)
	}
	if len(report.Tools) != 2 {
		t.Fatalf("tool count = %d, want 2", len(report.Tools))
	}
	if report.Legend.ConfiguredState["yes"] == "" {
		t.Fatalf("expected configured_state.yes legend entry")
	}
	if report.Legend.MetadataFields["purpose"] == "" {
		t.Fatalf("expected metadata_fields.purpose legend entry")
	}
}

func TestToolSummaryMetadataMarshalsToJSON(t *testing.T) {
	t.Parallel()

	summary := ToolSummary{
		ID: "kubectl",
		Metadata: ToolMetadata{
			Purpose: "Kubernetes CLI.",
		},
	}

	data, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("marshal summary: %v", err)
	}

	text := string(data)
	if !strings.Contains(text, `"metadata"`) {
		t.Fatalf("expected metadata in json, got %s", text)
	}
	if !strings.Contains(text, `"purpose":"Kubernetes CLI."`) {
		t.Fatalf("expected purpose in json, got %s", text)
	}
}

func TestToolSummaryNeedsAttention(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		tool ToolSummary
		want bool
	}{
		{name: "not installed", tool: ToolSummary{Installed: false, ConfiguredState: ConfiguredUnknown}, want: true},
		{name: "unconfigured", tool: ToolSummary{Installed: true, ConfiguredState: ConfiguredNo}, want: true},
		{name: "with error", tool: ToolSummary{Installed: true, ConfiguredState: ConfiguredYes, Errors: []string{"boom"}}, want: true},
		{name: "healthy", tool: ToolSummary{Installed: true, ConfiguredState: ConfiguredYes}, want: false},
		{name: "offline skip only on configured tool", tool: ToolSummary{Installed: true, ConfiguredState: ConfiguredYes, Warnings: []string{OfflineSkippedWarning}}, want: false},
		{name: "offline skip on unknown tool", tool: ToolSummary{Installed: true, ConfiguredState: ConfiguredUnknown, Warnings: []string{OfflineSkippedWarning}}, want: true},
		{name: "other warning", tool: ToolSummary{Installed: true, ConfiguredState: ConfiguredYes, Warnings: []string{"multi host"}}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.tool.NeedsAttention(); got != tt.want {
				t.Fatalf("NeedsAttention() = %v, want %v", got, tt.want)
			}
		})
	}
}
