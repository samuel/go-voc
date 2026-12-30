package voc

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestDecodeSamples decodes real files. The PCM hashes come from independent
// decoders and cover all samples as signed 16-bit little-endian values.
func TestDecodeSamples(t *testing.T) {
	audio := func(rate uint32, samples int) Audio {
		return Audio{SampleRate: rate, Channels: 1, Samples: make([]int16, samples)}
	}
	tests := []struct {
		file string
		want []any // Decoded values with samples zeroed.
		hash string
	}{
		{
			// 8-bit PCM without a terminator block.
			file: "test1.voc",
			want: []any{audio(10989, 13650)},
			hash: "73bb479714c05705e8c62a0bd1ef78ff13ebd3be283c6315a442b3023795647c",
		},
		{
			// The type 8 block sets the sample rate.
			file: "sfx03b.voc",
			want: []any{audio(7350, 4660)},
			hash: "927b7e6d351e76b11e60f98b02f043b65f6bf4d8206b380b36235daa01de2862",
		},
		{
			file: "reactor.voc",
			want: []any{RepeatStart{Count: 0xffff}, audio(8000, 7398), RepeatEnd{}},
			hash: "2adaae8e0dc425eeb17ffbadef7425b32bdaf01ce36be4fc7b1def5dc7cda5a5",
		},
		{
			// 4-bit ADPCM streams separated by markers.
			file: "sfxdq-trimmed.voc",
			want: []any{
				Marker{ID: 8}, audio(7407, 321),
				Marker{ID: 10}, audio(7407, 459),
				Marker{ID: 11}, audio(7407, 947),
				Marker{ID: 12}, audio(7407, 963),
			},
			hash: "7dee8a0989cd57830a7881a36e31a87ba212a314ccbfe94bb2047527b8ee7704",
		},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			f, err := os.Open(filepath.Join("testdata", tt.file))
			if err != nil {
				t.Fatal(err)
			}
			//nolint:errcheck // The file is only read.
			defer f.Close()
			r, err := NewReader(f)
			if err != nil {
				t.Fatal(err)
			}

			d := NewDecoder(r)
			h := sha256.New()
			var got []any
			for {
				v, err := d.Next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if a, ok := v.(Audio); ok {
					if err := binary.Write(h, binary.LittleEndian, a.Samples); err != nil {
						t.Fatal(err)
					}
					clear(a.Samples)
				}
				got = append(got, v)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("decoded values differ:\ngot  %+v\nwant %+v", got, tt.want)
			}
			if hash := hex.EncodeToString(h.Sum(nil)); hash != tt.hash {
				t.Errorf("PCM hash = %s, want %s", hash, tt.hash)
			}
		})
	}
}
