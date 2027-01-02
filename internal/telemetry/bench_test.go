package telemetry

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkRecorderFinishLocalOnly(b *testing.B) {
	rec, err := New(Config{
		Release:     "v0.1.0",
		TraceParent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
	})
	if err != nil {
		b.Fatal(err)
	}
	ctx, span := rec.Start(context.Background())

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rec.Finish(ctx, span, "status", nil)
	}
}

func BenchmarkRecordPrometheus20Series(b *testing.B) {
	path := filepath.Join(b.TempDir(), "all-cli.prom")
	for i := range 20 {
		if err := recordPrometheus(path, fmt.Sprintf("cmd-%02d", i), "success", 25*time.Millisecond); err != nil {
			b.Fatal(err)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := recordPrometheus(path, "status", "success", 12*time.Millisecond); err != nil {
			b.Fatal(err)
		}
	}
}
