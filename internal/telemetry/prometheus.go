package telemetry

import (
	"bufio"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type metricKey struct {
	Command string
	Result  string
}

type metricValue struct {
	Count       uint64
	DurationSum float64
}

var prometheusMu sync.Mutex

func recordPrometheus(path, command, result string, duration time.Duration) error {
	prometheusMu.Lock()
	defer prometheusMu.Unlock()

	metrics, err := readPrometheus(path)
	if err != nil {
		return err
	}
	key := metricKey{Command: command, Result: result}
	value := metrics[key]
	value.Count++
	value.DurationSum += duration.Seconds()
	metrics[key] = value
	return writePrometheus(path, metrics)
}

func readPrometheus(path string) (map[metricKey]metricValue, error) {
	metrics := make(map[metricKey]metricValue)
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return metrics, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "all_cli_command_total{") &&
			!strings.HasPrefix(line, "all_cli_command_duration_seconds_sum{") {
			continue
		}
		name, key, valueText, ok := parseMetricLine(line)
		if !ok {
			continue
		}
		current := metrics[key]
		switch name {
		case "all_cli_command_total":
			value, err := strconv.ParseUint(valueText, 10, 64)
			if err != nil {
				continue
			}
			current.Count = value
		case "all_cli_command_duration_seconds_sum":
			value, err := strconv.ParseFloat(valueText, 64)
			if err != nil || value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
				continue
			}
			current.DurationSum = value
		default:
			continue
		}
		metrics[key] = current
	}
	return metrics, scanner.Err()
}

func parseMetricLine(line string) (string, metricKey, string, bool) {
	open := strings.IndexByte(line, '{')
	close := strings.Index(line, `"} `)
	if open <= 0 || close <= open {
		return "", metricKey{}, "", false
	}
	name := line[:open]
	labels := line[open+1 : close+1]
	command, result, ok := parsePrometheusLabels(labels)
	if !ok {
		return "", metricKey{}, "", false
	}
	value := strings.TrimSpace(line[close+3:])
	if value == "" {
		return "", metricKey{}, "", false
	}
	return name, metricKey{Command: command, Result: result}, value, true
}

func parsePrometheusLabels(labels string) (string, string, bool) {
	rest, ok := strings.CutPrefix(labels, `command=`)
	if !ok {
		return "", "", false
	}
	cmdQuoted, tail, ok := splitQuotedValue(rest)
	if !ok {
		return "", "", false
	}
	resQuoted, ok := strings.CutPrefix(tail, `,result=`)
	if !ok {
		return "", "", false
	}
	command, err := strconv.Unquote(cmdQuoted)
	if err != nil {
		return "", "", false
	}
	result, err := strconv.Unquote(resQuoted)
	if err != nil {
		return "", "", false
	}
	return command, result, true
}

func splitQuotedValue(s string) (string, string, bool) {
	if len(s) < 2 || s[0] != '"' {
		return "", "", false
	}
	escaped := false
	for i := 1; i < len(s); i++ {
		if escaped {
			escaped = false
			continue
		}
		if s[i] == '\\' {
			escaped = true
			continue
		}
		if s[i] == '"' {
			return s[:i+1], s[i+1:], true
		}
	}
	return "", "", false
}

func writePrometheus(path string, metrics map[metricKey]metricValue) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	keys := make([]metricKey, 0, len(metrics))
	for key := range metrics {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Command != keys[j].Command {
			return keys[i].Command < keys[j].Command
		}
		return keys[i].Result < keys[j].Result
	})

	labels := make([]string, len(keys))
	for i, key := range keys {
		labels[i] = prometheusLabels(key)
	}

	var output strings.Builder
	output.Grow(256 + len(keys)*180)
	output.WriteString("# HELP all_cli_command_total Completed all-cli commands.\n")
	output.WriteString("# TYPE all_cli_command_total counter\n")
	for i, key := range keys {
		value := metrics[key]
		output.WriteString("all_cli_command_total")
		output.WriteString(labels[i])
		output.WriteByte(' ')
		output.WriteString(strconv.FormatUint(value.Count, 10))
		output.WriteByte('\n')
	}
	output.WriteString("# HELP all_cli_command_duration_seconds Command duration in seconds.\n")
	output.WriteString("# TYPE all_cli_command_duration_seconds summary\n")
	for i, key := range keys {
		value := metrics[key]
		output.WriteString("all_cli_command_duration_seconds_sum")
		output.WriteString(labels[i])
		output.WriteByte(' ')
		output.WriteString(strconv.FormatFloat(value.DurationSum, 'f', 6, 64))
		output.WriteByte('\n')
		output.WriteString("all_cli_command_duration_seconds_count")
		output.WriteString(labels[i])
		output.WriteByte(' ')
		output.WriteString(strconv.FormatUint(value.Count, 10))
		output.WriteByte('\n')
	}

	temp, err := os.CreateTemp(filepath.Dir(path), ".all-cli-prom-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.WriteString(output.String()); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}

var prometheusLabelReplacer = strings.NewReplacer(
	`\`, `\\`,
	"\n", `\n`,
	`"`, `\"`,
)

func prometheusLabels(key metricKey) string {
	return `{command="` + prometheusLabelReplacer.Replace(key.Command) + `",result="` + prometheusLabelReplacer.Replace(key.Result) + `"}`
}
