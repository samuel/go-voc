package voc

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"testing"
)

// TestG711Tables checks all 256 codes. The hashes come from FFmpeg output as
// signed 16-bit little-endian values.
func TestG711Tables(t *testing.T) {
	tests := []struct {
		name  string
		table *[256]int16
		want  string
	}{
		{"A-law", alawTable, "e04788d110e58ff8c70c93b8480190d973e3b67876b6119abbaec766cc75c174"},
		{"μ-law", ulawTable, "3dab54339e520bb2c924826e3b72a917a2b612e9fd12fc867500f1d983a75827"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := binary.Append(nil, binary.LittleEndian, tt.table)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(data)
			if got := hex.EncodeToString(sum[:]); got != tt.want {
				t.Errorf("table hash = %s, want %s", got, tt.want)
			}
		})
	}
}
