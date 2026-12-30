package voc

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const fileID = "Creative Voice File\x1a"

// MaxBlockSize is the largest block payload size the 24-bit length field can
// express (0xFFFFFF = 16,777,215 bytes).
const MaxBlockSize = 1<<24 - 1

const maxBufferSize = 64 << 10

// ErrMalformed indicates that a VOC header or block violates the file format.
var ErrMalformed = errors.New("voc: malformed data")

// ErrUnsupportedCodec indicates that a valid VOC block uses a codec this package cannot decode.
var ErrUnsupportedCodec = errors.New("voc: unsupported codec")

// Header contains metadata from the VOC file header.
type Header struct {
	Version [2]byte // Major and minor version; retained but not used to gate block types.
}

// Block is one of the block types returned by Reader.Next: SoundData,
// SoundContinue, Silence, Marker, Text, RepeatStart, RepeatEnd, or UnknownBlock.
type Block interface {
	isBlock()
}

func (SoundData) isBlock()     {}
func (SoundContinue) isBlock() {}
func (Silence) isBlock()       {}
func (Marker) isBlock()        {}
func (Text) isBlock()          {}
func (RepeatStart) isBlock()   {}
func (RepeatEnd) isBlock()     {}
func (UnknownBlock) isBlock()  {}

// SoundData describes audio metadata and the encoded payload from block types 1 and 9.
// Use Decoder to decode the audio payload.
type SoundData struct {
	SampleRate    uint32 // Samples per second.
	Channels      int    // Number of audio channels.
	BitsPerSample uint8  // Bit depth; zero when a type 1 block does not specify it.
	CodecID       uint16 // Raw VOC codec identifier; known IDs include 0x00-0x04, 0x06, 0x07, and 0x0200.
	Data          []byte // Encoded audio payload.
}

// SoundContinue is a continuation of the previous sound data block (block type 2).
type SoundContinue struct {
	Data []byte // Encoded audio payload.
}

// Silence represents a period of silence (block type 3).
type Silence struct {
	Samples    uint32 // Number of silent samples (encoded value + 1).
	SampleRate uint32 // Samples per second.
}

// Marker is a marker block (block type 4).
type Marker struct {
	ID uint16 // Marker identifier.
}

// Text is an ASCII text block (block type 5).
type Text struct {
	Value string // Text without a trailing NUL byte.
}

// RepeatStart marks the start of a repeat loop (block type 6).
type RepeatStart struct {
	Count uint16 // Raw stored repeat count; the loop runs Count+1 times (0xffff means infinite).
}

// RepeatEnd marks the end of a repeat loop (block type 7).
type RepeatEnd struct{}

// UnknownBlock contains an unrecognized block type and its payload.
type UnknownBlock struct {
	Type byte   // Unrecognized block type.
	Data []byte // Raw block payload.
}

// Option configures a Reader.
type Option func(*Reader)

// WithMaxBlockSize limits the accepted block payload size in bytes. Blocks
// declaring a larger payload are rejected as ErrMalformed. The default allows
// the full 24-bit range (MaxBlockSize). NewReader returns an error if n is
// negative.
func WithMaxBlockSize(n int) Option {
	return func(r *Reader) { r.maxBlockSize = n }
}

// Reader reads blocks from a Creative Voice (.VOC) file.
type Reader struct {
	r             *bufio.Reader
	remaining     int64 // Unread bytes, based on the input size seen by NewReader.
	header        Header
	maxBlockSize  int
	err           error // Sticky result of Next, including io.EOF.
	extPending    bool
	extSampleRate uint32
	extChannels   int
	extCodecID    uint16
}

// NewReader validates the VOC file header and returns a Reader positioned at the first data block.
// It exposes the header version but does not use it to gate block types.
//
// The Reader buffers its input, so the position of r is unspecified after a call to Next.
func NewReader(r io.ReadSeeker, opts ...Option) (*Reader, error) {
	reader := &Reader{maxBlockSize: MaxBlockSize}
	for _, opt := range opts {
		opt(reader)
	}
	if reader.maxBlockSize < 0 {
		return nil, fmt.Errorf("voc: negative max block size %d", reader.maxBlockSize)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("voc: seeking to start of file: %w", err)
	}
	var buf [26]byte
	if _, err := io.ReadFull(r, buf[:]); err != nil {
		return nil, readError("reading header", err)
	}
	if string(buf[:0x14]) != fileID {
		return nil, malformed("invalid magic")
	}
	offsetFirstDatablock := binary.LittleEndian.Uint16(buf[0x14:])
	if offsetFirstDatablock < uint16(len(buf)) {
		return nil, malformed("first data block offset %d is before header end", offsetFirstDatablock)
	}
	verMinor := buf[0x16]
	verMajor := buf[0x17]
	checksum := binary.LittleEndian.Uint16(buf[0x18:])
	expected := ^((uint16(verMajor) << 8) | uint16(verMinor)) + 0x1234
	if checksum != expected {
		return nil, malformed("invalid checksum: got %04x, want %04x", checksum, expected)
	}
	end, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("voc: seeking to end of file: %w", err)
	}
	if int64(offsetFirstDatablock) > end {
		return nil, malformed("first data block offset %d is beyond end of file at %d", offsetFirstDatablock, end)
	}
	if _, err := r.Seek(int64(offsetFirstDatablock), io.SeekStart); err != nil {
		return nil, fmt.Errorf("voc: seeking to first data block: %w", err)
	}
	reader.remaining = end - int64(offsetFirstDatablock)
	reader.r = bufio.NewReaderSize(r, int(min(reader.remaining, maxBufferSize)))
	reader.header = Header{Version: [2]byte{verMajor, verMinor}}
	return reader, nil
}

// Header returns the parsed VOC file header.
func (r *Reader) Header() Header {
	return r.header
}

// Next returns the next block or io.EOF at the one-byte terminator or physical end of input.
// It returns SoundData for block types 1 and 9, SoundContinue for type 2,
// Silence for type 3, Marker for type 4, Text for type 5, RepeatStart for
// type 6, and RepeatEnd for type 7. Type 8 is consumed internally and must
// immediately precede a type 1 block. Unknown block types are returned as
// UnknownBlock values. A non-EOF error is terminal; subsequent calls return
// the same error.
func (r *Reader) Next() (Block, error) {
	if r.err != nil {
		return nil, r.err
	}
	block, err := r.next()
	if err != nil {
		r.err = err
		return nil, err
	}
	return block, nil
}

func (r *Reader) next() (Block, error) {
	for {
		typ, size, err := r.blockHeader()
		if err != nil {
			return nil, err
		}

		switch typ {
		case 1:
			body, err := r.payload(typ, size, 2)
			if err != nil {
				return nil, err
			}
			sd := SoundData{
				SampleRate: sampleRateFromFreqByte(body[0]),
				Channels:   1,
				CodecID:    uint16(body[1]),
				Data:       body[2:],
			}
			if r.extPending {
				sd.SampleRate = r.extSampleRate
				sd.Channels = r.extChannels
				sd.CodecID = r.extCodecID
				r.extPending = false
			}
			return sd, nil

		case 2:
			body, err := r.payload(typ, size, 0)
			if err != nil {
				return nil, err
			}
			return SoundContinue{Data: body}, nil

		case 3:
			body, err := r.payload(typ, size, 3)
			if err != nil {
				return nil, err
			}
			return Silence{
				Samples:    uint32(binary.LittleEndian.Uint16(body)) + 1,
				SampleRate: sampleRateFromFreqByte(body[2]),
			}, nil

		case 4:
			body, err := r.payload(typ, size, 2)
			if err != nil {
				return nil, err
			}
			return Marker{ID: binary.LittleEndian.Uint16(body)}, nil

		case 5:
			body, err := r.payload(typ, size, 0)
			if err != nil {
				return nil, err
			}
			if len(body) > 0 && body[len(body)-1] == 0 {
				body = body[:len(body)-1]
			}
			return Text{Value: string(body)}, nil

		case 6:
			body, err := r.payload(typ, size, 2)
			if err != nil {
				return nil, err
			}
			return RepeatStart{Count: binary.LittleEndian.Uint16(body)}, nil

		case 7:
			if _, err := r.payload(typ, size, 0); err != nil {
				return nil, err
			}
			return RepeatEnd{}, nil

		case 8:
			if size != 4 {
				return nil, malformed("block type 8: size %d, want 4", size)
			}
			body, err := r.payload(typ, size, 4)
			if err != nil {
				return nil, err
			}
			if body[3] > 1 {
				return nil, malformed("block type 8: invalid channel mode %d", body[3])
			}
			r.extPending = true
			r.extCodecID = uint16(body[2])
			r.extChannels = int(body[3]) + 1
			r.extSampleRate = sampleRateFromExtended(binary.LittleEndian.Uint16(body), r.extChannels)

		case 9:
			body, err := r.payload(typ, size, 12)
			if err != nil {
				return nil, err
			}
			sd := SoundData{
				SampleRate:    binary.LittleEndian.Uint32(body),
				BitsPerSample: body[4],
				Channels:      int(body[5]),
				CodecID:       binary.LittleEndian.Uint16(body[6:]),
				Data:          body[12:],
			}
			switch {
			case sd.SampleRate == 0:
				return nil, malformed("block type 9: sample rate is zero")
			case sd.Channels == 0:
				return nil, malformed("block type 9: channel count is zero")
			case sd.BitsPerSample == 0:
				return nil, malformed("block type 9: bits per sample is zero")
			}
			return sd, nil

		default:
			body, err := r.payload(typ, size, 0)
			if err != nil {
				return nil, err
			}
			return UnknownBlock{Type: typ, Data: body}, nil
		}
	}
}

// blockHeader reads a block's type and payload size. It returns io.EOF at the
// terminator block or the end of input.
func (r *Reader) blockHeader() (typ byte, size int, err error) {
	typ, err = r.r.ReadByte()
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, 0, readError("reading block type", err)
	}
	if err != nil || typ == 0 {
		if r.extPending {
			return 0, 0, malformed("block type 8 must be followed by block type 1")
		}
		return 0, 0, io.EOF
	}
	var buf [4]byte
	if _, err := io.ReadFull(r.r, buf[:3]); err != nil {
		return 0, 0, readError(fmt.Sprintf("reading block type %d header", typ), err)
	}
	r.remaining -= 4
	size = int(binary.LittleEndian.Uint32(buf[:]))
	if size > r.maxBlockSize {
		return 0, 0, malformed("block type %d: size %d exceeds max block size %d", typ, size, r.maxBlockSize)
	}
	if r.extPending && typ != 1 {
		return 0, 0, malformed("block type 8 must be followed by block type 1, got type %d", typ)
	}
	return typ, size, nil
}

// payload reads a block's payload, which must be at least minSize bytes. It
// checks the size against the remaining input before allocating.
func (r *Reader) payload(typ byte, size, minSize int) ([]byte, error) {
	if size < minSize {
		return nil, malformed("block type %d: size %d too small", typ, size)
	}
	if int64(size) > r.remaining {
		return nil, readError(fmt.Sprintf("reading block type %d", typ), io.ErrUnexpectedEOF)
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(r.r, body); err != nil {
		return nil, readError(fmt.Sprintf("reading block type %d", typ), err)
	}
	r.remaining -= int64(size)
	return body, nil
}

func malformed(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrMalformed, fmt.Sprintf(format, args...))
}

// readError wraps an error from reading required data, treating the end of
// input as malformed.
func readError(context string, err error) error {
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("%w: %s: %w", ErrMalformed, context, err)
	}
	return fmt.Errorf("voc: %s: %w", context, err)
}

// sampleRateFromFreqByte applies 1,000,000 / (256 - divisor) for type 1 and 3 blocks.
func sampleRateFromFreqByte(b byte) uint32 {
	return 1_000_000 / (256 - uint32(b))
}

// sampleRateFromExtended applies 256,000,000 / (channels * (65,536 - divisor)).
func sampleRateFromExtended(freq uint16, channels int) uint32 {
	return uint32(256_000_000 / (channels * (65536 - int(freq))))
}
