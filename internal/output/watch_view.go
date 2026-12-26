package output

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/oldwinter/all-cli/internal/model"
)

type ContextWatchOptions struct {
	At          time.Time
	Interval    time.Duration
	Clear       bool
	Changed     []string
	ShowChanged bool
}

func PrintContextWatchFrame(w io.Writer, report model.StatusReport, opts ContextWatchOptions) error {
	var buf bytes.Buffer
	if opts.Clear {
		buf.WriteString("\033[2J\033[H")
	}
	fmt.Fprintf(&buf, "all-cli watch  refresh=%s  at=%s\n\n", opts.Interval, opts.At.Format("15:04:05"))
	PrintCurrentTable(&buf, report)
	buf.WriteByte('\n')
	PrintCurrentSummary(&buf, report)
	if opts.ShowChanged {
		fmt.Fprintf(&buf, "Changed: %s\n", formatWatchChanges(opts.Changed))
	}
	_, err := io.WriteString(w, buf.String())
	return err
}

func formatWatchChanges(changes []string) string {
	if len(changes) == 0 {
		return "none"
	}
	return strings.Join(changes, ", ")
}
