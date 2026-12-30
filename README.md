# voc

[![CI](https://github.com/samuel/go-voc/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/samuel/go-voc/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/samuelks.com/voc.svg)](https://pkg.go.dev/samuelks.com/voc)

`samuelks.com/voc` is a Go reader for Creative Voice (`.VOC`) audio files. It
validates the file header, exposes file content as typed blocks, and decodes
the audio to 16-bit PCM. The `vocconvert` command converts VOC files to WAVE.
The package does not write VOC files or play audio.

## Install

```sh
go get samuelks.com/voc
```

The module requires Go 1.26 or newer.

## Read a file

`NewReader` accepts an `io.ReadSeeker`, such as an `*os.File`. Call `Next` until
it returns `io.EOF`. Each value is a `Block`, one of the types listed below. The
reader buffers its input, so the file position after `Next` is unspecified:

```go
package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"samuelks.com/voc"
)

func readVOC(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	reader, err := voc.NewReader(file)
	if err != nil {
		return err
	}

	version := reader.Header().Version
	fmt.Printf("VOC version %d.%d\n", version[0], version[1])

	for {
		block, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}

		switch block := block.(type) {
		case voc.SoundData:
			fmt.Printf("audio: %d Hz, %d channel(s), %d encoded bytes\n",
				block.SampleRate, block.Channels, len(block.Data))
		case voc.SoundContinue:
			fmt.Printf("audio continuation: %d encoded bytes\n", len(block.Data))
		case voc.Silence:
			fmt.Printf("silence: %d samples at %d Hz\n", block.Samples, block.SampleRate)
		case voc.UnknownBlock:
			fmt.Printf("unknown block %d: %d bytes\n", block.Type, len(block.Data))
		}
	}
}

func main() {
	if err := readVOC("recording.voc"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
```

## Block types

| Type | Returned value | Notes |
| --- | --- | --- |
| 0 | `io.EOF` | One-byte terminator. Physical end-of-file is also accepted. |
| 1 | `SoundData` | Legacy sound data. |
| 2 | `SoundContinue` | Continuation payload. |
| 3 | `Silence` | Silence duration and sample rate. |
| 4 | `Marker` | Marker identifier. |
| 5 | `Text` | Text without a trailing NUL byte. |
| 6 | `RepeatStart` | Encoded repeat count. |
| 7 | `RepeatEnd` | End of a repeat region. |
| 8 | — | Consumed internally; must immediately precede type 1. |
| 9 | `SoundData` | New-format sound data, including bit depth. |
| Other | `UnknownBlock` | Raw type and payload; reading can continue. |

## Field meanings

- `SoundData.SampleRate` and `Silence.SampleRate` are samples per second.
- `SoundData.Channels` is the channel count. `BitsPerSample` is populated by
  type 9; it is zero for type 1 because that block does not specify bit depth.
- `SoundData.CodecID` is the raw VOC codec identifier, not a decoded codec.
  Common identifiers include `0x00`–`0x04`, `0x06`, `0x07`, and `0x0200`.
- `SoundData.Data` and `SoundContinue.Data` contain encoded bytes.
- `Silence.Samples` is the decoded number of silent samples: the stored
  16-bit value plus one, so it ranges from 1 to 65,536.
- `RepeatStart.Count` is the raw stored repeat count; the loop runs `Count+1`
  times. `0xffff` means infinite repetition.
- `Header.Version` contains `[major, minor]`. The value is exposed but is not
  used to gate parsing of block types.

## Decode audio

`NewDecoder` wraps a `Reader`. Its `Next` method returns `Audio` values for
sound and silence blocks, and returns `Marker`, `Text`, `RepeatStart`,
`RepeatEnd`, and `UnknownBlock` values unchanged, in file order. Large blocks
produce several `Audio` values.

```go
decoder := voc.NewDecoder(reader)
for {
	value, err := decoder.Next()
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return err
	}
	if audio, ok := value.(voc.Audio); ok {
		play(audio.SampleRate, audio.Channels, audio.Samples)
	}
}
```

Decoded output is interleaved signed 16-bit linear PCM (`[]int16`), with the
sample rate and channel count taken from the block. Unsigned 8-bit samples are
converted by centering on 128 and shifting left 8 bits.

| Codec ID | Name | Valid in | Bits per sample (type 9) | Status |
| --- | --- | --- | --- | --- |
| `0x00` | Unsigned 8-bit PCM | 1, 9 | 8 | Supported |
| `0x01` | Creative 4-bit ADPCM | 1, 9 | 4 or 8 | Supported (mono) |
| `0x02` | Creative 2.6-bit (3-bit) ADPCM | 1, 9 | 3 or 8 | Supported (mono) |
| `0x03` | Creative 2-bit ADPCM | 1, 9 | 2 or 8 | Supported (mono) |
| `0x04` | Signed 16-bit PCM | 1, 9 | 16 | Supported |
| `0x06` | A-law | 1, 9 | 8 | Supported |
| `0x07` | μ-law | 1, 9 | 8 | Supported |
| `0x0200` | Creative 16-bit to 4-bit ADPCM | 9 | 4 or 16 | Supported (mono, stereo) |

`0x0200` matches FFmpeg's decoder but has not been tested with a real VOC file.

Codecs that are not supported return `ErrUnsupportedCodec`. So does stereo with
`0x01`–`0x03`, because Creative's hardware guide defines those formats as mono
and no stereo file is known. An invalid codec and bit-depth combination returns
`ErrMalformed`; `Reader` itself rejects only a zero bit depth.

Decoding is stream-level. Each type 1 or type 9 block starts a new stream, and
type 2 continuations extend it, including ADPCM state and frames split across
blocks. The first byte of an 8-bit ADPCM stream is an unsigned 8-bit reference
sample. Silence blocks produce zero-valued frames at their own sample rate with
the current channel count and leave the stream unchanged. A continuation with
no preceding sound block is malformed. A partial frame at the end of a stream
is ignored. Repeats are not expanded.

## Convert files

`vocconvert` converts VOC files to 16-bit PCM WAVE files:

```sh
go run ./cmd/vocconvert -o out recording.voc
```

| Flag | Meaning |
| --- | --- |
| `-o` | Existing output directory. The default is the current directory. |
| `-format` | Output format. Only `wav` is supported. |
| `-split` | Start a new output file at each marker. |
| `-force` | Overwrite existing files. |

A new output file is also started when the sample rate or channel count
changes. Multiple outputs are numbered, such as `recording-01.wav`. Repeated
sections are written once. If a file is damaged, the audio before the error is
still written and the command exits with status 1.

## Options

`NewReader` accepts optional `Option`s. `WithMaxBlockSize` caps the accepted
block payload size in bytes; blocks declaring a larger payload are rejected as
`ErrMalformed`. The default allows the full 24-bit range (`voc.MaxBlockSize`).
`NewReader` returns an error for a negative size. Blocks that extend past the
end of the input are rejected before their payload is allocated.

## Errors and limits

`errors.Is(err, voc.ErrMalformed)` identifies invalid VOC structure. Truncated
headers and blocks also match `io.ErrUnexpectedEOF`. Underlying I/O errors are
wrapped so callers can inspect them with `errors.Is` or `errors.As`. Type 9
blocks with a zero sample rate, channel count, or bits-per-sample value are
rejected as malformed.

`errors.Is(err, voc.ErrUnsupportedCodec)` identifies audio that `Decoder` cannot
decode. `Reader` still returns such blocks with their encoded data.

After `Next` returns an error, later calls on the same `Reader` or `Decoder`
return that error, including `io.EOF`.

Neither `Reader` nor `Decoder` expands repeat loops or resamples audio.

## Development

The default test suite uses synthetic VOC fixtures generated in the tests and a
few short sample files in `testdata`:

```sh
go test ./...
go vet ./...
golangci-lint run ./...
go test -run '^$' -bench . -benchmem .
go test -run '^$' -fuzz '^FuzzReader$' -fuzztime 20s .
go test -run '^$' -fuzz '^FuzzDecoder$' -fuzztime 20s .
```

`TestReadExternalCorpus` also scans real `.voc` files when they are available.
It uses the `voc-samples-extra` directory in the repository root if it exists,
and is skipped otherwise. Set `VOC_TESTDATA` to use a different directory:

```sh
VOC_TESTDATA=/path/to/voc-samples go test ./... -run TestReadExternalCorpus
```

The optional corpus is not distributed with this module because its samples do
not have a confirmed redistribution license.

The files in `testdata` are short, generic sounds. Their origin and authors are
unknown. `sfxdq-trimmed.voc` contains four sounds from a longer file.

## License

This project is distributed under the MIT License. See [LICENSE](LICENSE).
