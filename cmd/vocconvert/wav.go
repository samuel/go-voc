package main

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
)

const wavHeaderSize = 44

// writeWAV writes c as a 16-bit PCM WAVE file.
func writeWAV(w io.Writer, c *clip) error {
	dataSize := uint64(len(c.samples)) * 2
	if dataSize > math.MaxUint32-wavHeaderSize {
		return errors.New("audio is too long for a WAVE file")
	}
	blockAlign := 2 * c.channels
	buf := make([]byte, 0, wavHeaderSize+int(dataSize))
	buf = append(buf, "RIFF"...)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(wavHeaderSize-8+dataSize))
	buf = append(buf, "WAVEfmt "...)
	buf = binary.LittleEndian.AppendUint32(buf, 16) // Format chunk size.
	buf = binary.LittleEndian.AppendUint16(buf, 1)  // PCM.
	buf = binary.LittleEndian.AppendUint16(buf, uint16(c.channels))
	buf = binary.LittleEndian.AppendUint32(buf, c.sampleRate)
	buf = binary.LittleEndian.AppendUint32(buf, c.sampleRate*uint32(blockAlign))
	buf = binary.LittleEndian.AppendUint16(buf, uint16(blockAlign))
	buf = binary.LittleEndian.AppendUint16(buf, 16) // Bits per sample.
	buf = append(buf, "data"...)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(dataSize))
	for _, s := range c.samples {
		buf = binary.LittleEndian.AppendUint16(buf, uint16(s))
	}
	_, err := w.Write(buf)
	return err
}
