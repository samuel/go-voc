package voc_test

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"

	"samuelks.com/voc"
)

func ExampleNewReader() {
	path, err := createExampleVOC()
	if err != nil {
		fmt.Println("creating example file:", err)
		return
	}
	//nolint:errcheck // Temporary-file cleanup is best effort.
	defer os.Remove(path)

	file, err := os.Open(path)
	if err != nil {
		fmt.Println("opening example file:", err)
		return
	}
	//nolint:errcheck // The example handles read errors; close errors do not affect its output.
	defer file.Close()

	reader, err := voc.NewReader(file)
	if err != nil {
		fmt.Println("reading header:", err)
		return
	}
	version := reader.Header().Version
	fmt.Printf("version: %d.%d\n", version[0], version[1])

	for {
		block, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			fmt.Println("reading block:", err)
			return
		}
		if sound, ok := block.(voc.SoundData); ok {
			fmt.Printf("audio: %d Hz, %d channel(s), %d bytes\n",
				sound.SampleRate, sound.Channels, len(sound.Data))
		}
	}

	// Output:
	// version: 1.0
	// audio: 11111 Hz, 1 channel(s), 0 bytes
}

func ExampleDecoder() {
	file, err := os.Open("testdata/sfxdq-trimmed.voc")
	if err != nil {
		fmt.Println("opening file:", err)
		return
	}
	//nolint:errcheck // The file is only read.
	defer file.Close()

	reader, err := voc.NewReader(file)
	if err != nil {
		fmt.Println("reading header:", err)
		return
	}
	decoder := voc.NewDecoder(reader)
	for {
		value, err := decoder.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			fmt.Println("decoding:", err)
			return
		}
		switch value := value.(type) {
		case voc.Marker:
			fmt.Println("marker:", value.ID)
		case voc.Audio:
			fmt.Printf("audio: %d Hz, %d channel(s), %d samples\n",
				value.SampleRate, value.Channels, len(value.Samples))
		}
	}

	// Output:
	// marker: 8
	// audio: 7407 Hz, 1 channel(s), 321 samples
	// marker: 10
	// audio: 7407 Hz, 1 channel(s), 459 samples
	// marker: 11
	// audio: 7407 Hz, 1 channel(s), 947 samples
	// marker: 12
	// audio: 7407 Hz, 1 channel(s), 963 samples
}

func createExampleVOC() (string, error) {
	file, err := os.CreateTemp("", "voc-example-*.voc")
	if err != nil {
		return "", err
	}
	path := file.Name()
	if _, err := file.Write(exampleVOCBytes()); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func exampleVOCBytes() []byte {
	data := make([]byte, 33)
	copy(data[:20], "Creative Voice File\x1a")
	binary.LittleEndian.PutUint16(data[20:22], 26)
	data[23] = 1
	checksum := ^(uint16(data[23])<<8 | uint16(data[22])) + 0x1234
	binary.LittleEndian.PutUint16(data[24:26], checksum)
	data[26] = 1
	data[27] = 2
	data[30] = 0xa6
	data[31] = 0
	data[32] = 0
	return data
}
