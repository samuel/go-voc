package voc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	codecPCM8   = 0x00
	codecADPCM4 = 0x01
	codecPCM16  = 0x04
	codecALaw   = 0x06
	codecULaw   = 0x07
)

// maxDecodeBytes limits how much encoded data is decoded into one Audio value.
const maxDecodeBytes = 64 << 10

// Audio is a run of decoded audio.
type Audio struct {
	SampleRate uint32  // Frames per second.
	Channels   int     // Number of interleaved channels.
	Samples    []int16 // Interleaved signed 16-bit linear PCM.
	Silent     bool    // True when produced by a silence block.
}

// Decoder decodes the audio in a VOC file. It supports unsigned 8-bit PCM,
// signed 16-bit PCM, A-law, μ-law, and mono Creative 4-bit ADPCM.
type Decoder struct {
	r          *Reader
	err        error
	started    bool
	codec      uint16
	sampleRate uint32
	channels   int
	pending    []byte // Encoded data not yet decoded.
	adpcm      adpcm4
}

// NewDecoder returns a Decoder that reads blocks from r. The caller must not
// call r.Next while using the Decoder.
func NewDecoder(r *Reader) *Decoder {
	return &Decoder{r: r}
}

// Next returns the next decoded value or io.EOF. Sound and silence blocks are
// returned as Audio; one block may produce several Audio values. Marker, Text,
// RepeatStart, RepeatEnd, and UnknownBlock values are returned unchanged, in
// file order. Repeats are not expanded. Errors are terminal.
func (d *Decoder) Next() (any, error) {
	if d.err != nil {
		return nil, d.err
	}
	v, err := d.next()
	if err != nil {
		d.err = err
		return nil, err
	}
	return v, nil
}

func (d *Decoder) next() (any, error) {
	for {
		if samples := d.decodePending(); len(samples) > 0 {
			return Audio{SampleRate: d.sampleRate, Channels: d.channels, Samples: samples}, nil
		}
		block, err := d.r.Next()
		if errors.Is(err, io.EOF) && len(d.pending) > 0 {
			return nil, malformed("sound data ends with a partial frame")
		}
		if err != nil {
			return nil, err
		}
		switch block := block.(type) {
		case SoundData:
			if err := d.start(block); err != nil {
				return nil, err
			}
		case SoundContinue:
			if !d.started {
				return nil, malformed("sound continuation without preceding sound data")
			}
			d.pending = append(d.pending, block.Data...)
		case Silence:
			channels := max(d.channels, 1)
			return Audio{
				SampleRate: block.SampleRate,
				Channels:   channels,
				Samples:    make([]int16, int(block.Samples)*channels),
				Silent:     true,
			}, nil
		default:
			return block, nil
		}
	}
}

// start begins a new sound stream, resetting codec state.
func (d *Decoder) start(sd SoundData) error {
	if len(d.pending) > 0 {
		return malformed("sound data ends with a partial frame")
	}
	validBits := false
	switch bits := sd.BitsPerSample; sd.CodecID {
	case codecPCM8, codecALaw, codecULaw:
		validBits = bits == 0 || bits == 8
	case codecPCM16:
		validBits = bits == 0 || bits == 16
	case codecADPCM4:
		if sd.Channels != 1 {
			return fmt.Errorf("%w: 0x%04x with %d channels", ErrUnsupportedCodec, sd.CodecID, sd.Channels)
		}
		// Accept both the compressed and the uncompressed depth.
		validBits = bits == 0 || bits == 4 || bits == 8
	default:
		return fmt.Errorf("%w: 0x%04x", ErrUnsupportedCodec, sd.CodecID)
	}
	if !validBits {
		return malformed("codec 0x%04x: invalid bits per sample %d", sd.CodecID, sd.BitsPerSample)
	}
	d.started = true
	d.codec = sd.CodecID
	d.sampleRate = sd.SampleRate
	d.channels = sd.Channels
	d.pending = sd.Data
	d.adpcm = adpcm4{}
	return nil
}

// decodePending decodes up to maxDecodeBytes of whole frames.
func (d *Decoder) decodePending() []int16 {
	frameSize := 1
	switch d.codec {
	case codecPCM8, codecALaw, codecULaw:
		frameSize = max(d.channels, 1)
	case codecPCM16:
		frameSize = 2 * d.channels
	}
	n := min(len(d.pending), maxDecodeBytes)
	n -= n % frameSize
	if n == 0 {
		return nil
	}
	data := d.pending[:n]
	d.pending = d.pending[n:]

	switch d.codec {
	case codecPCM16:
		samples := make([]int16, n/2)
		for i := range samples {
			samples[i] = int16(binary.LittleEndian.Uint16(data[2*i:]))
		}
		return samples
	case codecADPCM4:
		return d.adpcm.decode(data)
	case codecALaw:
		return decodeTable(alawTable, data)
	case codecULaw:
		return decodeTable(ulawTable, data)
	default:
		samples := make([]int16, n)
		for i, b := range data {
			samples[i] = pcm8To16(b)
		}
		return samples
	}
}

func decodeTable(table *[256]int16, data []byte) []int16 {
	samples := make([]int16, len(data))
	for i, b := range data {
		samples[i] = table[b]
	}
	return samples
}

func pcm8To16(b byte) int16 {
	return (int16(b) - 128) << 8
}

// adpcm4 holds Creative 4-bit ADPCM state. The first byte of a stream is an
// unsigned 8-bit reference sample; each later byte holds two codes, high
// nibble first.
type adpcm4 struct {
	started bool
	sample  int // Last output, in unsigned 8-bit range.
	step    int // Step level, 0 to 3.
}

func (a *adpcm4) decode(data []byte) []int16 {
	samples := make([]int16, 0, 2*len(data))
	if !a.started {
		a.started = true
		a.sample = int(data[0])
		samples = append(samples, pcm8To16(data[0]))
		data = data[1:]
	}
	for _, b := range data {
		samples = append(samples, a.next(b>>4), a.next(b&0x0f))
	}
	return samples
}

func (a *adpcm4) next(code byte) int16 {
	delta := int(code & 7)
	diff := delta
	if a.step > 0 {
		diff = (2*delta + 1) << (a.step - 1)
	}
	if code&8 != 0 {
		diff = -diff
	}
	a.sample = min(max(a.sample+diff, 0), 255)
	switch {
	case delta >= 5:
		a.step = min(a.step+1, 3)
	case delta == 0:
		a.step = max(a.step-1, 0)
	}
	return pcm8To16(byte(a.sample))
}
