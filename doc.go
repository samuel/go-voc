// Package voc reads Creative Voice (VOC) files.
//
// [Reader] validates the file header and returns the contents as typed blocks
// with encoded audio. [Decoder] wraps a Reader and decodes its audio to
// interleaved signed 16-bit PCM. It supports 8-bit and 16-bit PCM, A-law,
// μ-law, and Creative ADPCM.
//
// Repeat loops are reported but not expanded.
package voc
