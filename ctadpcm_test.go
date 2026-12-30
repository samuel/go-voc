package voc

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"testing"
)

// TestCTADPCM decodes generated data. The hashes come from FFmpeg output.
func TestCTADPCM(t *testing.T) {
	data := []byte{128}
	for i := range 4096 {
		data = append(data, byte(i*i*31+i>>3))
	}
	tests := []struct {
		name     string
		channels byte
		want     string
	}{
		{"mono", 1, "12983e75482775bb086ba54da0752915ccb72e4235d7d9646cbef64af9f60287"},
		{"stereo", 2, "6280242ba8113795715c178ee711374ad2475b70e0d93670cbbc19bbab38da5d"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Split the data to check that state carries over.
			got, err := decodeAll(t, testVOC(
				testType9(44100, 16, tt.channels, 0x0200, data[:1001]...),
				testBlock(3, []byte{0, 0, 0xa6}),
				testBlock(2, data[1001:]),
			))
			if err != nil {
				t.Fatal(err)
			}
			h := sha256.New()
			for _, v := range got {
				a := v.(Audio)
				if a.Silent {
					continue
				}
				if a.Channels != int(tt.channels) {
					t.Errorf("channels = %d, want %d", a.Channels, tt.channels)
				}
				if err := binary.Write(h, binary.LittleEndian, a.Samples); err != nil {
					t.Fatal(err)
				}
			}
			if hash := hex.EncodeToString(h.Sum(nil)); hash != tt.want {
				t.Errorf("hash = %s, want %s", hash, tt.want)
			}
		})
	}
}
