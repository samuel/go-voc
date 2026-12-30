package voc

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestADPCMReference decodes data that reaches almost every step and code. The
// hashes come from a separate implementation.
func TestADPCMReference(t *testing.T) {
	data := []byte{128}
	for i := range 4096 {
		data = append(data, byte(i*i*31+i>>3))
	}
	tests := []struct {
		name   string
		format *adpcmFormat
		want   string
	}{
		{"4-bit", adpcm4Format, "f4ef92bdd8f89b32c9303135494846d1087e340c700ac5b1836b8ac32d8b24df"},
		{"3-bit", adpcm3Format, "7cbae87659fdf77d567d03f2f6b1846b083ca8e26ec71ea811c6c6153970c16d"},
		{"2-bit", adpcm2Format, "6c070d16388a08e8fcadf12362cd3eee49d28ec4baffa2285cc8e9a2d10ce1e8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := adpcmDecoder{format: tt.format}
			samples := d.decode(data)
			buf, err := binary.Append(nil, binary.LittleEndian, samples)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(buf)
			if got := hex.EncodeToString(sum[:]); got != tt.want {
				t.Errorf("hash = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestADPCMSteps(t *testing.T) {
	tests := []struct {
		name   string
		format *adpcmFormat
		data   []byte
		want   []int // Unsigned 8-bit samples.
	}{
		{
			// Codes 3, 1, 1; then 7, 0, 0.
			name:   "3-bit",
			format: adpcm3Format,
			data:   []byte{128, 0b011_001_01, 0b111_000_00},
			want:   []int{128, 131, 134, 137, 130, 132, 133},
		},
		{
			name:   "3-bit maximum step",
			format: adpcm3Format,
			data:   []byte{10, 0b011_011_00, 0b011_011_00, 0b011_011_00, 0b011_011_00},
			want:   []int{10, 13, 20, 22, 29, 43, 47, 61, 89, 97, 125, 181, 189},
		},
		{
			// Codes 1, 1, 1, 1; 1, 1, 0, 2; then 3, 3, 3, 3.
			name:   "2-bit",
			format: adpcm2Format,
			data:   []byte{0, 0b01_01_01_01, 0b01_01_00_10, 0b11_11_11_11},
			want:   []int{0, 1, 4, 10, 22, 46, 94, 110, 102, 90, 66, 18, 0},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := adpcmDecoder{format: tt.format}
			var got []int
			for _, s := range d.decode(tt.data) {
				got = append(got, int(s>>8)+128)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got  %v\nwant %v", got, tt.want)
			}
		})
	}
}

// TestADPCMMatchesOriginal compares ADPCM files with uncompressed versions of
// the same recordings. The files are not distributed with the module.
func TestADPCMMatchesOriginal(t *testing.T) {
	load := func(t *testing.T, name string) []int16 {
		path := filepath.Join(defaultCorpusDir, name)
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			t.Skipf("%s not found", path)
		}
		d := NewDecoder(openCorpusFile(t, path))
		var samples []int16
		for {
			v, err := d.Next()
			if errors.Is(err, io.EOF) {
				return samples
			}
			if err != nil {
				t.Fatal(err)
			}
			if a, ok := v.(Audio); ok {
				samples = append(samples, a.Samples...)
			}
		}
	}
	for _, tt := range []struct {
		name, original string
		min            float64
	}{
		{"BBC_4BIT.VOC", "BBC_8BIT.VOC", 0.98},
		{"BBC_3BIT.VOC", "BBC_8BIT.VOC", 0.93},
		{"BBC_2BIT.VOC", "BBC_8BIT.VOC", 0.8},
		{"TAXI4BIT.VOC", "TAXI8BIT.VOC", 0.98},
		{"TAXI3BIT.VOC", "TAXI8BIT.VOC", 0.93},
		{"TAXI2BIT.VOC", "TAXI8BIT.VOC", 0.8},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := correlation(load(t, tt.name), load(t, tt.original))
			t.Logf("correlation = %.3f", got)
			if got < tt.min {
				t.Errorf("correlation = %.3f, want at least %.2f", got, tt.min)
			}
		})
	}
}

func correlation(a, b []int16) float64 {
	n := min(len(a), len(b))
	var sumA, sumB, sumAA, sumBB, sumAB float64
	for i := range n {
		x, y := float64(a[i]), float64(b[i])
		sumA += x
		sumB += y
		sumAA += x * x
		sumBB += y * y
		sumAB += x * y
	}
	c := float64(n)
	return (c*sumAB - sumA*sumB) / math.Sqrt((c*sumAA-sumA*sumA)*(c*sumBB-sumB*sumB))
}
