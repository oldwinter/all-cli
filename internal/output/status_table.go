package output

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/oldwinter/all-cli/internal/model"
)

const (
	StatusTableGroupByNone     = "none"
	StatusTableGroupByCategory = "category"

	StatusTableSortTool         = "tool"
	StatusTableSortToolDesc     = "tool-desc"
	StatusTableSortCategory     = "category"
	StatusTableSortCategoryDesc = "category-desc"
)

type StatusTableOptions struct {
	GroupBy string
	SortBy  string
}

func PrintStatusTable(w io.Writer, report model.StatusReport) {
	PrintStatusTableWithOptions(w, report, StatusTableOptions{
		GroupBy: StatusTableGroupByNone,
		SortBy:  StatusTableSortTool,
	})
}

func PrintStatusTableWithOptions(w io.Writer, report model.StatusReport, opts StatusTableOptions) {
	groupBy := strings.ToLower(strings.TrimSpace(opts.GroupBy))
	switch groupBy {
	case StatusTableGroupByCategory:
		printStatusTableGroupedByCategory(w, report, opts)
	default:
		printStatusTableFlat(w, report)
	}
	// Blank line stays with the table. summary-only calls printStatusSummary directly.
	fmt.Fprintln(w)
	printStatusSummary(w, report)
	printStatusDiagnostics(w, report)
}

// PrintStatusSummary prints only the one-line count of the given report, for
// compact views such as `status --summary-only`.
func PrintStatusSummary(w io.Writer, report model.StatusReport) {
	printStatusSummary(w, report)
}

// printStatusSummary prints a one-line count of the displayed tools so a
// glance at the table answers "how many need me?" without counting rows.
func printStatusSummary(w io.Writer, report model.StatusReport) {
	installed := 0
	attention := 0
	for _, tool := range report.Tools {
		if tool.Installed {
			installed++
		}
		if statusNeedsAttention(tool) {
			attention++
		}
	}
	label := "tools"
	if len(report.Tools) == 1 {
		label = "tool"
	}
	fmt.Fprintf(w, "Summary: %d %s, %d installed, %d need attention\n",
		len(report.Tools), label, installed, attention)
}

// statusNeedsAttention mirrors the --quiet filter: anything not installed,
// unconfigured, or carrying warnings/errors (excluding the informational
// offline-skip warning on locally configured tools).
func statusNeedsAttention(tool model.ToolSummary) bool {
	if !tool.Installed {
		return true
	}
	if tool.ConfiguredState == model.ConfiguredNo {
		return true
	}
	if len(tool.Errors) > 0 {
		return true
	}
	if len(tool.Warnings) == 0 {
		return false
	}
	if tool.ConfiguredState == model.ConfiguredYes && model.IsOnlyOfflineSkippedWarning(tool.Warnings) {
		return false
	}
	return true
}

func printStatusTableFlat(w io.Writer, report model.StatusReport) {
	tw := NewTabWriter(w)
	fmt.Fprintln(tw, "TOOL\tCATEGORY\tINSTALLED\tCONFIGURED\tCURRENT")

	for _, tool := range report.Tools {
		current := formatCurrentSummary(tool)
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
			tool.ID,
			tool.Category,
			boolToYesNo(tool.Installed),
			string(tool.ConfiguredState),
			current,
		)
	}

	_ = tw.Flush()
}

func printStatusTableGroupedByCategory(w io.Writer, report model.StatusReport, opts StatusTableOptions) {
	groups := map[string][]model.ToolSummary{}
	seen := map[string]bool{}
	categories := make([]string, 0, len(report.Tools))

	for _, tool := range report.Tools {
		category := strings.TrimSpace(tool.Category)
		if category == "" {
			category = "uncategorized"
		}
		if !seen[category] {
			categories = append(categories, category)
			seen[category] = true
		}
		groups[category] = append(groups[category], tool)
	}

	sort.Strings(categories)
	if strings.EqualFold(strings.TrimSpace(opts.SortBy), StatusTableSortCategoryDesc) {
		for i, j := 0, len(categories)-1; i < j; i, j = i+1, j-1 {
			categories[i], categories[j] = categories[j], categories[i]
		}
	}

	tw := NewTabWriter(w)
	fmt.Fprintln(tw, "CATEGORY\tTOOL\tINSTALLED\tCONFIGURED\tCURRENT")

	for _, category := range categories {
		toolsInCategory := groups[category]
		for i, tool := range toolsInCategory {
			categoryLabel := ""
			if i == 0 {
				categoryLabel = category
			}
			current := formatCurrentSummary(tool)
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
				categoryLabel,
				tool.ID,
				boolToYesNo(tool.Installed),
				string(tool.ConfiguredState),
				current,
			)
		}
	}

	_ = tw.Flush()
}

func formatCurrentSummary(tool model.ToolSummary) string {
	if len(tool.Current) == 0 {
		return ""
	}

	keys := make([]string, 0, len(tool.Current))
	for k := range tool.Current {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := strings.TrimSpace(tool.Current[k])
		if v == "" {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s=%s", k, v))
	}
	return strings.Join(parts, " ")
}

func boolToYesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func printStatusDiagnostics(w io.Writer, report model.StatusReport) {
	warnings := collectToolMessages(report.Tools, func(tool model.ToolSummary) []string {
		return tool.Warnings
	})
	errors := collectToolMessages(report.Tools, func(tool model.ToolSummary) []string {
		return tool.Errors
	})

	if len(warnings) == 0 && len(errors) == 0 {
		return
	}

	fmt.Fprintln(w)
	if len(warnings) > 0 {
		fmt.Fprintln(w, "Warnings:")
		for _, line := range warnings {
			fmt.Fprintf(w, "- %s\n", line)
		}
	}
	if len(errors) > 0 {
		if len(warnings) > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintln(w, "Errors:")
		for _, line := range errors {
			fmt.Fprintf(w, "- %s\n", line)
		}
	}
}

func collectToolMessages(tools []model.ToolSummary, pick func(model.ToolSummary) []string) []string {
	var out []string
	for _, tool := range tools {
		for _, msg := range pick(tool) {
			msg = strings.TrimSpace(msg)
			if msg == "" {
				continue
			}
			out = append(out, fmt.Sprintf("%s: %s", tool.ID, msg))
		}
	}
	return out
}
