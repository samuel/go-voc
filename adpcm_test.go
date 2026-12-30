package voc

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"slices"
	"testing"
)

// TestADPCMReference decodes data that reaches almost every step and code. The
// hashes come from a separate implementation based on published step tables.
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
		{"3-bit", adpcm3Format, "7420f49bd6738f57cf46529b0e0ca193d80797b844347c33c97d1ff4b57cbd22"},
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
			// Codes 3, 1, 2(+0); then 7, 0, 0.
			name:   "3-bit",
			format: adpcm3Format,
			data:   []byte{128, 0b011_001_01, 0b111_000_00},
			want:   []int{128, 131, 134, 139, 132, 134, 135},
		},
		{
			name:   "3-bit maximum step",
			format: adpcm3Format,
			data:   []byte{10, 0b011_011_00, 0b011_011_00, 0b011_011_00, 0b011_011_00},
			want:   []int{10, 13, 20, 22, 29, 43, 47, 61, 89, 94, 122, 157, 162},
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
