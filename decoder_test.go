package voc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"reflect"
	"testing"
)

func testType9(rate uint32, bits, channels byte, codec uint16, data ...byte) []byte {
	body := make([]byte, 12, 12+len(data))
	binary.LittleEndian.PutUint32(body, rate)
	body[4] = bits
	body[5] = channels
	binary.LittleEndian.PutUint16(body[6:], codec)
	return testBlock(9, append(body, data...))
}

func decodeAll(t *testing.T, data []byte) ([]any, error) {
	t.Helper()
	r, err := NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	d := NewDecoder(r)
	var got []any
	for {
		v, err := d.Next()
		if err != nil {
			if _, again := d.Next(); !errors.Is(again, err) {
				t.Errorf("Next() after error = %v, want %v", again, err)
			}
			if errors.Is(err, io.EOF) {
				err = nil
			}
			return got, err
		}
		got = append(got, v)
	}
}

func TestDecoder(t *testing.T) {
	tests := []struct {
		name   string
		blocks [][]byte
		want   []any
	}{
		{
			name:   "8-bit PCM",
			blocks: [][]byte{testBlock(1, []byte{0xa6, 0, 0, 128, 255})},
			want:   []any{Audio{SampleRate: 11111, Channels: 1, Samples: []int16{-32768, 0, 32512}}},
		},
		{
			name:   "16-bit PCM in type 1",
			blocks: [][]byte{testBlock(1, []byte{0xa6, 4, 0x34, 0x12, 0xff, 0xff})},
			want:   []any{Audio{SampleRate: 11111, Channels: 1, Samples: []int16{0x1234, -1}}},
		},
		{
			name: "16-bit stereo frame split across a marker",
			blocks: [][]byte{
				testType9(44100, 16, 2, 4, 1, 0, 2),
				testBlock(4, []byte{7, 0}),
				testBlock(2, []byte{0, 3, 0, 4, 0}),
			},
			want: []any{
				Marker{ID: 7},
				Audio{SampleRate: 44100, Channels: 2, Samples: []int16{1, 2, 3, 4}},
			},
		},
		{
			name: "stereo 8-bit PCM from type 8",
			blocks: [][]byte{
				testBlock(8, []byte{0, 0, 0, 1}),
				testBlock(1, []byte{0, 0, 129, 127}),
			},
			want: []any{Audio{SampleRate: 1953, Channels: 2, Samples: []int16{256, -256}}},
		},
		{
			name:   "A-law in type 1",
			blocks: [][]byte{testBlock(1, []byte{0xa6, 6, 0xd5, 0x55, 0xaa, 0x2a, 0xc5})},
			want:   []any{Audio{SampleRate: 11111, Channels: 1, Samples: []int16{8, -8, 32256, -32256, 264}}},
		},
		{
			name: "stereo μ-law frame split across blocks",
			blocks: [][]byte{
				testType9(8000, 8, 2, 7, 0xff, 0x80, 0x00),
				testBlock(2, []byte{0xf0}),
			},
			want: []any{
				Audio{SampleRate: 8000, Channels: 2, Samples: []int16{0, 32124}},
				Audio{SampleRate: 8000, Channels: 2, Samples: []int16{-32124, 120}},
			},
		},
		{
			name: "rate, channel, and codec changes",
			blocks: [][]byte{
				testBlock(1, []byte{0xa6, 0, 129}),
				testType9(44100, 16, 2, 4, 1, 0, 2, 0),
				testType9(8000, 8, 1, 6, 0xd5),
			},
			want: []any{
				Audio{SampleRate: 11111, Channels: 1, Samples: []int16{256}},
				Audio{SampleRate: 44100, Channels: 2, Samples: []int16{1, 2}},
				Audio{SampleRate: 8000, Channels: 1, Samples: []int16{8}},
			},
		},
		{
			name: "silence keeps the channel count",
			blocks: [][]byte{
				testBlock(3, []byte{1, 0, 0xa6}),
				testType9(8000, 8, 2, 0, 128, 128),
				testBlock(3, []byte{0, 0, 0x83}),
			},
			want: []any{
				Audio{SampleRate: 11111, Channels: 1, Samples: []int16{0, 0}, Silent: true},
				Audio{SampleRate: 8000, Channels: 2, Samples: []int16{0, 0}},
				Audio{SampleRate: 8000, Channels: 2, Samples: []int16{0, 0}, Silent: true},
			},
		},
		{
			// Codes 7, 1, 0, 8, 15 add +7, +3, +1, -0, and -7.
			name:   "4-bit ADPCM steps",
			blocks: [][]byte{testBlock(1, []byte{0xa6, 1, 128, 0x71, 0x08, 0xf0})},
			want: []any{Audio{SampleRate: 11111, Channels: 1, Samples: []int16{
				0, 7 << 8, 10 << 8, 11 << 8, 11 << 8, 4 << 8, 5 << 8,
			}}},
		},
		{
			name:   "4-bit ADPCM clamps at the maximum step",
			blocks: [][]byte{testBlock(1, []byte{0xa6, 1, 128, 0x77, 0x77, 0x77, 0xff, 0xff, 0xff})},
			want: []any{Audio{SampleRate: 11111, Channels: 1, Samples: []int16{
				0, 7 << 8, 22 << 8, 52 << 8, 112 << 8, 127 << 8, 127 << 8,
				67 << 8, 7 << 8, -53 << 8, -113 << 8, -128 << 8, -128 << 8,
			}}},
		},
		{
			name: "4-bit ADPCM state continues and resets",
			blocks: [][]byte{
				testBlock(1, []byte{0xa6, 1, 128, 0x71}),
				testBlock(3, []byte{0, 0, 0xa6}),
				testBlock(2, []byte{0x11}),
				testBlock(1, []byte{0xa6, 1, 130, 0x11}),
			},
			want: []any{
				Audio{SampleRate: 11111, Channels: 1, Samples: []int16{0, 7 << 8, 10 << 8}},
				Audio{SampleRate: 11111, Channels: 1, Samples: []int16{0}, Silent: true},
				Audio{SampleRate: 11111, Channels: 1, Samples: []int16{13 << 8, 16 << 8}},
				Audio{SampleRate: 11111, Channels: 1, Samples: []int16{2 << 8, 3 << 8, 4 << 8}},
			},
		},
		{
			name: "3-bit and 2-bit ADPCM",
			blocks: [][]byte{
				testBlock(1, []byte{0xa6, 2, 128, 0b001_101_00}),
				testType9(8000, 2, 1, 3, 128, 0b01_00_10_11),
			},
			want: []any{
				Audio{SampleRate: 11111, Channels: 1, Samples: []int16{0, 1 << 8, 0, 0}},
				Audio{SampleRate: 8000, Channels: 1, Samples: []int16{0, 1 << 8, 2 << 8, 2 << 8, 1 << 8}},
			},
		},
		{
			name: "partial frames are ignored",
			blocks: [][]byte{
				testType9(8000, 16, 1, 4, 1, 0, 2),
				testType9(8000, 8, 2, 0, 129, 129, 130),
			},
			want: []any{
				Audio{SampleRate: 8000, Channels: 1, Samples: []int16{1}},
				Audio{SampleRate: 8000, Channels: 2, Samples: []int16{256, 256}},
			},
		},
		{
			name:   "empty ADPCM payload",
			blocks: [][]byte{testBlock(1, []byte{0xa6, 1})},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeAll(t, testVOC(tt.blocks...))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestDecoderErrors(t *testing.T) {
	tests := []struct {
		name   string
		blocks [][]byte
		want   error
	}{
		{"continuation without sound", [][]byte{testBlock(2, []byte{1})}, ErrMalformed},
		{"unknown codec", [][]byte{testBlock(1, []byte{0xa6, 9, 1})}, ErrUnsupportedCodec},
		{"stereo 4-bit ADPCM", [][]byte{testType9(8000, 4, 2, 1, 1)}, ErrUnsupportedCodec},
		{"stereo 3-bit ADPCM", [][]byte{testBlock(8, []byte{0, 0, 2, 1}), testBlock(1, []byte{0, 2, 1})}, ErrUnsupportedCodec},
		{"stereo 2-bit ADPCM", [][]byte{testType9(8000, 2, 2, 3, 1)}, ErrUnsupportedCodec},
		{"16-bit ADPCM with three channels", [][]byte{testType9(8000, 16, 3, 0x0200, 1)}, ErrUnsupportedCodec},
		{"invalid 16-bit ADPCM bit depth", [][]byte{testType9(8000, 8, 1, 0x0200, 1)}, ErrMalformed},
		{"invalid ADPCM bit depth", [][]byte{testType9(8000, 4, 1, 3, 1)}, ErrMalformed},
		{"invalid bit depth", [][]byte{testType9(8000, 99, 1, 0, 1)}, ErrMalformed},
		{"invalid μ-law bit depth", [][]byte{testType9(8000, 16, 1, 7, 1)}, ErrMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := decodeAll(t, testVOC(tt.blocks...)); !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestDecoderSplitsLargeBlocks(t *testing.T) {
	const size = 2*maxDecodeBytes + 5
	got, err := decodeAll(t, testVOC(testBlock(1, append([]byte{0xa6, 1}, make([]byte, size)...))))
	if err != nil {
		t.Fatal(err)
	}
	var samples int
	for _, v := range got {
		samples += len(v.(Audio).Samples)
	}
	if want := 2*size - 1; len(got) != 3 || samples != want {
		t.Errorf("got %d values with %d samples, want 3 with %d", len(got), samples, want)
	}
}

func FuzzDecoder(f *testing.F) {
	f.Add(testVOC(testBlock(1, []byte{0xa6, 0, 1}), testBlock(2, []byte{2})))
	f.Add(testVOC(testBlock(1, []byte{0xa6, 1, 128, 0x7f}), testBlock(3, []byte{1, 0, 0xa6})))
	f.Add(testVOC(testType9(8000, 16, 2, 4, 1, 2, 3, 4)))
	f.Add(testVOC(testType9(8000, 8, 1, 6, 1, 2), testType9(8000, 8, 2, 7, 1, 2)))
	f.Add(testVOC(testBlock(1, []byte{0xa6, 2, 128, 0x7f}), testBlock(1, []byte{0xa6, 3, 128, 0x7f})))
	f.Add(testVOC(testType9(8000, 16, 2, 0x0200, 1, 2), testBlock(2, []byte{0x7f})))
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := NewReader(bytes.NewReader(data))
		if err != nil {
			return
		}
		d := NewDecoder(r)
		var decoded int
		for range len(data) + 1 {
			v, err := d.Next()
			if errors.Is(err, io.EOF) || errors.Is(err, ErrMalformed) || errors.Is(err, ErrUnsupportedCodec) {
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			a, ok := v.(Audio)
			if !ok {
				continue
			}
			if a.SampleRate == 0 || a.Channels == 0 || len(a.Samples) == 0 || len(a.Samples)%a.Channels != 0 {
				t.Fatalf("invalid audio: %d Hz, %d samples, %d channels", a.SampleRate, len(a.Samples), a.Channels)
			}
			if a.Silent {
				if len(a.Samples) > 65536*a.Channels {
					t.Fatalf("silence has %d samples for %d channels", len(a.Samples), a.Channels)
				}
				continue
			}
			// 2-bit ADPCM expands the most, to four samples per byte.
			decoded += len(a.Samples)
			if decoded > 4*len(data) {
				t.Fatalf("decoded %d samples from %d input bytes", decoded, len(data))
			}
		}
		t.Fatal("Next() did not terminate within the input-size bound")
	})
}

func BenchmarkDecoder(b *testing.B) {
	payload := make([]byte, 1<<20)
	for i := range payload {
		payload[i] = byte(i*i*31 + i>>3)
	}
	benchmarks := []struct {
		name  string
		codec uint16
		bits  byte
	}{
		{"PCM8", codecPCM8, 8},
		{"PCM16", codecPCM16, 16},
		{"ALaw", codecALaw, 8},
		{"ULaw", codecULaw, 8},
		{"ADPCM4", codecADPCM4, 4},
		{"ADPCM3", codecADPCM3, 3},
		{"ADPCM2", codecADPCM2, 2},
		{"CT", codecCT, 16},
	}
	for _, bb := range benchmarks {
		b.Run(bb.name, func(b *testing.B) {
			data := testVOC(testType9(44100, bb.bits, 1, bb.codec, payload...))
			b.ReportAllocs()
			var samples int
			for b.Loop() {
				r, err := NewReader(bytes.NewReader(data))
				if err != nil {
					b.Fatal(err)
				}
				d := NewDecoder(r)
				for {
					v, err := d.Next()
					if errors.Is(err, io.EOF) {
						break
					}
					if err != nil {
						b.Fatal(err)
					}
					samples += len(v.(Audio).Samples)
				}
			}
			b.ReportMetric(float64(samples)/1e6/b.Elapsed().Seconds(), "Msamples/s")
		})
	}
}
