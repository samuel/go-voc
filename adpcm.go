package voc

// adpcmFormat describes one of the Creative 8-bit ADPCM variants. A code is a
// sign bit followed by a delta. At step 0 the sample changes by delta, and at
// higher steps by (2*delta+1)*scale[step].
type adpcmFormat struct {
	signBit    byte
	raiseDelta int   // The step rises at or above this delta and falls at delta zero.
	scale      []int // Indexed by step.
	unpack     func(codes []byte, b byte) []byte
}

var (
	adpcm4Format = &adpcmFormat{
		signBit:    8,
		raiseDelta: 5,
		scale:      []int{0, 1, 2, 4},
		unpack: func(codes []byte, b byte) []byte {
			return append(codes, b>>4, b&0x0f)
		},
	}
	adpcm3Format = &adpcmFormat{
		signBit:    4,
		raiseDelta: 3,
		scale:      []int{0, 1, 2, 4, 8},
		unpack: func(codes []byte, b byte) []byte {
			// The third code stores only the sign and the low delta bit.
			return append(codes, b>>5, b>>2&7, b&2<<1|b&1)
		},
	}
	adpcm2Format = &adpcmFormat{
		signBit:    2,
		raiseDelta: 1,
		scale:      []int{0, 1, 2, 4, 8, 16},
		unpack: func(codes []byte, b byte) []byte {
			return append(codes, b>>6, b>>4&3, b>>2&3, b&3)
		},
	}
)

// adpcmDecoder holds the state of a Creative 8-bit ADPCM stream. The first
// byte of a stream is an unsigned 8-bit reference sample.
type adpcmDecoder struct {
	format  *adpcmFormat
	started bool
	sample  int // Last output, in unsigned 8-bit range.
	step    int
}

func (a *adpcmDecoder) decode(data []byte) []int16 {
	var buf [4]byte
	samples := make([]int16, 0, len(data)*len(a.format.unpack(buf[:0], 0)))
	if !a.started {
		a.started = true
		a.sample = int(data[0])
		samples = append(samples, pcm8To16(data[0]))
		data = data[1:]
	}
	for _, b := range data {
		for _, code := range a.format.unpack(buf[:0], b) {
			samples = append(samples, a.next(code))
		}
	}
	return samples
}

func (a *adpcmDecoder) next(code byte) int16 {
	delta := int(code & (a.format.signBit - 1))
	diff := delta
	if a.step > 0 {
		diff = (2*delta + 1) * a.format.scale[a.step]
	}
	if code&a.format.signBit != 0 {
		diff = -diff
	}
	a.sample = min(max(a.sample+diff, 0), 255)
	switch {
	case delta >= a.format.raiseDelta:
		a.step = min(a.step+1, len(a.format.scale)-1)
	case delta == 0:
		a.step = max(a.step-1, 0)
	}
	return pcm8To16(byte(a.sample))
}
