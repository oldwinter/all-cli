package output

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/oldwinter/all-cli/internal/model"
)

// PrintStatusMarkdown writes a paste-ready status report for issues and pull requests.
func PrintStatusMarkdown(w io.Writer, report model.StatusReport) {
	fmt.Fprintln(w, "# all-cli status report")
	if !report.GeneratedAt.IsZero() {
		fmt.Fprintf(w, "\nGenerated: `%s`\n", report.GeneratedAt.UTC().Format(time.RFC3339))
	}

	if len(report.Tools) == 0 {
		fmt.Fprintln(w, "\nNo tools in this report.")
		fmt.Fprintln(w, "\n- List tracked tools: `all-cli catalog`\n- See install status: `all-cli status`")
		return
	}

	fmt.Fprintln(w, "\n| Tool | Category | Installed | Configured | Current |")
	fmt.Fprintln(w, "| --- | --- | --- | --- | --- |")
	for _, tool := range report.Tools {
		fmt.Fprintf(w, "| %s | %s | %s | %s | %s |\n",
			markdownTableCell(tool.ID),
			markdownTableCell(tool.Category),
			boolToYesNo(tool.Installed),
			markdownTableCell(string(tool.ConfiguredState)),
			markdownTableCell(formatCurrentSummary(tool)),
		)
	}

	printMarkdownMessages(w, "Warnings", report.Tools, func(tool model.ToolSummary) []string {
		return tool.Warnings
	})
	printMarkdownMessages(w, "Errors", report.Tools, func(tool model.ToolSummary) []string {
		return tool.Errors
	})
}

func printMarkdownMessages(
	w io.Writer,
	heading string,
	tools []model.ToolSummary,
	pick func(model.ToolSummary) []string,
) {
	lines := make([]string, 0)
	for _, tool := range tools {
		for _, message := range pick(tool) {
			message = strings.TrimSpace(message)
			if message == "" {
				continue
			}
			lines = append(lines, fmt.Sprintf("- `%s`: %s", tool.ID, markdownLine(message)))
		}
	}
	if len(lines) == 0 {
		return
	}

	fmt.Fprintf(w, "\n## %s\n\n", heading)
	for _, line := range lines {
		fmt.Fprintln(w, line)
	}
}

var (
	markdownCellReplacer = strings.NewReplacer(
		`\`, `\\`,
		"|", `\|`,
		"\r\n", "<br>",
		"\n", "<br>",
		"\r", "<br>",
	)
	markdownLineReplacer = strings.NewReplacer(
		"\r\n", "<br>",
		"\n", "<br>",
		"\r", "<br>",
	)
)

func markdownTableCell(value string) string {
	value = strings.TrimSpace(value)
	if !strings.ContainsAny(value, "\\|\r\n") {
		return value
	}
	return markdownCellReplacer.Replace(value)
}

func markdownLine(value string) string {
	if !strings.ContainsAny(value, "\r\n") {
		return value
	}
	return markdownLineReplacer.Replace(value)
}
