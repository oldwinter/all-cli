package execx

import (
	"strings"
	"testing"
)

func BenchmarkStripANSIClean64KiB(b *testing.B) {
	input := strings.Repeat("context=prod-us-east-1 namespace=payments status=ready\n", 1200)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if got := stripANSI(input); len(got) != len(input) {
			b.Fatalf("len = %d, want %d", len(got), len(input))
		}
	}
}

func BenchmarkStripANSIWithEscapes(b *testing.B) {
	input := strings.Repeat("\x1b[32mOK\x1b[0m context=\x1b[1mprod-us-east-1\x1b[0m\n", 128)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if got := stripANSI(input); len(got) == 0 {
			b.Fatal("empty output")
		}
	}
}
