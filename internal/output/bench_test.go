package output

import (
	"bytes"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/oldwinter/all-cli/internal/model"
)

func benchStatusReport(n int, cjk bool) model.StatusReport {
	cats := []string{"ai", "cicd", "cloud", "code", "containers", "env", "k8s", "navigation", "shell", "tui"}
	report := model.NewStatusReport(n)
	report.GeneratedAt = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	for i := range n {
		cur := map[string]string{
			"context": fmt.Sprintf("prod-cluster-%02d", i),
		}
		if i%3 == 0 {
			cur["namespace"] = fmt.Sprintf("payments-%02d", i)
		}
		if cjk {
			cur["context"] = fmt.Sprintf("生产集群-%02d", i)
			cur["profile"] = fmt.Sprintf("开发环境-%02d", i)
		}
		report.Tools[i] = model.ToolSummary{
			ID:              fmt.Sprintf("tool-%02d", i),
			DisplayName:     fmt.Sprintf("Tool %02d", i),
			Category:        cats[i%len(cats)],
			Installed:       i%4 != 0,
			Configured:      i%3 != 0,
			ConfiguredState: model.ConfiguredYes,
			Current:         cur,
		}
	}
	return report
}

func BenchmarkPrintStatusTableASCII(b *testing.B) {
	report := benchStatusReport(49, false)
	var buf bytes.Buffer
	opts := StatusTableOptions{GroupBy: StatusTableGroupByCategory, SortBy: StatusTableSortTool}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		buf.Reset()
		PrintStatusTableWithOptions(&buf, report, opts)
	}
}

func BenchmarkPrintStatusTableCJK(b *testing.B) {
	report := benchStatusReport(49, true)
	var buf bytes.Buffer
	opts := StatusTableOptions{GroupBy: StatusTableGroupByCategory, SortBy: StatusTableSortTool}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		buf.Reset()
		PrintStatusTableWithOptions(&buf, report, opts)
	}
}

func BenchmarkPrintStatusMarkdown(b *testing.B) {
	report := benchStatusReport(49, false)
	var buf bytes.Buffer
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		buf.Reset()
		PrintStatusMarkdown(&buf, report)
	}
}

func BenchmarkPrintContextWatchFrame(b *testing.B) {
	report := benchStatusReport(20, false)
	opts := ContextWatchOptions{
		At:          time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC),
		Interval:    2 * time.Second,
		Clear:       true,
		Changed:     []string{"tool-01", "tool-05"},
		ShowChanged: true,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := PrintContextWatchFrame(io.Discard, report, opts); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPrintStatusJSON(b *testing.B) {
	report := benchStatusReport(49, false)
	var buf bytes.Buffer
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		buf.Reset()
		if err := PrintJSON(&buf, report); err != nil {
			b.Fatal(err)
		}
	}
}
