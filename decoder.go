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
	codecADPCM3 = 0x02
	codecADPCM2 = 0x03
	codecPCM16  = 0x04
	codecALaw   = 0x06
	codecULaw   = 0x07
	codecCT     = 0x0200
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
// signed 16-bit PCM, A-law, μ-law, mono Creative 8-bit ADPCM
// (4-bit, 3-bit, and 2-bit codes), and mono or stereo Creative 16-bit ADPCM.
type Decoder struct {
	r          *Reader
	err        error
	started    bool
	codec      uint16
	sampleRate uint32
	channels   int
	pending    []byte // Encoded data not yet decoded.
	adpcm      adpcmDecoder
	ct         ctDecoder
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
	bits := sd.BitsPerSample
	validBits := bits == 0 || bits == 8
	maxChannels := 255
	var format *adpcmFormat
	switch sd.CodecID {
	case codecPCM8, codecALaw, codecULaw:
	case codecPCM16:
		validBits = bits == 0 || bits == 16
	case codecADPCM4:
		format = adpcm4Format
		validBits = validBits || bits == 4
	case codecADPCM3:
		format = adpcm3Format
		validBits = validBits || bits == 3
	case codecADPCM2:
		format = adpcm2Format
		validBits = validBits || bits == 2
	case codecCT:
		maxChannels = 2
		validBits = bits == 4 || bits == 16
	default:
		return fmt.Errorf("%w: 0x%04x", ErrUnsupportedCodec, sd.CodecID)
	}
	if format != nil {
		maxChannels = 1
	}
	if sd.Channels > maxChannels {
		return fmt.Errorf("%w: 0x%04x with %d channels", ErrUnsupportedCodec, sd.CodecID, sd.Channels)
	}
	if !validBits {
		return malformed("codec 0x%04x: invalid bits per sample %d", sd.CodecID, bits)
	}
	d.started = true
	d.codec = sd.CodecID
	d.sampleRate = sd.SampleRate
	d.channels = sd.Channels
	d.pending = sd.Data
	d.adpcm = adpcmDecoder{format: format}
	d.ct = newCTDecoder()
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
	case codecADPCM4, codecADPCM3, codecADPCM2:
		return d.adpcm.decode(data)
	case codecCT:
		return d.ct.decode(data, d.channels)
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
