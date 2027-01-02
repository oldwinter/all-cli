// Package model defines shared types for tool status reporting.
package model

import (
	"strings"
	"time"
)

// SchemaVersionV01 is the current JSON schema version for status output.
const SchemaVersionV01 = "v0.1"

// OfflineSkippedWarning is attached when --offline skips network verification.
const OfflineSkippedWarning = "offline mode: skipped network verification"

// DiagnosticSchemaVersionV01 is the current JSON schema version for diagnostic output.
const DiagnosticSchemaVersionV01 = "diagnostic-v0.1"

// FixPlanSchemaVersionV01 is the current JSON schema version for fix dry-run output.
const FixPlanSchemaVersionV01 = "fix-plan-v0.1"

// DoctorFixSchemaVersionV01 is the current JSON schema version for doctor --fix output.
const DoctorFixSchemaVersionV01 = "doctor-fix-v0.1"

// SnapshotDiffSchemaVersionV01 is the current JSON schema version for snapshot diff output.
const SnapshotDiffSchemaVersionV01 = "snapshot-diff-v0.1"

// ConfiguredState represents the configuration status of a CLI tool.
type ConfiguredState string

const (
	ConfiguredYes     ConfiguredState = "yes"
	ConfiguredNo      ConfiguredState = "no"
	ConfiguredNA      ConfiguredState = "n/a"
	ConfiguredUnknown ConfiguredState = "unknown"
)

// CredentialStorageKind describes how a CLI tool stores authentication credentials.
type CredentialStorageKind string

const (
	CredentialStorageKeychain CredentialStorageKind = "keychain"
	CredentialStorageFile     CredentialStorageKind = "file"
	CredentialStorageEnv      CredentialStorageKind = "env"
	CredentialStorageUnknown  CredentialStorageKind = "unknown"
)

// Capability describes what context-like features a tool supports.
type Capability struct {
	HasContexts bool `json:"has_contexts"`
	CanSwitch   bool `json:"can_switch"`
}

// ToolMetadata provides human- and agent-readable context about a tool.
type ToolMetadata struct {
	Purpose                  string            `json:"purpose,omitempty"`
	ConfiguredWhen           string            `json:"configured_when,omitempty"`
	CurrentFieldDescriptions map[string]string `json:"current_field_descriptions,omitempty"`
	AgentActions             []string          `json:"agent_actions,omitempty"`
	Notes                    []string          `json:"notes,omitempty"`
}

// DiagnosticSeverity describes how urgently a diagnostic item should be handled.
type DiagnosticSeverity string

const (
	DiagnosticInfo    DiagnosticSeverity = "info"
	DiagnosticWarning DiagnosticSeverity = "warning"
	DiagnosticError   DiagnosticSeverity = "error"
)

// SuggestedAction is a stable, agent-readable next step for a diagnostic item.
type SuggestedAction struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	Command     []string `json:"command,omitempty"`
	Mutates     bool     `json:"mutates"`
}

// DiagnosticItem describes one issue or observation derived from status output.
type DiagnosticItem struct {
	ID               string             `json:"id"`
	Severity         DiagnosticSeverity `json:"severity"`
	Problem          string             `json:"problem"`
	Evidence         []string           `json:"evidence,omitempty"`
	SuggestedActions []SuggestedAction  `json:"suggested_actions,omitempty"`
	SafeToAutofix    bool               `json:"safe_to_autofix"`
	RelatedTool      string             `json:"related_tool,omitempty"`
}

// DiagnosticSummary stores aggregate diagnostic counts.
type DiagnosticSummary struct {
	Total   int `json:"total"`
	Info    int `json:"info"`
	Warning int `json:"warning"`
	Error   int `json:"error"`
}

// DiagnosticReport is the top-level structure for diagnose/doctor output.
type DiagnosticReport struct {
	SchemaVersion       string            `json:"schema_version"`
	GeneratedAt         time.Time         `json:"generated_at"`
	SourceSchemaVersion string            `json:"source_schema_version"`
	Profile             string            `json:"profile,omitempty"`
	Summary             DiagnosticSummary `json:"summary"`
	Tools               []ToolSummary     `json:"tools,omitempty"`
	Diagnostics         []DiagnosticItem  `json:"diagnostics"`
}

// FixPlanSummary stores aggregate fix plan counts.
type FixPlanSummary struct {
	Total     int `json:"total"`
	Supported int `json:"supported"`
	Blocked   int `json:"blocked"`
}

// FixPlanItem describes how a diagnostic would be handled by fix --dry-run.
type FixPlanItem struct {
	DiagnosticID string          `json:"diagnostic_id"`
	RelatedTool  string          `json:"related_tool,omitempty"`
	Action       SuggestedAction `json:"action"`
	Supported    bool            `json:"supported"`
	WillRun      bool            `json:"will_run"`
	Mutates      bool            `json:"mutates"`
	Reason       string          `json:"reason,omitempty"`
}

// FixPlan is the top-level structure for fix --dry-run output.
type FixPlan struct {
	SchemaVersion string         `json:"schema_version"`
	GeneratedAt   time.Time      `json:"generated_at"`
	DryRun        bool           `json:"dry_run"`
	Summary       FixPlanSummary `json:"summary"`
	Items         []FixPlanItem  `json:"items"`
}

// DoctorFixStatus is the outcome of one doctor --fix install item.
type DoctorFixStatus string

const (
	DoctorFixDryRun    DoctorFixStatus = "dry_run"
	DoctorFixInstalled DoctorFixStatus = "installed"
	DoctorFixSkipped   DoctorFixStatus = "skipped"
	DoctorFixFailed    DoctorFixStatus = "failed"
)

// DoctorFixItem describes the install attempt for one missing tool.
type DoctorFixItem struct {
	ToolID    string          `json:"tool_id"`
	Installer string          `json:"installer,omitempty"`
	Command   []string        `json:"command,omitempty"`
	Supported bool            `json:"supported"`
	Status    DoctorFixStatus `json:"status"`
	Reason    string          `json:"reason,omitempty"`
	ExitCode  int             `json:"exit_code,omitempty"`
}

// DoctorFixSummary stores aggregate doctor --fix counts.
type DoctorFixSummary struct {
	Total     int `json:"total"`
	Supported int `json:"supported"`
	Installed int `json:"installed"`
	DryRun    int `json:"dry_run"`
	Skipped   int `json:"skipped"`
	Failed    int `json:"failed"`
}

// DoctorFixRun lists the install commands doctor --fix previewed or ran.
type DoctorFixRun struct {
	DryRun    bool             `json:"dry_run"`
	Installer string           `json:"installer"`
	Summary   DoctorFixSummary `json:"summary"`
	Items     []DoctorFixItem  `json:"items"`
}

// DoctorFixReport is the top-level structure for doctor --fix --json output.
type DoctorFixReport struct {
	SchemaVersion string           `json:"schema_version"`
	Report        DiagnosticReport `json:"report"`
	Fixes         DoctorFixRun     `json:"fixes"`
}

// SnapshotChangeType describes how a tool differs between two snapshots.
type SnapshotChangeType string

const (
	SnapshotChangeAdded   SnapshotChangeType = "added"
	SnapshotChangeRemoved SnapshotChangeType = "removed"
	SnapshotChangeChanged SnapshotChangeType = "changed"
)

// SnapshotDiffSummary stores aggregate snapshot diff counts.
type SnapshotDiffSummary struct {
	Added   int `json:"added"`
	Removed int `json:"removed"`
	Changed int `json:"changed"`
}

// SnapshotToolChange describes one changed tool between two status snapshots.
type SnapshotToolChange struct {
	ToolID     string             `json:"tool_id"`
	ChangeType SnapshotChangeType `json:"change_type"`
	Fields     []string           `json:"fields,omitempty"`
	Before     *ToolSummary       `json:"before,omitempty"`
	After      *ToolSummary       `json:"after,omitempty"`
}

// SnapshotDiffReport is the top-level structure for snapshot diff output.
type SnapshotDiffReport struct {
	SchemaVersion string               `json:"schema_version"`
	GeneratedAt   time.Time            `json:"generated_at"`
	Summary       SnapshotDiffSummary  `json:"summary"`
	Changes       []SnapshotToolChange `json:"changes"`
}

type StatusLegend struct {
	Installed         string            `json:"installed,omitempty"`
	ConfiguredState   map[string]string `json:"configured_state,omitempty"`
	CredentialStorage map[string]string `json:"credential_storage,omitempty"`
	Capabilities      map[string]string `json:"capabilities,omitempty"`
	Current           string            `json:"current,omitempty"`
	Warnings          string            `json:"warnings,omitempty"`
	Errors            string            `json:"errors,omitempty"`
	MetadataFields    map[string]string `json:"metadata_fields,omitempty"`
}

// ToolSummary is the per-tool evaluation result included in a StatusReport.
type ToolSummary struct {
	ID                string                `json:"id"`
	DisplayName       string                `json:"display_name"`
	Category          string                `json:"category"`
	Installed         bool                  `json:"installed"`
	InstallPath       string                `json:"install_path,omitempty"`
	ConfiguredState   ConfiguredState       `json:"configured_state"`
	Configured        bool                  `json:"configured"`
	CredentialStorage CredentialStorageKind `json:"credential_storage,omitempty"`
	Capabilities      Capability            `json:"capabilities"`
	Current           map[string]string     `json:"current,omitempty"`
	Metadata          ToolMetadata          `json:"metadata,omitempty"`
	Warnings          []string              `json:"warnings,omitempty"`
	Errors            []string              `json:"errors,omitempty"`
}

// StatusReport is the top-level structure for status output.
type StatusReport struct {
	SchemaVersion string           `json:"schema_version"`
	GeneratedAt   time.Time        `json:"generated_at"`
	Legend        StatusLegend     `json:"legend,omitempty"`
	Tools         []ToolSummary    `json:"tools"`
	Diagnostics   []DiagnosticItem `json:"diagnostics,omitempty"`
}

// UseResult is returned by context-switching commands.
type UseResult struct {
	OK      bool              `json:"ok"`
	ToolID  string            `json:"tool_id"`
	Current map[string]string `json:"current,omitempty"`
	Error   string            `json:"error,omitempty"`
}

// NeedsAttention reports whether a tool summary should surface in --quiet,
// --healthy-only, --exit-code, --sort attention, and summary counts: anything
// not installed, unconfigured, or carrying warnings/errors.
//
// In --offline mode, a locally configured tool (configured_state=yes) whose
// only warning is the informational offline-skip notice is not treated as
// needing attention.
func (t ToolSummary) NeedsAttention() bool {
	if !t.Installed {
		return true
	}
	if t.ConfiguredState == ConfiguredNo {
		return true
	}
	if len(t.Errors) > 0 {
		return true
	}
	if len(t.Warnings) == 0 {
		return false
	}
	if t.ConfiguredState == ConfiguredYes && IsOnlyOfflineSkippedWarning(t.Warnings) {
		return false
	}
	return true
}

// IsOnlyOfflineSkippedWarning reports whether warnings contains at least one
// non-blank entry and every non-blank entry equals OfflineSkippedWarning.
func IsOnlyOfflineSkippedWarning(warnings []string) bool {
	sawOffline := false
	for _, w := range warnings {
		w = strings.TrimSpace(w)
		if w == "" {
			continue
		}
		if w != OfflineSkippedWarning {
			return false
		}
		sawOffline = true
	}
	return sawOffline
}

// NewStatusReport creates a StatusReport pre-populated with the legend.
func NewStatusReport(toolCount int) StatusReport {
	return StatusReport{
		SchemaVersion: SchemaVersionV01,
		Legend: StatusLegend{
			Installed: "Whether the CLI binary was found in PATH.",
			ConfiguredState: map[string]string{
				"yes":     "all-cli found enough local state to treat the tool as configured.",
				"no":      "all-cli checked configuration for this tool and found it missing or empty.",
				"n/a":     "all-cli does not evaluate configuration for this tool.",
				"unknown": "all-cli could not determine configuration state reliably.",
			},
			CredentialStorage: map[string]string{
				"keychain": "Credentials are stored in an OS keychain or credential helper.",
				"file":     "Credentials are stored in a local configuration or credentials file.",
				"env":      "Credentials are supplied through environment variables.",
				"unknown":  "Credential storage mechanism could not be determined.",
			},
			Capabilities: map[string]string{
				"has_contexts": "The tool exposes a current context-like concept that all-cli can read.",
				"can_switch":   "The tool supports switching context-like state through all-cli commands.",
			},
			Current:  "Tool-specific key/value snapshot of the active context or runtime selection.",
			Warnings: "Non-fatal observations that may affect interpretation, but did not block status collection.",
			Errors:   "Status collection failures or command errors observed while inspecting this tool.",
			MetadataFields: map[string]string{
				"purpose":                    "Short English description of what the tool is for.",
				"configured_when":            "Tool-specific meaning of configured_state=yes.",
				"current_field_descriptions": "English explanation for each known key inside current.",
				"agent_actions":              "Stable high-level actions an agent can reasonably take with this tool.",
				"notes":                      "Short caveats that help interpret ambiguous or non-error states.",
			},
		},
		Tools: make([]ToolSummary, toolCount),
	}
}
