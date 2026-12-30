package voc

// ctStepScale is the step multiplier for each delta, in units of 1/256.
var ctStepScale = [8]int{230, 230, 230, 230, 307, 409, 512, 614}

const (
	ctMinStep = 511
	ctMaxStep = 32767
)

// ctDecoder holds the state of a Creative 16-bit to 4-bit ADPCM stream, which
// has one or two channels. Codes are stored high nibble first, and stereo
// streams alternate left and right.
type ctDecoder struct {
	channels [2]ctChannel
}

type ctChannel struct {
	sample int
	step   int
}

func newCTDecoder() ctDecoder {
	return ctDecoder{channels: [2]ctChannel{{step: ctMinStep}, {step: ctMinStep}}}
}

func (d *ctDecoder) decode(data []byte, channels int) []int16 {
	first, second := &d.channels[0], &d.channels[channels-1]
	samples := make([]int16, 0, 2*len(data))
	for _, b := range data {
		samples = append(samples, first.next(b>>4), second.next(b&0x0f))
	}
	return samples
}

func (c *ctChannel) next(code byte) int16 {
	delta := int(code & 7)
	diff := (2*delta + 1) * c.step >> 3
	if code&8 != 0 {
		diff = -diff
	}
	c.sample = min(max(c.sample*254>>8+diff, -32768), 32767)
	c.step = min(max(c.step*ctStepScale[delta]>>8, ctMinStep), ctMaxStep)
	return int16(c.sample)
}
