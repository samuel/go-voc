package main

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"samuelks.com/voc"
)

func writeVOC(t *testing.T, blocks ...[]byte) string {
	t.Helper()
	data := []byte("Creative Voice File\x1a\x1a\x00\x0a\x01\x29\x11")
	for _, b := range blocks {
		data = append(data, b...)
	}
	path := filepath.Join(t.TempDir(), "in.voc")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestConvert(t *testing.T) {
	sound := []byte{1, 4, 0, 0, 0x83, 0, 129, 127} // 8000 Hz, two samples.
	otherRate := []byte{1, 3, 0, 0, 0xa6, 0, 128}  // 11111 Hz, one sample.
	silence := []byte{3, 3, 0, 0, 3, 0, 0x06}      // 4000 Hz, four samples.
	marker := []byte{4, 2, 0, 0, 1, 0}
	truncated := []byte{2, 9, 0, 0, 1}                  // Declares nine bytes, has one.
	unsupported := []byte{1, 3, 0, 0, 0x83, 0x09, 0x00} // Unknown codec.

	tests := []struct {
		name    string
		blocks  [][]byte
		split   bool
		want    map[string][]int16
		wantErr error
	}{
		{name: "single file", blocks: [][]byte{sound, marker, sound}, want: map[string][]int16{"in.wav": {256, -256, 256, -256}}},
		{name: "split at markers", blocks: [][]byte{marker, sound, marker, sound}, split: true, want: map[string][]int16{"in-01.wav": {256, -256}, "in-02.wav": {256, -256}}},
		{name: "rate change", blocks: [][]byte{sound, otherRate}, want: map[string][]int16{"in-01.wav": {256, -256}, "in-02.wav": {0}}},
		{name: "silence uses the clip rate", blocks: [][]byte{silence, sound, silence}, want: map[string][]int16{"in.wav": {0, 0, 0, 0, 0, 0, 0, 0, 256, -256, 0, 0, 0, 0, 0, 0, 0, 0}}},
		{name: "only silence", blocks: [][]byte{silence}, want: map[string][]int16{"in.wav": {0, 0, 0, 0}}},
		{name: "keeps audio before an error", blocks: [][]byte{sound, truncated}, want: map[string][]int16{"in.wav": {256, -256}}, wantErr: voc.ErrMalformed},
		{name: "unsupported codec", blocks: [][]byte{unsupported}, want: map[string][]int16{}, wantErr: voc.ErrUnsupportedCodec},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := t.TempDir()
			written, err := convert(writeVOC(t, tt.blocks...), out, "wav", tt.split, false)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("convert() error = %v, want %v", err, tt.wantErr)
			}
			got := map[string][]int16{}
			for _, name := range written {
				data, err := os.ReadFile(name)
				if err != nil {
					t.Fatal(err)
				}
				samples := make([]int16, (len(data)-wavHeaderSize)/2)
				for i := range samples {
					samples[i] = int16(binary.LittleEndian.Uint16(data[wavHeaderSize+2*i:]))
				}
				got[filepath.Base(name)] = samples
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestConvertDoesNotOverwrite(t *testing.T) {
	in := writeVOC(t, []byte{1, 3, 0, 0, 0x83, 0, 128})
	out := t.TempDir()
	if _, err := convert(in, out, "wav", false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := convert(in, out, "wav", false, false); !errors.Is(err, fs.ErrExist) {
		t.Errorf("second convert() error = %v, want fs.ErrExist", err)
	}
	if _, err := convert(in, out, "wav", false, true); err != nil {
		t.Errorf("convert() with force: %v", err)
	}
}
