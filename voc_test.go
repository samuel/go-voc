package voc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// defaultCorpusDir is an optional local directory of VOC samples that is not distributed with the module.
const defaultCorpusDir = "voc-samples-extra"

// expectedCorpusErrors records malformed samples and the exact parser error they should produce.
var expectedCorpusErrors = map[string]string{
	// vphorse.voc ends with a type 8 block declaring 2,560 bytes instead of the required 4.
	"vphorse.voc": "voc: malformed data: block type 8: size 2560, want 4",
}

func TestReadExternalCorpus(t *testing.T) {
	corpusDir := os.Getenv("VOC_TESTDATA")
	if corpusDir == "" {
		if _, err := os.Stat(defaultCorpusDir); errors.Is(err, fs.ErrNotExist) {
			t.Skipf("%s not found; set VOC_TESTDATA to scan an external VOC corpus", defaultCorpusDir)
		}
		corpusDir = defaultCorpusDir
	}

	var found bool
	err := filepath.WalkDir(corpusDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.EqualFold(filepath.Ext(path), ".voc") {
			return nil
		}
		found = true
		rel, err := filepath.Rel(corpusDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		t.Run(rel, func(t *testing.T) {
			t.Run("read", func(t *testing.T) {
				r := openCorpusFile(t, path)
				checkCorpusResult(t, expectedCorpusErrors[rel], func() error {
					_, err := r.Next()
					return err
				})
			})
			t.Run("decode", func(t *testing.T) {
				d := NewDecoder(openCorpusFile(t, path))
				var samples int
				checkCorpusResult(t, expectedCorpusErrors[rel], func() error {
					v, err := d.Next()
					if a, ok := v.(Audio); ok {
						samples += len(a.Samples)
					}
					return err
				})
				if samples == 0 {
					t.Error("no audio decoded")
				}
			})
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Errorf("no .voc files in %s", corpusDir)
	}
}

func openCorpusFile(t *testing.T, path string) *Reader {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		//nolint:errcheck // The file is only read.
		f.Close()
	})
	r, err := NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// checkCorpusResult calls next until it fails and checks the final error.
// An empty wantErr means io.EOF.
func checkCorpusResult(t *testing.T, wantErr string, next func() error) {
	t.Helper()
	var err error
	for err == nil {
		err = next()
	}
	if wantErr == "" {
		if !errors.Is(err, io.EOF) {
			t.Fatalf("error = %v, want io.EOF", err)
		}
	} else if err.Error() != wantErr {
		t.Fatalf("error = %q, want %q", err, wantErr)
	}
}

func TestReadSyntheticBlocks(t *testing.T) {
	type9Body := make([]byte, 14)
	binary.LittleEndian.PutUint32(type9Body[:4], 22050)
	type9Body[4] = 8
	type9Body[5] = 2
	binary.LittleEndian.PutUint16(type9Body[6:8], 3)
	copy(type9Body[12:], []byte{0xaa, 0xbb})

	tests := []struct {
		name   string
		blocks [][]byte
		want   any
	}{
		{
			name:   "sound data",
			blocks: [][]byte{testBlock(1, []byte{0xa6, 0, 0xaa, 0xbb})},
			want:   SoundData{SampleRate: 11111, Channels: 1, CodecID: 0, Data: []byte{0xaa, 0xbb}},
		},
		{
			name:   "sound continuation",
			blocks: [][]byte{testBlock(2, []byte{0xaa, 0xbb})},
			want:   SoundContinue{Data: []byte{0xaa, 0xbb}},
		},
		{
			name:   "silence",
			blocks: [][]byte{testBlock(3, []byte{5, 0, 0xa6})},
			want:   Silence{Samples: 6, SampleRate: 11111},
		},
		{
			name:   "maximum silence",
			blocks: [][]byte{testBlock(3, []byte{0xff, 0xff, 0xa6})},
			want:   Silence{Samples: 65536, SampleRate: 11111},
		},
		{
			name:   "marker",
			blocks: [][]byte{testBlock(4, []byte{0x34, 0x12})},
			want:   Marker{ID: 0x1234},
		},
		{
			name:   "text",
			blocks: [][]byte{testBlock(5, []byte{'h', 'i', 0})},
			want:   Text{Value: "hi"},
		},
		{
			name:   "repeat start",
			blocks: [][]byte{testBlock(6, []byte{2, 0})},
			want:   RepeatStart{Count: 2},
		},
		{
			name:   "repeat end",
			blocks: [][]byte{testBlock(7, nil)},
			want:   RepeatEnd{},
		},
		{
			name: "extended sound data",
			blocks: [][]byte{
				testBlock(8, []byte{0, 0, 3, 0}),
				testBlock(1, []byte{0xff, 0, 0xaa}),
			},
			want: SoundData{SampleRate: 3906, Channels: 1, CodecID: 3, Data: []byte{0xaa}},
		},
		{
			name:   "new sound data",
			blocks: [][]byte{testBlock(9, type9Body)},
			want:   SoundData{SampleRate: 22050, Channels: 2, BitsPerSample: 8, CodecID: 3, Data: []byte{0xaa, 0xbb}},
		},
		{
			name:   "unknown block",
			blocks: [][]byte{testBlock(42, []byte{0xaa, 0xbb})},
			want:   UnknownBlock{Type: 42, Data: []byte{0xaa, 0xbb}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := NewReader(bytes.NewReader(testVOC(tt.blocks...)))
			if err != nil {
				t.Fatal(err)
			}

			got, err := r.Next()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Next() = %#v, want %#v", got, tt.want)
			}
			if _, err := r.Next(); !errors.Is(err, io.EOF) {
				t.Errorf("Next() after block error = %v, want io.EOF", err)
			}
		})
	}
}

func TestVersionIsExposedWithoutGatingBlocks(t *testing.T) {
	body := make([]byte, 12)
	binary.LittleEndian.PutUint32(body[:4], 8000)
	body[4] = 8
	body[5] = 1
	data := testVOC(testBlock(9, body))
	data[22] = 0
	data[23] = 1
	checksum := ^(uint16(data[23])<<8 | uint16(data[22])) + 0x1234
	binary.LittleEndian.PutUint16(data[24:26], checksum)

	r, err := NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := r.Header().Version, [2]byte{1, 0}; got != want {
		t.Errorf("Header().Version = %v, want %v", got, want)
	}
	if block, err := r.Next(); err != nil {
		t.Fatalf("reading type 9 block from version 1.0 header: %v", err)
	} else if sound, ok := block.(SoundData); !ok || sound.BitsPerSample != 8 {
		t.Errorf("Next() = %#v, want SoundData with 8 bits per sample", block)
	}
}

func TestNewReaderRejectsTruncatedHeader(t *testing.T) {
	_, err := NewReader(bytes.NewReader([]byte("Creative Voice")))
	if !errors.Is(err, ErrMalformed) {
		t.Fatal("NewReader() succeeded with a truncated header")
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("NewReader() error = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestNewReaderRejectsInvalidHeader(t *testing.T) {
	tests := []struct {
		name   string
		mutate func([]byte)
	}{
		{
			name: "invalid magic",
			mutate: func(data []byte) {
				data[0] = 'X'
			},
		},
		{
			name: "invalid checksum",
			mutate: func(data []byte) {
				data[24]++
			},
		},
		{
			name: "offset before header end",
			mutate: func(data []byte) {
				binary.LittleEndian.PutUint16(data[20:22], 25)
			},
		},
		{
			name: "offset past end of file",
			mutate: func(data []byte) {
				binary.LittleEndian.PutUint16(data[20:22], 28)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := testVOC()
			tt.mutate(data)
			if _, err := NewReader(bytes.NewReader(data)); !errors.Is(err, ErrMalformed) {
				t.Fatal("NewReader() succeeded with an invalid header")
			}
		})
	}
}

func TestNextRejectsMalformedBlocks(t *testing.T) {
	tests := []struct {
		name   string
		blocks [][]byte
	}{
		{
			name:   "truncated block header",
			blocks: [][]byte{{1, 0}},
		},
		{
			name:   "type 1 size too small",
			blocks: [][]byte{testBlockWithSize(1, 1, []byte{0})},
		},
		{
			name:   "type 3 size too small",
			blocks: [][]byte{testBlockWithSize(3, 2, []byte{0, 0})},
		},
		{
			name:   "type 4 size too small",
			blocks: [][]byte{testBlockWithSize(4, 1, []byte{0})},
		},
		{
			name:   "type 6 size too small",
			blocks: [][]byte{testBlockWithSize(6, 1, []byte{0})},
		},
		{
			name:   "type 8 size too small",
			blocks: [][]byte{testBlockWithSize(8, 3, []byte{0, 0, 0})},
		},
		{
			name:   "type 8 size too large",
			blocks: [][]byte{testBlock(8, []byte{0, 0, 0, 0, 0})},
		},
		{
			name:   "type 8 invalid channel mode",
			blocks: [][]byte{testBlock(8, []byte{0, 0, 0, 2})},
		},
		{
			name: "type 8 not followed by type 1",
			blocks: [][]byte{
				testBlock(8, []byte{0, 0, 0, 0}),
				testBlock(2, nil),
			},
		},
		{
			name:   "type 8 at end of input",
			blocks: [][]byte{testBlock(8, []byte{0, 0, 0, 0})},
		},
		{
			name:   "type 8 followed by terminator",
			blocks: [][]byte{testBlock(8, []byte{0, 0, 0, 0}), {0}},
		},
		{
			name:   "type 9 size too small",
			blocks: [][]byte{testBlockWithSize(9, 11, make([]byte, 11))},
		},
		{
			name:   "truncated block body",
			blocks: [][]byte{testBlockWithSize(1, 2, []byte{0xa6})},
		},
		{
			name:   "missing block body",
			blocks: [][]byte{testBlockWithSize(1, 2, nil)},
		},
		{
			name:   "truncated repeat end body",
			blocks: [][]byte{testBlockWithSize(7, 2, []byte{0})},
		},
		{
			name:   "truncated unknown block",
			blocks: [][]byte{testBlockWithSize(42, 2, []byte{0xaa})},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := NewReader(bytes.NewReader(testVOCWithoutTerminator(tt.blocks...)))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.Next(); err == nil || errors.Is(err, io.EOF) || !errors.Is(err, ErrMalformed) {
				t.Fatalf("Next() error = %v, want malformed-input error", err)
			}
		})
	}
}

func TestEOFWithoutTerminator(t *testing.T) {
	r, err := NewReader(bytes.NewReader(testVOCWithoutTerminator(testBlock(1, []byte{0xa6, 0}))))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("Next() at physical EOF = %v, want io.EOF", err)
	}
}

func TestNewReaderSeeksToStart(t *testing.T) {
	data := testVOC(testBlock(1, []byte{0xa6, 0, 0xaa}))
	input := bytes.NewReader(data)
	if _, err := input.Seek(5, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(input)
	if err != nil {
		t.Fatal(err)
	}
	block, err := r.Next()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := block, (SoundData{SampleRate: 11111, Channels: 1, Data: []byte{0xaa}}); !reflect.DeepEqual(got, want) {
		t.Errorf("Next() = %#v, want %#v", got, want)
	}
}

func TestMaxBlockSize(t *testing.T) {
	t.Run("rejects block larger than limit", func(t *testing.T) {
		data := testVOCWithoutTerminator(testBlockWithSize(2, 1024, nil))
		r, err := NewReader(bytes.NewReader(data), WithMaxBlockSize(512))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Next(); !errors.Is(err, ErrMalformed) {
			t.Fatalf("Next() error = %v, want ErrMalformed", err)
		}
	})

	t.Run("accepts block within limit", func(t *testing.T) {
		data := testVOC(testBlock(2, []byte{0xaa}))
		r, err := NewReader(bytes.NewReader(data), WithMaxBlockSize(1))
		if err != nil {
			t.Fatal(err)
		}
		block, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		if got, want := block, (SoundContinue{Data: []byte{0xaa}}); !reflect.DeepEqual(got, want) {
			t.Errorf("Next() = %#v, want %#v", got, want)
		}
	})
}

func TestNewReaderRejectsNegativeMaxBlockSize(t *testing.T) {
	_, err := NewReader(bytes.NewReader(testVOC()), WithMaxBlockSize(-1))
	if err == nil || errors.Is(err, ErrMalformed) {
		t.Fatalf("NewReader() error = %v, want a non-malformed error", err)
	}
}

func TestNewReaderReportsSeekErrors(t *testing.T) {
	wantErr := errors.New("injected seek failure")
	for failCall := range 3 {
		input := &failingSeeker{ReadSeeker: bytes.NewReader(testVOC()), failCall: failCall, err: wantErr}
		if _, err := NewReader(input); !errors.Is(err, wantErr) || errors.Is(err, ErrMalformed) {
			t.Errorf("seek %d: NewReader() error = %v, want %v", failCall, err, wantErr)
		}
	}
}

func TestType9RejectsInvalidMetadata(t *testing.T) {
	tests := []struct {
		name   string
		mutate func([]byte)
	}{
		{
			name:   "zero sample rate",
			mutate: func(b []byte) { binary.LittleEndian.PutUint32(b[:4], 0) },
		},
		{
			name:   "zero channels",
			mutate: func(b []byte) { b[5] = 0 },
		},
		{
			name:   "zero bits per sample",
			mutate: func(b []byte) { b[4] = 0 },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := make([]byte, 12)
			binary.LittleEndian.PutUint32(body[:4], 22050)
			body[4] = 8
			body[5] = 1
			tt.mutate(body)
			data := testVOC(testBlock(9, body))
			r, err := NewReader(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.Next(); !errors.Is(err, ErrMalformed) {
				t.Fatalf("Next() error = %v, want ErrMalformed", err)
			}
		})
	}
}

func TestNextAfterEOFOrError(t *testing.T) {
	t.Run("repeated EOF", func(t *testing.T) {
		data := append(testVOC(), 1, 2, 3)
		r, err := NewReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		for i := range 2 {
			if _, err := r.Next(); !errors.Is(err, io.EOF) {
				t.Fatalf("Next() call %d error = %v, want io.EOF", i+1, err)
			}
		}
	})

	t.Run("terminal after malformed block", func(t *testing.T) {
		data := testVOCWithoutTerminator(testBlockWithSize(1, 2, []byte{0xa6}))
		r, err := NewReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		_, firstErr := r.Next()
		if !errors.Is(firstErr, ErrMalformed) {
			t.Fatalf("first Next() error = %v, want ErrMalformed", firstErr)
		}
		_, secondErr := r.Next()
		if !errors.Is(secondErr, ErrMalformed) || secondErr.Error() != firstErr.Error() {
			t.Fatalf("second Next() error = %v, want the terminal error %v", secondErr, firstErr)
		}
	})
}

func TestUnknownBlockCanBeSkippedByCaller(t *testing.T) {
	data := testVOC(
		testBlock(42, []byte{0xaa, 0xbb}),
		testBlock(1, []byte{0xa6, 0, 0xcc}),
	)
	r, err := NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	block, err := r.Next()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := block, (UnknownBlock{Type: 42, Data: []byte{0xaa, 0xbb}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("Next() = %#v, want %#v", got, want)
	}
	block, err = r.Next()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := block, (SoundData{SampleRate: 11111, Channels: 1, Data: []byte{0xcc}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("Next() after unknown block = %#v, want %#v", got, want)
	}
}

func TestMaximumBlockSizeShortInput(t *testing.T) {
	const maxBlockSize = 1<<24 - 1
	data := testVOCWithoutTerminator(testBlockWithSize(2, maxBlockSize, nil))
	r, err := NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); !errors.Is(err, ErrMalformed) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("Next() error = %v, want malformed truncated payload", err)
	}
}

func TestTruncatedBlockDoesNotAllocateDeclaredSize(t *testing.T) {
	data := testVOCWithoutTerminator(testBlockWithSize(2, MaxBlockSize, nil))
	r, err := NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err = r.Next()
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrMalformed) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("Next() error = %v, want malformed truncated payload", err)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 1<<20 {
		t.Errorf("Next() allocated %d bytes for a missing payload", got)
	}
}

func TestReaderHandlesShortReads(t *testing.T) {
	data := testVOC(testBlock(1, []byte{0xa6, 0, 0xaa}))
	input := &chunkedReadSeeker{reader: bytes.NewReader(data), maxRead: 1}
	r, err := NewReader(input)
	if err != nil {
		t.Fatal(err)
	}
	block, err := r.Next()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := block, (SoundData{SampleRate: 11111, Channels: 1, Data: []byte{0xaa}}); !reflect.DeepEqual(got, want) {
		t.Errorf("Next() = %#v, want %#v", got, want)
	}
}

func TestReaderPreservesUnderlyingIOErrors(t *testing.T) {
	ioCause := errors.New("injected read failure")
	wantErr := &os.PathError{Op: "read", Path: "sample.voc", Err: ioCause}
	data := testVOC(testBlock(1, []byte{0xa6, 0}))
	input := &failingReadSeeker{
		reader:  bytes.NewReader(data),
		failAt:  30,
		readErr: wantErr,
	}
	r, err := NewReader(input)
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Next()
	if !errors.Is(err, ioCause) {
		t.Fatalf("Next() error = %v, want injected I/O error", err)
	}
	if _, ok := errors.AsType[*os.PathError](err); !ok {
		t.Fatalf("Next() error = %v, want wrapped *os.PathError", err)
	}
	if errors.Is(err, ErrMalformed) {
		t.Fatalf("Next() error = %v, did not expect ErrMalformed for underlying I/O failure", err)
	}
	if _, err := r.Next(); !errors.Is(err, ioCause) {
		t.Fatalf("Next() after I/O error = %v, want the original I/O error", err)
	}
}

func FuzzReader(f *testing.F) {
	f.Add(testVOC())
	f.Add(testVOC(testBlock(1, []byte{0xa6, 0, 0xaa})))
	f.Add(testVOC(testBlock(42, []byte{0xaa})))
	f.Add(testVOC(testBlock(8, []byte{0, 0, 0, 0}), testBlock(1, []byte{0xa6, 0})))
	f.Add([]byte("not a VOC file"))

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			t.Skip()
		}
		r, err := NewReader(bytes.NewReader(data))
		if err != nil {
			if !errors.Is(err, ErrMalformed) {
				t.Fatalf("NewReader() returned unexpected error: %v", err)
			}
			return
		}
		for range len(data) + 1 {
			_, err := r.Next()
			if err == nil {
				continue
			}
			if errors.Is(err, io.EOF) || errors.Is(err, ErrMalformed) {
				return
			}
			t.Fatalf("Next() returned unexpected error: %v", err)
		}
		t.Fatal("Next() did not terminate within the input-size bound")
	})
}

func BenchmarkReaderSmall(b *testing.B) {
	data := testVOC(testBlock(1, []byte{0xa6, 0, 0xaa, 0xbb}))
	benchmarkReader(b, data)
}

func BenchmarkReaderLargeBlock(b *testing.B) {
	body := bytes.Repeat([]byte{0x80}, 1<<20)
	data := testVOC(testBlock(2, body))
	benchmarkReader(b, data)
}

func benchmarkReader(b *testing.B, data []byte) {
	b.Helper()
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		reader, err := NewReader(bytes.NewReader(data))
		if err != nil {
			b.Fatal(err)
		}
		for {
			_, err := reader.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				b.Fatal(err)
			}
		}
	}
}

func testVOC(blocks ...[]byte) []byte {
	return append(testVOCWithoutTerminator(blocks...), 0)
}

func testVOCWithoutTerminator(blocks ...[]byte) []byte {
	data := make([]byte, 26)
	copy(data[:20], fileID)
	binary.LittleEndian.PutUint16(data[20:22], 26)
	data[22] = 0
	data[23] = 1
	checksum := ^(uint16(data[23])<<8 | uint16(data[22])) + 0x1234
	binary.LittleEndian.PutUint16(data[24:26], checksum)
	for _, block := range blocks {
		data = append(data, block...)
	}
	return data
}

func testBlock(typ byte, body []byte) []byte {
	return testBlockWithSize(typ, uint32(len(body)), body)
}

func testBlockWithSize(typ byte, size uint32, body []byte) []byte {
	block := []byte{typ, byte(size), byte(size >> 8), byte(size >> 16)}
	return append(block, body...)
}

type chunkedReadSeeker struct {
	reader  *bytes.Reader
	maxRead int
}

func (r *chunkedReadSeeker) Read(data []byte) (int, error) {
	if len(data) > r.maxRead {
		data = data[:r.maxRead]
	}
	return r.reader.Read(data)
}

func (r *chunkedReadSeeker) Seek(offset int64, whence int) (int64, error) {
	return r.reader.Seek(offset, whence)
}

type failingReadSeeker struct {
	reader  *bytes.Reader
	failAt  int64
	readErr error
}

func (r *failingReadSeeker) Read(data []byte) (int, error) {
	offset, err := r.reader.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}
	if offset >= r.failAt {
		return 0, r.readErr
	}
	if remain := r.failAt - offset; int64(len(data)) > remain {
		data = data[:remain]
	}
	return r.reader.Read(data)
}

func (r *failingReadSeeker) Seek(offset int64, whence int) (int64, error) {
	return r.reader.Seek(offset, whence)
}

type failingSeeker struct {
	io.ReadSeeker
	failCall int // Zero-based Seek call that fails.
	err      error
}

func (s *failingSeeker) Seek(offset int64, whence int) (int64, error) {
	s.failCall--
	if s.failCall < 0 {
		return 0, s.err
	}
	return s.ReadSeeker.Seek(offset, whence)
}
