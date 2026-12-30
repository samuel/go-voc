package main

import (
	"errors"
	"io"

	"samuelks.com/voc"
)

// clip is audio with a single sample rate and channel count.
type clip struct {
	sampleRate uint32
	channels   int
	samples    []int16
}

// appendSilence adds silence with the same duration as a, at the clip's own rate.
func (c *clip) appendSilence(a voc.Audio) {
	frames := uint64(len(a.Samples) / a.Channels)
	frames = (frames*uint64(c.sampleRate) + uint64(a.SampleRate)/2) / uint64(a.SampleRate)
	c.samples = append(c.samples, make([]int16, int(frames)*c.channels)...)
}

// decodeClips decodes all audio, starting a new clip when the sample rate or
// channel count changes and, if split is set, at each marker. Repeated sections
// are included once. Clips decoded before an error are returned with it.
func decodeClips(d *voc.Decoder, split bool) ([]*clip, error) {
	var clips []*clip
	var cur *clip
	var leading []voc.Audio // Silence waiting for a clip to set the sample rate.
	flushSilence := func() {
		if cur == nil && len(leading) > 0 {
			cur = &clip{sampleRate: leading[0].SampleRate, channels: leading[0].Channels}
			clips = append(clips, cur)
			for _, s := range leading {
				cur.appendSilence(s)
			}
		}
		leading = nil
	}
	for {
		v, err := d.Next()
		if err != nil {
			flushSilence()
			if errors.Is(err, io.EOF) {
				err = nil
			}
			return clips, err
		}
		switch v := v.(type) {
		case voc.Marker:
			if split {
				flushSilence()
				cur = nil
			}
		case voc.Audio:
			switch {
			case v.Silent && cur == nil:
				leading = append(leading, v)
				continue
			case v.Silent:
				cur.appendSilence(v)
				continue
			case cur == nil || cur.sampleRate != v.SampleRate || cur.channels != v.Channels:
				cur = &clip{sampleRate: v.SampleRate, channels: v.Channels}
				clips = append(clips, cur)
				for _, s := range leading {
					cur.appendSilence(s)
				}
				leading = nil
			}
			cur.samples = append(cur.samples, v.Samples...)
		}
	}
}
