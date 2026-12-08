# voc

`samuelks.com/voc` is a Go reader for Creative Voice (`.VOC`) audio files. It
validates the file header and exposes file content as typed blocks. It does not
write VOC files, decode audio codecs, or play audio.

## Install

```sh
go get samuelks.com/voc
```

The module requires Go 1.26 or newer.

## Read a file

`NewReader` accepts an `io.ReadSeeker`, such as an `*os.File`. Call `Next` until
it returns `io.EOF`:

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

## Codec contract

The decoding API is not implemented yet. This section records the contract it
will follow, and the status column shows what is supported today.

Decoded output is interleaved signed 16-bit linear PCM (`[]int16`), with the
sample rate and channel count taken from the block. Unsigned 8-bit PCM is
converted to signed by centering on 128 and shifting left 8 bits. A-law,
μ-law, and ADPCM output is expanded to 16-bit linear PCM. The source bit depth
stays in `SoundData.BitsPerSample` for type 9 blocks.

| Codec ID | Name | Valid in | Source bits | Status |
| --- | --- | --- | --- | --- |
| `0x00` | Unsigned 8-bit PCM | 1, 9 | 8 | Planned |
| `0x01` | Creative 4-bit ADPCM | 1, 9 | 4 | Planned |
| `0x02` | Creative 2.6-bit (3-bit) ADPCM | 1, 9 | 3 | Planned |
| `0x03` | Creative 2-bit ADPCM | 1, 9 | 2 | Planned |
| `0x04` | Signed 16-bit PCM | 9 | 16 | Planned |
| `0x06` | A-law | 1, 9 | 8 | Planned |
| `0x07` | μ-law | 1, 9 | 8 | Planned |
| `0x0200` | Creative 16-bit to 4-bit ADPCM | 9 | 16 | Planned |

Type 1 cannot express a bit depth, so codec `0x04` and `0x0200` in a type 1
block are malformed. Codec IDs outside this table are reported as
`ErrUnsupportedCodec` when decoding, and invalid codec and bit-depth
combinations are reported as `ErrMalformed`.

Decoding is stream-level, not block-level. A decoder holds the codec
parameters from the most recent type 1 or type 9 block and the ADPCM
predictor state for each channel. Each type 1 or type 9 block starts a new
ADPCM stream. Type 2 continuations extend the current stream and continue the
ADPCM state. Silence blocks output zero-valued frames at the declared rate and
leave ADPCM state unchanged. A continuation with no preceding sound block is
malformed. Container parsing stays in `Reader`, which the decoder wraps.

## Options

`NewReader` accepts optional `Option`s. `WithMaxBlockSize` caps the accepted
block payload size in bytes; blocks declaring a larger payload are rejected as
`ErrMalformed`. The default allows the full 24-bit range (`voc.MaxBlockSize`).

## Errors and limits

`errors.Is(err, voc.ErrMalformed)` identifies invalid VOC structure. Truncated
headers and blocks also match `io.ErrUnexpectedEOF`. Underlying I/O errors are
wrapped so callers can inspect them with `errors.Is` or `errors.As`. Type 9
blocks with a zero sample rate, channel count, or bits-per-sample value are
rejected as malformed.

After `Next` returns a non-EOF error, that reader is terminal and later calls
return the same error. Clean EOF can be queried repeatedly.

Audio payloads remain encoded for the caller to handle. Repeat blocks,
markers, silence, text, and continuations are exposed as metadata; the package
does not expand loops or assemble a decoded audio stream.

## Development

The default test suite uses synthetic VOC fixtures generated in the tests and
does not require external sample files:

```sh
go test ./...
go vet ./...
golangci-lint run ./...
go test -run '^$' -bench 'BenchmarkReader' -benchmem
```

An optional external corpus scan can be run by setting `VOC_TESTDATA` to a
directory containing `.voc` files:

```sh
VOC_TESTDATA=/path/to/voc-samples go test ./... -run TestReadExternalCorpus
```

The optional corpus is not distributed with this module because its samples do
not have a confirmed redistribution license. Generated test fixtures are
maintained separately in the Go test code.

## License

This project is distributed under the MIT License. See [LICENSE](LICENSE).
